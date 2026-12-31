package blackboard

import (
	"context"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"
)

// Board is the subset of the graph store the engine needs. *Store satisfies it;
// tests use a fake.
type Board interface {
	AddFact(ctx context.Context, f Fact) (int64, error)
	AddIntent(ctx context.Context, in Intent, sourceFactIDs []int64) (int64, error)
	ClaimOpenIntent(ctx context.Context, flowID int64, capability, workerID string) (Intent, bool, error)
	Conclude(ctx context.Context, intentID int64, dead bool, utilityDelta float64) error
	VerifyFact(ctx context.Context, factID int64, evidenceDigest string, confidence float64) error
	GoalReached(ctx context.Context, flowID int64) (bool, error)
	ListFacts(ctx context.Context, flowID int64) ([]Fact, error)
	ListHints(ctx context.Context, flowID int64) ([]string, error)
	AcquireReasonLease(ctx context.Context, flowID int64, holder string, ttl time.Duration) (bool, error)
	ReleaseReasonLease(ctx context.Context, flowID int64, holder string) error
	// RecordExperience folds one intent outcome into cross-flow memory (H1).
	RecordExperience(ctx context.Context, capability, objectiveKey string, verified bool, utilityDelta float64) error
	// ExperienceDeadEnd reports an objective tried deadEndTrials+ times, never verified.
	ExperienceDeadEnd(ctx context.Context, capability, objectiveKey string, deadEndTrials int) (bool, error)
	// RecordSkill stores a verified PoC as a reusable technique (H2).
	RecordSkill(ctx context.Context, capability, poc, successIs string) error
	// ListSkills returns the most-used techniques to seed the planner (H2).
	ListSkills(ctx context.Context, limit int) ([]Skill, error)
	// RecordLabel stores a claimed-vs-verified ground-truth label per candidate (H3).
	RecordLabel(ctx context.Context, capability string, claimed, verified bool, confidence float64) error
	// CapabilityReliability is a capability's measured precision of claimed proofs (H3).
	CapabilityReliability(ctx context.Context, capability string) (Reliability, error)
}

// ScopeChecker is the PERMANENT authorization gate. It decides whether a target
// is in the authorized scope. It is never bypassed, disabled, or made optional:
// the engine refuses to create an origin/goal, admit an intent, or act on one
// whose target is not Allowed. Only the scope CONTENT behind an implementation
// is configurable; an empty scope authorizes nothing.
type ScopeChecker interface {
	// Allowed reports whether target is in authorized scope, with a reason when not.
	Allowed(ctx context.Context, target string) (bool, string)
}

// ProposedIntent is a hypothesis the Reasoner wants to add. Target is the asset
// the intent would act against and is scope-checked before the intent is admitted.
type ProposedIntent struct {
	Hypothesis    string
	CapabilityTag string
	Target        string
	SourceFactIDs []int64
}

// Reasoner reads the board and proposes new intents toward the goal (the planner).
type Reasoner interface {
	Propose(ctx context.Context, flowID int64, facts []Fact, hints []string) ([]ProposedIntent, error)
}

// CandidateFact is a finding a worker produced; it must pass the Verifier before
// it becomes a verified Fact and earns reward.
type CandidateFact struct {
	Content   string
	Target    string
	GoalProof bool   // the worker believes this proves the goal
	PoC       string // command that reproduces the finding (the verifier re-runs it)
	SuccessIs string // optional substring that must appear in PoC output to count as proof
}

// WorkerResult is the outcome of one OODA act step on an intent.
type WorkerResult struct {
	Candidates []CandidateFact
}

// Worker runs the Observe-Orient-Decide-Act step for one claimed intent and
// returns candidate facts. Target is the intent's asset (already scope-checked).
type Worker interface {
	Capability() string
	Execute(ctx context.Context, intent Intent, facts []Fact) (WorkerResult, error)
}

// Verifier is the deterministic D1 gate: a candidate becomes a verified fact only
// if its PoC/evidence re-runs from clean state. It returns the evidence digest and
// a confidence. Unverified candidates never earn positive reward (this closes the
// hallucination -> memory feedback loop).
type Verifier interface {
	Verify(ctx context.Context, c CandidateFact) (verified bool, evidenceDigest string, confidence float64)
}

// EngineConfig tunes the loop.
type EngineConfig struct {
	WorkerID      string
	ReasonTTL     time.Duration // reason-lease hold time
	MaxCycles     int           // safety bound on loop iterations
	RewardVerify  float64       // utility delta for a verified result
	PenaltyDead   float64       // utility delta (negative) for a dead end
	DeadEndTrials int           // cross-flow failures before an objective is skipped (H1)
	SkillHints    int           // how many known techniques to feed the planner (H2)
}

func (c *EngineConfig) withDefaults() {
	if c.WorkerID == "" {
		c.WorkerID = "engine"
	}
	if c.ReasonTTL == 0 {
		c.ReasonTTL = 30 * time.Second
	}
	if c.MaxCycles == 0 {
		c.MaxCycles = 1000
	}
	if c.RewardVerify == 0 {
		c.RewardVerify = 1
	}
	if c.PenaltyDead == 0 {
		c.PenaltyDead = -1
	}
	if c.DeadEndTrials == 0 {
		c.DeadEndTrials = 3
	}
	if c.SkillHints == 0 {
		c.SkillHints = 10
	}
}

// Engine drives origin->goal state-space search over the blackboard. It is
// constructed only when PENTAGI_ENGINE=blackboard; the linear queue path never
// reaches here.
type Engine struct {
	board   Board
	scope   ScopeChecker
	reason  Reasoner
	workers map[string]Worker // by capability
	verify  Verifier
	cfg     EngineConfig
	log     logrus.FieldLogger
}

// NewEngine wires the engine. scope is mandatory - a nil scope checker is a
// programming error and panics rather than silently running unauthorized.
func NewEngine(board Board, scope ScopeChecker, reason Reasoner, verify Verifier, workers []Worker, cfg EngineConfig, log logrus.FieldLogger) *Engine {
	if scope == nil {
		panic("blackboard: ScopeChecker is mandatory (the authorization gate must never be nil)")
	}
	if log == nil {
		log = logrus.StandardLogger()
	}
	cfg.withDefaults()
	wm := make(map[string]Worker, len(workers))
	for _, w := range workers {
		wm[w.Capability()] = w
	}
	return &Engine{board: board, scope: scope, reason: reason, workers: wm, verify: verify, cfg: cfg, log: log}
}

// Bootstrap creates the origin and goal facts for a flow after scope-checking
// the origin target. Returns an error (and creates nothing) if the origin is out
// of scope - the gate's first enforcement point.
func (e *Engine) Bootstrap(ctx context.Context, flowID int64, originTarget, goalDesc string) error {
	if ok, reason := e.scope.Allowed(ctx, originTarget); !ok {
		return fmt.Errorf("origin %q is out of authorized scope: %s", originTarget, reason)
	}
	if _, err := e.board.AddFact(ctx, Fact{FlowID: flowID, Kind: KindOrigin, Content: originTarget, Verified: true, Confidence: 1, CreatedBy: e.cfg.WorkerID}); err != nil {
		return fmt.Errorf("add origin fact: %w", err)
	}
	if _, err := e.board.AddFact(ctx, Fact{FlowID: flowID, Kind: KindGoal, Content: goalDesc, CreatedBy: e.cfg.WorkerID}); err != nil {
		return fmt.Errorf("add goal fact: %w", err)
	}
	return nil
}

// Run searches until the goal is verified, no progress can be made, or MaxCycles
// is hit. It returns true if the goal was reached.
func (e *Engine) Run(ctx context.Context, flowID int64) (bool, error) {
	for cycle := 0; cycle < e.cfg.MaxCycles; cycle++ {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if done, err := e.board.GoalReached(ctx, flowID); err != nil {
			return false, err
		} else if done {
			return true, nil
		}

		// Plan under the reason-lease so only one worker generates intents.
		if err := e.reasonOnce(ctx, flowID); err != nil {
			e.log.WithError(err).Warn("blackboard: reason step failed")
		}

		// Act on one claimed intent across all capabilities. If nothing is
		// claimable this cycle, the search frontier is exhausted.
		acted, err := e.actOnce(ctx, flowID)
		if err != nil {
			return false, err
		}
		if !acted {
			// No open intent for any worker and planning produced none: stop.
			return e.board.GoalReached(ctx, flowID)
		}
	}
	return e.board.GoalReached(ctx, flowID)
}

func (e *Engine) reasonOnce(ctx context.Context, flowID int64) error {
	ok, err := e.board.AcquireReasonLease(ctx, flowID, e.cfg.WorkerID, e.cfg.ReasonTTL)
	if err != nil || !ok {
		return err // someone else is planning, or an error; skip this cycle
	}
	defer func() { _ = e.board.ReleaseReasonLease(ctx, flowID, e.cfg.WorkerID) }()

	facts, err := e.board.ListFacts(ctx, flowID)
	if err != nil {
		return err
	}
	hints, err := e.board.ListHints(ctx, flowID)
	if err != nil {
		return err
	}
	// H2: feed the planner known-working techniques so proven methods are reused.
	if skills, serr := e.board.ListSkills(ctx, e.cfg.SkillHints); serr == nil {
		for _, sk := range skills {
			hints = append(hints, "known technique ("+sk.Capability+"): "+sk.PoC)
		}
	}
	// H3: tell the planner each capability's measured precision so it can weigh trust.
	for capability := range e.workers {
		if r, rerr := e.board.CapabilityReliability(ctx, capability); rerr == nil && r.Claimed > 0 {
			hints = append(hints, fmt.Sprintf("capability %q track record: %.0f%% of claimed proofs verified (%d/%d)", capability, r.Precision*100, r.Confirmed, r.Claimed))
		}
	}
	proposals, err := e.reason.Propose(ctx, flowID, facts, hints)
	if err != nil {
		return err
	}
	for _, p := range proposals {
		// Gate enforcement point #2: refuse to admit an intent whose target is
		// out of scope. A proposal that implies an unauthorized asset is dropped.
		if ok, reason := e.scope.Allowed(ctx, p.Target); !ok {
			e.log.WithField("target", p.Target).WithField("reason", reason).
				Warn("blackboard: dropped out-of-scope intent proposal")
			continue
		}
		// H1: skip objectives that repeatedly dead-ended across flows.
		key := ObjectiveKey(p.Hypothesis)
		if dead, derr := e.board.ExperienceDeadEnd(ctx, p.CapabilityTag, key, e.cfg.DeadEndTrials); derr == nil && dead {
			e.log.WithField("hypothesis", p.Hypothesis).
				Info("blackboard: skipped known dead-end objective (experience memory)")
			continue
		}
		if _, err := e.board.AddIntent(ctx, Intent{
			FlowID: flowID, Hypothesis: p.Hypothesis, CapabilityTag: p.CapabilityTag, Target: p.Target,
		}, p.SourceFactIDs); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) actOnce(ctx context.Context, flowID int64) (bool, error) {
	for capability, w := range e.workers {
		intent, ok, err := e.board.ClaimOpenIntent(ctx, flowID, capability, e.cfg.WorkerID)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		return true, e.runIntent(ctx, flowID, intent, w)
	}
	return false, nil
}

func (e *Engine) runIntent(ctx context.Context, flowID int64, intent Intent, w Worker) error {
	facts, err := e.board.ListFacts(ctx, flowID)
	if err != nil {
		return err
	}
	res, err := w.Execute(ctx, intent, facts)
	if err != nil {
		// Execution error is a dead end for this intent, not a verified disproof.
		if cerr := e.board.Conclude(ctx, intent.ID, true, e.cfg.PenaltyDead); cerr != nil {
			return cerr
		}
		return e.board.RecordExperience(ctx, intent.CapabilityTag, ObjectiveKey(intent.Hypothesis), false, e.cfg.PenaltyDead)
	}

	anyVerified := false
	for _, c := range res.Candidates {
		// Gate enforcement point #3: never accept a fact about an out-of-scope
		// asset, even if a worker produced it.
		if ok, reason := e.scope.Allowed(ctx, c.Target); !ok {
			e.log.WithField("target", c.Target).WithField("reason", reason).
				Warn("blackboard: discarded out-of-scope candidate fact")
			continue
		}
		verified, digest, conf := e.verify.Verify(ctx, c)
		// H3: the verdict is the ground-truth label for the worker's claim.
		if lerr := e.board.RecordLabel(ctx, w.Capability(), c.GoalProof, verified, conf); lerr != nil {
			e.log.WithError(lerr).Warn("blackboard: failed to record label")
		}
		kind := KindFact
		if c.GoalProof && verified {
			kind = KindGoal
		}
		id, err := e.board.AddFact(ctx, Fact{
			FlowID: flowID, Kind: kind, Content: c.Content,
			EvidenceDigest: digest, Verified: verified, Confidence: conf, CreatedBy: w.Capability(),
		})
		if err != nil {
			return err
		}
		if verified {
			anyVerified = true
			if err := e.board.VerifyFact(ctx, id, digest, conf); err != nil {
				return err
			}
			// H2: a verified candidate with a PoC becomes a reusable skill.
			if c.PoC != "" {
				if serr := e.board.RecordSkill(ctx, w.Capability(), c.PoC, c.SuccessIs); serr != nil {
					e.log.WithError(serr).Warn("blackboard: failed to record skill")
				}
			}
		}
	}

	// Reward: a verified result raises the intent's utility (self-evolving
	// signal); a dead end lowers it. Only verified facts earn positive reward.
	key := ObjectiveKey(intent.Hypothesis)
	if anyVerified {
		if cerr := e.board.Conclude(ctx, intent.ID, false, e.cfg.RewardVerify); cerr != nil {
			return cerr
		}
		return e.board.RecordExperience(ctx, intent.CapabilityTag, key, true, e.cfg.RewardVerify)
	}
	if cerr := e.board.Conclude(ctx, intent.ID, true, e.cfg.PenaltyDead); cerr != nil {
		return cerr
	}
	return e.board.RecordExperience(ctx, intent.CapabilityTag, key, false, e.cfg.PenaltyDead)
}
