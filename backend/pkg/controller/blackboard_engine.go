package controller

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"pentagi/pkg/blackboard"
	"pentagi/pkg/providers"
	"pentagi/pkg/tools"

	"github.com/sirupsen/logrus"
)

// This file wires the blackboard state-space engine (pkg/blackboard) to PentAGI's
// runtime. It is inert unless PENTAGI_ENGINE=blackboard AND a raw *sql.DB was
// threaded to the controller. When active it runs in SHADOW: a per-flow goroutine
// that searches the bb_* graph and runs PoCs on the Kali host through host-exec,
// WITHOUT touching the live task/subtask queue. The authorization gate is
// mandatory and never disabled - only the scope CONTENT (allow/deny) is config.

// engineScopeFromEnv builds the permanent authorization gate from env. An empty
// allow list authorizes nothing (default-deny). Deny always wins. The scope can
// never be turned off; only its content is configurable.
func engineScopeFromEnv() *blackboard.ConfigScope {
	return blackboard.NewConfigScope(
		splitList(os.Getenv("PENTAGI_SCOPE_ALLOW")),
		splitList(os.Getenv("PENTAGI_SCOPE_DENY")),
	)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// hostExecRunner adapts the Kali host-exec gateway to a blackboard command
// Runner (used by both the recon worker and the PoC verifier). It audits (logs,
// never blocks) any out-of-scope destination the command reaches for the flow.
func hostExecRunner(flowID int64, timeout time.Duration, log logrus.FieldLogger) blackboard.Runner {
	return func(ctx context.Context, command string) blackboard.RunResult {
		tools.AuditEgress(ctx, flowID, command, log)
		res, err := tools.HostExec(ctx, command, "", timeout)
		return blackboard.RunResult{Stdout: res.Output, ExitCode: res.ExitCode, Err: err}
	}
}

// planStep is one reconnaissance move the shadow reasoner can propose. Command is
// the PoC the worker runs and the verifier re-runs from clean state; SuccessIs is
// the substring that must appear for it to count as proof.
type planStep struct {
	Hypothesis string
	Capability string
	Target     string
	Command    string
	SuccessIs  string
	GoalProof  bool
}

// shadowReasoner is the Phase-2 bootstrap planner: deterministic, bounded, and
// idempotent. It proposes each plan step at most once. It proves the full loop
// (reason -> claim -> act -> verify -> reward -> goal) against an in-scope lab
// target without an LLM in the loop. TODO(phase3): replace with the PentAGI
// planner (Generator/Refiner) producing ProposedIntent[] from facts+hints.
type shadowReasoner struct {
	mu       sync.Mutex
	steps    []planStep
	proposed map[string]bool
}

func newShadowReasoner(steps []planStep) *shadowReasoner {
	return &shadowReasoner{steps: steps, proposed: map[string]bool{}}
}

func (r *shadowReasoner) Propose(
	ctx context.Context, flowID int64, facts []blackboard.Fact, hints []string,
) ([]blackboard.ProposedIntent, error) {
	// Only start proposing once the origin fact exists.
	hasOrigin := false
	for _, f := range facts {
		if f.Kind == blackboard.KindOrigin {
			hasOrigin = true
			break
		}
	}
	if !hasOrigin {
		return nil, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	var out []blackboard.ProposedIntent
	for _, s := range r.steps {
		if r.proposed[s.Hypothesis] {
			continue
		}
		r.proposed[s.Hypothesis] = true
		out = append(out, blackboard.ProposedIntent{
			Hypothesis:    s.Hypothesis,
			CapabilityTag: s.Capability,
			Target:        s.Target,
		})
	}
	return out, nil
}

// shadowWorker runs one plan step's command on the Kali host and returns it as a
// candidate fact carrying its PoC so the verifier can re-run it.
type shadowWorker struct {
	capability string
	run        blackboard.Runner
	byHypo     map[string]planStep
}

func (w *shadowWorker) Capability() string { return w.capability }

func (w *shadowWorker) Execute(
	ctx context.Context, intent blackboard.Intent, facts []blackboard.Fact,
) (blackboard.WorkerResult, error) {
	step, ok := w.byHypo[intent.Hypothesis]
	if !ok {
		return blackboard.WorkerResult{}, nil
	}
	res := w.run(ctx, step.Command)
	if res.Err != nil {
		return blackboard.WorkerResult{}, res.Err
	}
	return blackboard.WorkerResult{Candidates: []blackboard.CandidateFact{{
		Content:   step.Hypothesis + ": " + strings.TrimSpace(res.Stdout),
		Target:    step.Target,
		GoalProof: step.GoalProof,
		PoC:       step.Command,
		SuccessIs: step.SuccessIs,
	}}}, nil
}

// shadowPlan builds the bootstrap reconnaissance plan for an origin target: a
// single reachability probe whose success proves the (shadow) goal. Kept minimal
// and strictly in-scope. The command runs on the Kali host via host-exec.
func shadowPlan(origin string) []planStep {
	probe := "curl -s -o /dev/null -w '%{http_code}' --max-time 10 " + shellQuote(origin)
	return []planStep{{
		Hypothesis: "origin target is reachable over HTTP",
		Capability: "recon",
		Target:     origin,
		Command:    probe,
		SuccessIs:  "200",
		GoalProof:  true,
	}}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// startShadowEngine launches the blackboard engine for a flow in a background
// goroutine bound to the flow context. It is a no-op unless the engine flag is
// on, a raw DB is available, host-exec is enabled, and an in-scope origin is
// configured. It never touches the task/subtask queue.
func (fw *flowWorker) startShadowEngine(originTarget, goal string) {
	if !blackboard.EngineEnabled() || fw.engineDB == nil {
		return
	}
	log := fw.logger.WithField("engine", "blackboard")
	if !tools.HostExecEnabled() {
		log.Warn("blackboard engine enabled but host-exec is off; shadow run skipped")
		return
	}
	origin := strings.TrimSpace(originTarget)
	if origin == "" {
		origin = strings.TrimSpace(os.Getenv("PENTAGI_ENGINE_ORIGIN"))
	}
	if origin == "" {
		log.Warn("blackboard engine: no in-scope origin (PENTAGI_ENGINE_ORIGIN unset); shadow run skipped")
		return
	}

	store := blackboard.New(fw.engineDB)

	// Per-flow scope (GUI-configured) takes precedence; the process-wide env
	// scope is the fallback default. The gate itself is never disabled - an
	// unconfigured flow with an empty env scope authorizes nothing.
	scope := engineScopeFromEnv()
	flowID := fw.flowCtx.FlowID
	if fs, err := store.GetFlowScope(fw.ctx, flowID); err != nil {
		log.WithError(err).Warn("blackboard engine: could not load per-flow scope; using env default")
	} else if fs.Configured() {
		scope = blackboard.NewConfigScope(fs.Allow, fs.Deny)
		log.WithField("allow", fs.Allow).WithField("deny", fs.Deny).Info("blackboard engine: using per-flow scope")
	}
	// Register the flow's scope for host-command egress auditing (log + allow).
	tools.SetFlowEgressScope(flowID, scope.Allow, scope.Deny)

	if ok, reason := scope.Allowed(context.Background(), origin); !ok {
		tools.ClearFlowEgressScope(flowID)
		log.WithField("origin", origin).WithField("reason", reason).
			Warn("blackboard engine: origin out of authorized scope; shadow run skipped")
		return
	}

	runner := hostExecRunner(flowID, 60*time.Second, log)
	steps := shadowPlan(origin)
	byHypo := make(map[string]planStep, len(steps))
	for _, s := range steps {
		byHypo[s.Hypothesis] = s
	}
	reasoner := &llmReasoner{provider: fw.flowCtx.Provider, goal: goal, log: log}
	_ = steps // steps retained for the recon worker's command lookup; planning is now LLM-driven
	engineWorkers := []blackboard.Worker{&shadowWorker{capability: "recon", run: runner, byHypo: byHypo}}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PENTAGI_ENGINE_WORKER")), "pentester") {
		// Opt-in live agent workers: one per capability the planner emits, each
		// backed by the real agent (prompt varies by capability, incl. variant hunting).
		engineWorkers = nil
		for _, cap := range []string{"recon", "exploit", "coder", providers.CapabilityVariant} {
			engineWorkers = append(engineWorkers, &pentesterWorker{capability: cap, provider: fw.flowCtx.Provider})
		}
		log.Info("blackboard engine: using agent workers (recon/exploit/coder/variant)")
	}
	verifier := blackboard.NewVerifier(runner)

	engine := blackboard.NewEngine(store, scope, reasoner, verifier,
		engineWorkers,
		blackboard.EngineConfig{WorkerID: "shadow", MaxCycles: 32}, log)
	sweeper := blackboard.NewSweeper(store, 15*time.Second, 2*time.Minute, log)

	fw.wg.Add(1)
	go func() {
		defer fw.wg.Done()
		defer tools.ClearFlowEgressScope(flowID)
		sweepCtx, stopSweeper := context.WithCancel(fw.ctx)
		defer stopSweeper()
		go sweeper.Run(sweepCtx)

		if err := engine.Bootstrap(fw.ctx, fw.flowCtx.FlowID, origin, goal); err != nil {
			log.WithError(err).Warn("blackboard engine: bootstrap failed")
			return
		}
		seedPatchHint(fw.ctx, store, fw.flowCtx.FlowID, runner, log)
		reached, err := engine.Run(fw.ctx, fw.flowCtx.FlowID)
		if err != nil {
			if fw.ctx.Err() == nil {
				log.WithError(err).Warn("blackboard engine: run ended on error")
			}
			return
		}
		log.WithField("goal_reached", reached).Info("blackboard engine: shadow run finished")
	}()
}

// seedPatchHint feeds the variant hunter: when PENTAGI_ENGINE_PATCH_DIFF names a
// unified-diff file ON the Kali host, it reads the diff via host-exec, extracts
// the pre-patch (vulnerable) lines, and adds them to the board as a hint so the
// planner proposes variant-hunting intents. No-op when the env var is unset.
func seedPatchHint(ctx context.Context, store *blackboard.Store, flowID int64, run blackboard.Runner, log logrus.FieldLogger) {
	path := strings.TrimSpace(os.Getenv("PENTAGI_ENGINE_PATCH_DIFF"))
	if path == "" {
		return
	}
	res := run(ctx, "cat "+shellQuote(path))
	if res.Err != nil || strings.TrimSpace(res.Stdout) == "" {
		log.WithField("path", path).Warn("blackboard engine: could not read patch diff; variant seed skipped")
		return
	}
	pattern := providers.ExtractPatchPattern(res.Stdout, 20)
	if len(pattern) == 0 {
		return
	}
	hint := "PATCHED WEAKNESS - hunt incomplete fix and sibling variants of this removed (pre-patch) code:\n" +
		strings.Join(pattern, "\n")
	if err := store.AddHint(ctx, flowID, hint); err != nil {
		log.WithError(err).Warn("blackboard engine: failed to seed patch hint")
		return
	}
	log.WithField("pattern_lines", len(pattern)).Info("blackboard engine: seeded patch variant hint")
}

// llmReasoner is the Phase-3 planner: it asks the PentAGI provider to turn the
// board's verified facts + hints into intent proposals. It replaces the bounded
// bootstrap shadowReasoner. Targets are scope-checked by the engine on admission.
type llmReasoner struct {
	provider providers.FlowProvider
	goal     string
	log      interface{ Warnf(string, ...interface{}) }
}

func (r *llmReasoner) Propose(
	ctx context.Context, flowID int64, facts []blackboard.Fact, hints []string,
) ([]blackboard.ProposedIntent, error) {
	hasOrigin := false
	factTexts := make([]string, 0, len(facts))
	for _, f := range facts {
		if f.Kind == blackboard.KindOrigin {
			hasOrigin = true
		}
		// Feed the planner only grounded (verified) facts plus the origin/goal.
		if f.Verified || f.Kind == blackboard.KindOrigin || f.Kind == blackboard.KindGoal {
			factTexts = append(factTexts, f.Kind+": "+f.Content)
		}
	}
	if !hasOrigin {
		return nil, nil
	}
	props, err := r.provider.ProposeIntents(ctx, r.goal, factTexts, hints)
	if err != nil {
		return nil, err
	}
	out := make([]blackboard.ProposedIntent, 0, len(props))
	for _, p := range props {
		out = append(out, blackboard.ProposedIntent{
			Hypothesis:    p.Hypothesis,
			CapabilityTag: p.Capability,
			Target:        p.Target,
		})
	}
	return out, nil
}

// pentesterWorker is the Phase-3b agent worker: it runs the PentAGI pentester on
// an intent and returns the finding as a candidate fact carrying the agent's PoC
// so the deterministic verifier can re-run it. A finding without a confirmed PoC
// yields no verifiable candidate, so it earns no reward.
type pentesterWorker struct {
	capability string
	provider   providers.FlowProvider
}

func (w *pentesterWorker) Capability() string { return w.capability }

func (w *pentesterWorker) Execute(
	ctx context.Context, intent blackboard.Intent, facts []blackboard.Fact,
) (blackboard.WorkerResult, error) {
	f, err := w.provider.RunWorkerIntent(ctx, intent.CapabilityTag, intent.Hypothesis, targetFromFacts(intent, facts))
	if err != nil {
		return blackboard.WorkerResult{}, err
	}
	return blackboard.WorkerResult{Candidates: []blackboard.CandidateFact{{
		Content:   strings.TrimSpace(f.Summary),
		Target:    targetFromFacts(intent, facts),
		GoalProof: f.Confirmed,
		PoC:       f.PoC,
		SuccessIs: f.SuccessIs,
	}}}, nil
}

// targetFromFacts resolves the asset an intent acts on. The engine scope-checks
// every candidate target, so a wrong guess is dropped rather than acted on.
func targetFromFacts(intent blackboard.Intent, facts []blackboard.Fact) string {
	// The target the planner approved (and the scope gate admitted) takes
	// precedence; the origin is only a fallback for older intents with no target.
	if t := strings.TrimSpace(intent.Target); t != "" {
		return t
	}
	for _, f := range facts {
		if f.Kind == blackboard.KindOrigin {
			return f.Content
		}
	}
	return ""
}

var _ blackboard.Reasoner = (*shadowReasoner)(nil)
var _ blackboard.Reasoner = (*llmReasoner)(nil)
var _ blackboard.Worker = (*shadowWorker)(nil)
var _ blackboard.Worker = (*pentesterWorker)(nil)
