package providers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"pentagi/pkg/providers/pconfig"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vxcontrol/langchaingo/llms"
	"github.com/vxcontrol/langchaingo/llms/streaming"
)

const testCallsLimit = 6

func countRuns(ran []string, name string) int {
	count := 0
	for _, got := range ran {
		if got == name {
			count++
		}
	}

	return count
}

func TestPerformer_PerformAgentChain_WorksItsWholeBudgetBeforeTheShutdown(t *testing.T) {
	fp, model, _ := newBatchFlow([]string{"terminal"})
	fp.maxGACallsLimit = testCallsLimit
	executor := &batchExecutor{}

	err := fp.performAgentChain(context.Background(), pconfig.OptionsTypePentester, 1, nil, nil, nil, executor, nil)

	require.ErrorIs(t, err, ErrAgentIterationLimit)
	assert.NotErrorIs(t, err, ErrAgentModelCall)
	assert.Equal(t, testCallsLimit, countRuns(executor.ran, "terminal"), "the shutdown turns must not take or add work")
	assert.Equal(t, testCallsLimit+maxAgentShutdownIterations, model.calls)

	var incomplete *AgentIncompleteError
	require.ErrorAs(t, err, &incomplete)
	assert.Contains(t, incomplete.Report(), "INCOMPLETE")
	assert.Contains(t, incomplete.Report(), "terminal x")
	assert.Contains(t, incomplete.Report(), "result: ok")
}

func TestPerformer_PerformAgentChain_ShutdownAcceptsOnlyABarrier(t *testing.T) {
	batches := make([][]string, 0, testCallsLimit+1)
	for range testCallsLimit {
		batches = append(batches, []string{"terminal"})
	}
	batches = append(batches, []string{"terminal", "done"})
	fp, _, db := newBatchFlow(batches...)
	fp.maxGACallsLimit = testCallsLimit
	executor := &batchExecutor{}

	err := fp.performAgentChain(context.Background(), pconfig.OptionsTypePentester, 1, nil, nil, nil, executor, nil)

	require.NoError(t, err)
	assert.Equal(t, testCallsLimit, countRuns(executor.ran, "terminal"))
	assert.Equal(t, 1, countRuns(executor.ran, "done"))
	calls := batchCalls(testCallsLimit+1, []string{"terminal", "done"})
	answers := storedToolResponses(t, db)
	assert.Contains(t, answers[calls[0].ID], "did not run")
	assert.Equal(t, "ok", answers[calls[1].ID])
}

// shutdownRefusingModel works until the budget is spent and then refuses every call.
type shutdownRefusingModel struct{ *batchModel }

func (m shutdownRefusingModel) CallWithTools(
	ctx context.Context, opt pconfig.ProviderOptionsType, chain []llms.MessageContent, list []llms.Tool, cb streaming.Callback,
) (*llms.ContentResponse, error) {
	if m.calls >= testCallsLimit {
		return nil, performerLocalRefusal
	}

	return m.batchModel.CallWithTools(ctx, opt, chain, list, cb)
}

func TestPerformer_PerformAgentChain_KeepsTheProgressWhenTheModelFailsInTheShutdown(t *testing.T) {
	fp, model, _ := newBatchFlow([]string{"terminal"})
	fp.maxGACallsLimit = testCallsLimit
	fp.Provider = shutdownRefusingModel{model}

	err := fp.performAgentChain(
		context.Background(), pconfig.OptionsTypePentester, 1, nil, nil, nil, &batchExecutor{}, nil,
	)

	var incomplete *AgentIncompleteError
	require.ErrorAs(t, err, &incomplete)
	require.ErrorIs(t, err, ErrAgentIterationLimit)
	require.ErrorIs(t, err, ErrAgentModelCall, "the failure that interrupted the shutdown stays visible")
	assert.Contains(t, incomplete.Progress, "terminal x")
}

func TestPerformer_ExecToolCall_HandsAnIncompleteDelegateToItsCallerWithoutRerunningIt(t *testing.T) {
	fp, _, _ := newBatchFlow([]string{"terminal"})
	delegateErr := newAgentIncompleteError(testCallsLimit, nil, nil)
	executor := &performerExecutor{err: errors.Join(errors.New("failed to get pentester result"), delegateErr)}

	response, err := fp.execToolCall(
		context.Background(), pconfig.OptionsTypePrimaryAgent, 1, 0, performerToolCallResult(),
		fp.buildMonitor(), &repeatingDetector{}, executor, nil, nil, nil,
	)

	require.NoError(t, err)
	assert.Equal(t, 1, executor.calls)
	assert.Equal(t, delegateErr.Report(), response)
}

func TestAgentIncomplete_ShutdownMessage_CarriesProgressAndObjectiveWithinBounds(t *testing.T) {
	chain := []llms.MessageContent{
		{Role: llms.ChatMessageTypeAI, Parts: []llms.ContentPart{
			llms.ToolCall{ID: "a", FunctionCall: &llms.FunctionCall{Name: "terminal", Arguments: `{"input":"id"}`}},
			llms.ToolCall{ID: "b", FunctionCall: &llms.FunctionCall{Name: "browser", Arguments: `{}`}},
		}},
		{Role: llms.ChatMessageTypeTool, Parts: []llms.ContentPart{
			llms.ToolCallResponse{ToolCallID: "a", Name: "terminal", Content: strings.Repeat("я", 100_000)},
		}},
	}

	msg := shutdownMessage("Limit reached.", "map the login flow", chain)

	assert.Contains(t, msg, `terminal {"input":"id"}`)
	assert.Contains(t, msg, "map the login flow")
	assert.NotContains(t, msg, "browser", "a call without an answer is not progress")
	assert.True(t, utf8.ValidString(msg))
	assert.Less(t, len(msg), 2000)
	assert.Contains(t, chainProgress(nil), "No tool call")
}
