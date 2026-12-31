package blackboard

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/lib/pq"
)

// FlowScope is a flow's stored authorization scope (the GUI-editable allow/deny
// rules). It is the persisted form of ConfigScope.
type FlowScope struct {
	Allow []string
	Deny  []string
}

// Configured reports whether any rule is set. An all-empty scope means the flow
// has no per-flow scope (callers fall back to the env default / skip egress).
func (fs FlowScope) Configured() bool { return len(fs.Allow) > 0 || len(fs.Deny) > 0 }

// SetFlowScope upserts a flow's scope rules. Empty slices clear that side.
func (s *Store) SetFlowScope(ctx context.Context, flowID int64, allow, deny []string) error {
	const q = `INSERT INTO bb_flow_scope (flow_id, allow_rules, deny_rules, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (flow_id) DO UPDATE
		SET allow_rules = EXCLUDED.allow_rules,
		    deny_rules  = EXCLUDED.deny_rules,
		    updated_at  = now()`
	if _, err := s.db.ExecContext(ctx, q, flowID, pq.Array(cleanRules(allow)), pq.Array(cleanRules(deny))); err != nil {
		return fmt.Errorf("set flow scope: %w", err)
	}
	return nil
}

// GetFlowScope reads a flow's stored scope. A missing row returns an empty,
// unconfigured FlowScope and no error.
func (s *Store) GetFlowScope(ctx context.Context, flowID int64) (FlowScope, error) {
	const q = `SELECT allow_rules, deny_rules FROM bb_flow_scope WHERE flow_id = $1`
	var allow, deny pq.StringArray
	err := s.db.QueryRowContext(ctx, q, flowID).Scan(&allow, &deny)
	if err == sql.ErrNoRows {
		return FlowScope{}, nil
	}
	if err != nil {
		return FlowScope{}, fmt.Errorf("get flow scope: %w", err)
	}
	return FlowScope{Allow: []string(allow), Deny: []string(deny)}, nil
}

// cleanRules trims and drops blank rules so a stray comma never stores "".
func cleanRules(in []string) []string {
	out := make([]string, 0, len(in))
	for _, r := range in {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// egressToken matches things in a shell command that plausibly name a network
// destination: http(s) URLs, bracketed IPv6, and bare host / host:port / IP
// tokens. It is deliberately broad on the left (captures candidates) and the
// parse+scope check below is what decides; a token that is not a real target is
// dropped, not flagged.
var egressToken = regexp.MustCompile(`(?i)(?:https?://)?(?:\[[0-9a-f:]+\](?::\d+)?|[a-z0-9][a-z0-9._-]*\.[a-z0-9._-]+(?::\d+)?|\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?)`)

// ScanCommandEgress extracts the network destinations named in a shell command
// and returns those NOT authorized by scope. It never blocks - callers use it to
// audit (log) out-of-scope egress. A nil/empty scope returns nil (nothing to
// check against). This is a best-effort heuristic layer on top of the permanent
// target gate, not a sandbox: obfuscated destinations (base64, variables) are
// not caught.
func ScanCommandEgress(scope *ConfigScope, command string) []string {
	if scope == nil || (len(scope.Allow) == 0 && len(scope.Deny) == 0) {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range egressToken.FindAllString(command, -1) {
		cand := strings.Trim(m, "'\"`,;|()")
		if cand == "" {
			continue
		}
		// Only treat it as a destination if it parses as a real target; this
		// drops version strings, file.ext tokens that aren't hosts, etc. that
		// nonetheless won't resolve - parseTarget rejects obviously bad hosts.
		tgt, err := parseTarget(cand)
		if err != nil {
			continue
		}
		if ok, _ := scope.Allowed(context.Background(), cand); ok {
			continue
		}
		// Report the normalized host(:port) so scheme/quoting variants of the
		// same destination collapse to one entry.
		canon := tgt.host
		if tgt.port != "" {
			canon = tgt.host + ":" + tgt.port
		}
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	return out
}
