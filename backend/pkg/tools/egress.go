package tools

import (
	"context"
	"sync"

	"pentagi/pkg/blackboard"

	"github.com/sirupsen/logrus"
)

// Per-flow egress scope registry. A flow with a configured authorization scope
// registers it here; host-exec command execution then AUDITS (logs, never
// blocks) any destination in a command that falls outside that scope. This is a
// best-effort observability layer on top of the permanent target gate - it does
// not sandbox the host. Flows without a registered scope are never audited, so
// the existing linear-queue behaviour is unchanged.
var flowEgressScopes sync.Map // flowID(int64) -> *blackboard.ConfigScope

// SetFlowEgressScope registers (or replaces) a flow's egress audit scope. An
// all-empty scope clears the entry (nothing to audit against).
func SetFlowEgressScope(flowID int64, allow, deny []string) {
	if len(allow) == 0 && len(deny) == 0 {
		flowEgressScopes.Delete(flowID)
		return
	}
	flowEgressScopes.Store(flowID, blackboard.NewConfigScope(allow, deny))
}

// ClearFlowEgressScope drops a flow's egress scope (e.g. when the flow finishes).
func ClearFlowEgressScope(flowID int64) { flowEgressScopes.Delete(flowID) }

// AuditEgress logs any out-of-scope destinations named in command for a flow
// that has a registered scope. It never returns an error and never blocks
// execution (log + allow). No-op for flows with no registered scope. It is the
// single audit entry point for both the terminal tool (agent shell) and the
// blackboard engine's host-exec PoC runner.
func AuditEgress(ctx context.Context, flowID int64, command string, log logrus.FieldLogger) {
	v, ok := flowEgressScopes.Load(flowID)
	if !ok {
		return
	}
	scope, _ := v.(*blackboard.ConfigScope)
	offenders := blackboard.ScanCommandEgress(scope, command)
	if len(offenders) == 0 {
		return
	}
	if log == nil {
		log = logrus.StandardLogger()
	}
	_ = ctx
	log.WithFields(logrus.Fields{
		"flow_id":           flowID,
		"out_of_scope":      offenders,
		"egress_audit":      true,
		"command_truncated": truncateString(command, 500),
	}).Warn("host command reaches out-of-scope destination(s) (audit only; not blocked)")
}
