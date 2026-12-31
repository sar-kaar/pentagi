package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"pentagi/pkg/database"
	"pentagi/pkg/providers/pconfig"
)

// IntentProposal is one hypothesis the planner proposes for the blackboard
// state-space engine. Target is the asset the intent would act against; the
// engine scope-checks it (the permanent authorization gate) before admitting it.
type IntentProposal struct {
	Hypothesis string `json:"hypothesis"`
	Capability string `json:"capability"`
	Target     string `json:"target"`
}

// proposalEnvelope tolerates either a bare JSON array or an object wrapping the
// array under "intents" (models do both).
type proposalEnvelope struct {
	Intents []IntentProposal `json:"intents"`
}

const proposeIntentsSystemPrompt = `You are the planner of an autonomous security engine that searches from known facts toward a goal.
Given the goal, the verified facts, and any hints, propose the next concrete hypotheses to test.
Rules:
- Output ONLY a JSON array, no prose, no code fences.
- Each element: {"hypothesis": string, "capability": "recon"|"exploit"|"coder", "target": string}.
- "target" MUST be a single host, host:port, or URL that the hypothesis acts against. Never invent out-of-scope targets; reuse targets already present in the facts/goal.
- Propose at most 5 high-value, non-duplicate hypotheses. If nothing new is worth trying, output [].`

// ProposeIntents asks the model to turn the current goal + verified facts +
// hints into concrete intent proposals for the blackboard engine. It writes a
// generator msgchain row but creates no task/subtask (the linear queue is not
// touched). Targets are scope-checked by the engine, never here.
func (fp *flowProvider) ProposeIntents(
	ctx context.Context, goal string, facts, hints []string,
) ([]IntentProposal, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "GOAL:\n%s\n\nVERIFIED FACTS:\n", strings.TrimSpace(goal))
	if len(facts) == 0 {
		b.WriteString("(none yet)\n")
	}
	for _, f := range facts {
		fmt.Fprintf(&b, "- %s\n", f)
	}
	if len(hints) > 0 {
		b.WriteString("\nHINTS:\n")
		for _, h := range hints {
			fmt.Fprintf(&b, "- %s\n", h)
		}
	}

	out, err := fp.performSimpleChain(
		ctx, nil, nil,
		pconfig.OptionsTypeSimpleJSON, database.MsgchainTypeGenerator,
		proposeIntentsSystemPrompt, b.String(),
	)
	if err != nil {
		return nil, fmt.Errorf("propose intents: %w", err)
	}
	return parseIntentProposals(out)
}

// parseIntentProposals extracts the proposal list from a model reply, tolerating
// code fences and either an array or an {"intents": [...]} envelope. Entries with
// an empty hypothesis or target are dropped; an empty capability defaults to
// "recon". It never errors on an empty-but-valid result.
func parseIntentProposals(s string) ([]IntentProposal, error) {
	s = strings.TrimSpace(s)
	if fenced := stripCodeFence(s); fenced != "" {
		s = fenced
	}
	if s == "" {
		return nil, nil
	}

	var list []IntentProposal
	if err := json.Unmarshal([]byte(s), &list); err != nil {
		var env proposalEnvelope
		if err2 := json.Unmarshal([]byte(s), &env); err2 != nil {
			return nil, fmt.Errorf("unparseable intent proposals: %w", err)
		}
		list = env.Intents
	}

	var out []IntentProposal
	for _, p := range list {
		p.Hypothesis = strings.TrimSpace(p.Hypothesis)
		p.Target = strings.TrimSpace(p.Target)
		p.Capability = strings.TrimSpace(p.Capability)
		if p.Hypothesis == "" || p.Target == "" {
			continue
		}
		if p.Capability == "" {
			p.Capability = "recon"
		}
		out = append(out, p)
	}
	return out, nil
}

// stripCodeFence returns the contents of a ```...``` block if the string is one,
// else "".
func stripCodeFence(s string) string {
	if !strings.HasPrefix(s, "```") {
		return ""
	}
	s = strings.TrimPrefix(s, "```")
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:] // drop an optional language tag line (```json)
	}
	if i := strings.LastIndex(s, "```"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
