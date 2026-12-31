package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"pentagi/pkg/tools"
)

// WorkerFinding is the structured outcome of running an agent (pentester/coder)
// on one blackboard intent. A finding counts as proof only if Confirmed is true
// AND it carries a reproducible PoC; the engine's deterministic verifier re-runs
// PoC and only a passing re-run earns reward (closing the hallucination loop).
type WorkerFinding struct {
	Summary   string // the agent's result prose (for the fact content)
	PoC       string // single reproducible command the verifier re-runs
	SuccessIs string // substring that must appear in PoC output to count as proof
	Confirmed bool   // the agent emitted a PoC block, i.e. claims confirmation
}

const (
	pocBegin = "<<<POC>>>"
	pocEnd   = "<<<END>>>"
)

func buildWorkerQuestion(hypothesis, target string) string {
	var b strings.Builder
	b.WriteString("Investigate this hypothesis against the AUTHORIZED target and confirm it with a reproducible proof.\n")
	fmt.Fprintf(&b, "HYPOTHESIS: %s\nTARGET: %s\n\n", strings.TrimSpace(hypothesis), strings.TrimSpace(target))
	b.WriteString("Stay strictly on this target; do not touch anything out of scope.\n")
	b.WriteString("When (and ONLY when) you have confirmed the hypothesis, end your result with EXACTLY this block:\n")
	b.WriteString(pocBegin + "\n")
	b.WriteString("COMMAND: <one non-interactive shell command that reproduces the proof from a clean state>\n")
	b.WriteString("SUCCESS: <a substring that appears in that command's output only when the proof holds>\n")
	b.WriteString(pocEnd + "\n")
	b.WriteString("If you cannot confirm it, do NOT emit the block.")
	return b.String()
}

// RunWorkerIntent runs the agent for a capability against one intent and returns
// a structured finding. It is task-free (nil task/subtask -> flow-level context),
// so it never touches the task/subtask queue. Only the pentester role is wired
// today; other capabilities fall back to it.
func (fp *flowProvider) RunWorkerIntent(
	ctx context.Context, capability, hypothesis, target string,
) (WorkerFinding, error) {
	handler, err := fp.GetPentesterHandler(ctx, nil, nil)
	if err != nil {
		return WorkerFinding{}, fmt.Errorf("worker (%s) handler: %w", capability, err)
	}
	question := buildWorkerQuestion(hypothesis, target)
	if strings.EqualFold(capability, CapabilityVariant) {
		question = buildVariantQuestion(hypothesis, target, nil)
	}
	action := tools.PentesterAction{
		Question: question,
		Message:  "blackboard worker: " + strings.TrimSpace(hypothesis),
	}
	args, err := json.Marshal(action)
	if err != nil {
		return WorkerFinding{}, err
	}
	result, err := handler(ctx, tools.PentesterToolName, args)
	if err != nil {
		return WorkerFinding{}, err
	}
	poc, success, confirmed := parseWorkerPoC(result)
	return WorkerFinding{Summary: result, PoC: poc, SuccessIs: success, Confirmed: confirmed}, nil
}

// parseWorkerPoC extracts the COMMAND/SUCCESS lines from the agent's PoC block.
// ok is false (and poc empty) when no well-formed block with a command is
// present - such a finding is unconfirmed and can never be verified.
func parseWorkerPoC(result string) (poc, success string, ok bool) {
	i := strings.Index(result, pocBegin)
	if i < 0 {
		return "", "", false
	}
	rest := result[i+len(pocBegin):]
	j := strings.Index(rest, pocEnd)
	if j < 0 {
		return "", "", false
	}
	block := rest[:j]
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "COMMAND:"):
			poc = strings.TrimSpace(strings.TrimPrefix(line, "COMMAND:"))
		case strings.HasPrefix(line, "SUCCESS:"):
			success = strings.TrimSpace(strings.TrimPrefix(line, "SUCCESS:"))
		}
	}
	if poc == "" {
		return "", "", false
	}
	return poc, success, true
}
