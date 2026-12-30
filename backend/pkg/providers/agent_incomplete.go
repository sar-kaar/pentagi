package providers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vxcontrol/langchaingo/llms"
)

const (
	progressRecentCalls    = 5
	progressArgsLimit      = 300
	progressResultLimit    = 500
	progressObjectiveLimit = 2000
)

// AgentIncompleteError reports an agent that spent its iteration budget and did
// not close its chain in the shutdown turns. It matches ErrAgentIterationLimit,
// and also the failure that interrupted the shutdown, if there was one.
type AgentIncompleteError struct {
	Limit    int
	Progress string
	Cause    error
}

func newAgentIncompleteError(limit int, chain []llms.MessageContent, cause error) *AgentIncompleteError {
	return &AgentIncompleteError{Limit: limit, Progress: chainProgress(chain), Cause: cause}
}

func (e *AgentIncompleteError) Error() string {
	msg := fmt.Sprintf("%s: agent chain exceeded maximum iterations (%d)", ErrAgentIterationLimit, e.Limit)
	if e.Cause != nil {
		msg += fmt.Sprintf(": shutdown failed: %s", e.Cause)
	}

	return msg
}

func (e *AgentIncompleteError) Unwrap() []error {
	if e.Cause == nil {
		return []error{ErrAgentIterationLimit}
	}

	return []error{ErrAgentIterationLimit, e.Cause}
}

// Report is the result to record in place of the one the agent never gave.
func (e *AgentIncompleteError) Report() string {
	return fmt.Sprintf(
		"INCOMPLETE: the agent reached its iteration limit (%d) without reporting a result.\n\n%s",
		e.Limit, e.Progress,
	)
}

// shutdownMessage tells the reflector what the agent reached and what it was asked for.
func shutdownMessage(reason, objective string, chain []llms.MessageContent) string {
	var b strings.Builder
	b.WriteString(reason)
	b.WriteString(" Every further call except a finishing tool will be rejected, so I have to report now: " +
		"what is done, what remains, and that the work is incomplete if it is.\n\n")
	b.WriteString(chainProgress(chain))
	if objective != "" {
		b.WriteString("\n\nThe objective was:\n")
		b.WriteString(clip(objective, progressObjectiveLimit))
	}

	return b.String()
}

// chainProgress lists the answered tool calls the chain still holds: how often
// each tool ran and what the latest calls returned. It is built without a model,
// so it is available when the model is what failed.
func chainProgress(chain []llms.MessageContent) string {
	type step struct{ name, args, result string }

	var (
		steps  []step
		calls  = map[string]llms.FunctionCall{}
		counts = map[string]int{}
	)
	for _, msg := range chain {
		for _, part := range msg.Parts {
			switch p := part.(type) {
			case llms.ToolCall:
				if p.FunctionCall != nil {
					calls[p.ID] = *p.FunctionCall
				}
			case llms.ToolCallResponse:
				counts[p.Name]++
				steps = append(steps, step{name: p.Name, args: calls[p.ToolCallID].Arguments, result: p.Content})
			}
		}
	}
	if len(steps) == 0 {
		return "No tool call was completed."
	}

	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		names[i] = fmt.Sprintf("%s x%d", name, counts[name])
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Tool calls so far: %s.\nLatest calls:", strings.Join(names, ", "))
	for _, s := range steps[max(0, len(steps)-progressRecentCalls):] {
		fmt.Fprintf(&b, "\n- %s %s\n  result: %s", s.name, clip(s.args, progressArgsLimit), clip(s.result, progressResultLimit))
	}

	return b.String()
}

// clip cuts s to at most limit bytes without leaving half a character.
func clip(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}

	return strings.ToValidUTF8(s[:limit], "") + "..."
}
