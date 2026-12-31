package blackboard

import (
	"context"
	"strings"
	"testing"
	"time"
)

// --- fakes ---

type label struct {
	capability string
	claimed    bool
	verified   bool
}

type fakeBoard struct {
	facts   []Fact
	intents []*Intent
	nextID  int64
	lease   string
	exp     map[string]*ExperienceStat
	skills  []Skill
	labels  []label
}

func (b *fakeBoard) id() int64 { b.nextID++; return b.nextID }

func (b *fakeBoard) AddFact(_ context.Context, f Fact) (int64, error) {
	f.ID = b.id()
	b.facts = append(b.facts, f)
	return f.ID, nil
}
func (b *fakeBoard) AddIntent(_ context.Context, in Intent, _ []int64) (int64, error) {
	in.ID = b.id()
	in.Status = StatusOpen
	cp := in
	b.intents = append(b.intents, &cp)
	return in.ID, nil
}
func (b *fakeBoard) ClaimOpenIntent(_ context.Context, _ int64, capability, worker string) (Intent, bool, error) {
	for _, in := range b.intents {
		if in.Status == StatusOpen && (in.CapabilityTag == "" || in.CapabilityTag == capability) {
			in.Status = StatusClaimed
			in.WorkerID = worker
			return *in, true, nil
		}
	}
	return Intent{}, false, nil
}
func (b *fakeBoard) Conclude(_ context.Context, id int64, dead bool, delta float64) error {
	for _, in := range b.intents {
		if in.ID == id {
			in.Utility += delta
			if dead {
				in.Status = StatusDead
			} else {
				in.Status = StatusConcluded
			}
		}
	}
	return nil
}
func (b *fakeBoard) VerifyFact(_ context.Context, id int64, digest string, conf float64) error {
	for i := range b.facts {
		if b.facts[i].ID == id {
			b.facts[i].Verified = true
			b.facts[i].EvidenceDigest = digest
			b.facts[i].Confidence = conf
		}
	}
	return nil
}
func (b *fakeBoard) GoalReached(_ context.Context, _ int64) (bool, error) {
	for _, f := range b.facts {
		if f.Kind == KindGoal && f.Verified {
			return true, nil
		}
	}
	return false, nil
}
func (b *fakeBoard) ListFacts(_ context.Context, _ int64) ([]Fact, error)   { return b.facts, nil }
func (b *fakeBoard) ListHints(_ context.Context, _ int64) ([]string, error) { return nil, nil }
func (b *fakeBoard) AcquireReasonLease(_ context.Context, _ int64, holder string, _ time.Duration) (bool, error) {
	if b.lease != "" && b.lease != holder {
		return false, nil
	}
	b.lease = holder
	return true, nil
}
func (b *fakeBoard) ReleaseReasonLease(_ context.Context, _ int64, _ string) error {
	b.lease = ""
	return nil
}

func (b *fakeBoard) RecordExperience(_ context.Context, capability, key string, verified bool, delta float64) error {
	if b.exp == nil {
		b.exp = map[string]*ExperienceStat{}
	}
	k := capability + "|" + key
	st := b.exp[k]
	if st == nil {
		st = &ExperienceStat{}
		b.exp[k] = st
	}
	st.Trials++
	if verified {
		st.Wins++
	}
	st.Utility += delta
	return nil
}
func (b *fakeBoard) ExperienceDeadEnd(_ context.Context, capability, key string, deadEndTrials int) (bool, error) {
	if b.exp == nil {
		return false, nil
	}
	st := b.exp[capability+"|"+key]
	if st == nil {
		return false, nil
	}
	return st.Trials >= int64(deadEndTrials) && st.Wins == 0, nil
}
func (b *fakeBoard) RecordSkill(_ context.Context, capability, poc, successIs string) error {
	if poc == "" {
		return nil
	}
	sig := SkillSignature(poc)
	for i := range b.skills {
		if b.skills[i].Capability == capability && b.skills[i].Signature == sig {
			b.skills[i].Uses++
			return nil
		}
	}
	b.skills = append(b.skills, Skill{Capability: capability, Signature: sig, PoC: poc, SuccessIs: successIs, Uses: 1})
	return nil
}
func (b *fakeBoard) ListSkills(_ context.Context, limit int) ([]Skill, error) {
	if limit > 0 && len(b.skills) > limit {
		return b.skills[:limit], nil
	}
	return b.skills, nil
}
func (b *fakeBoard) RecordLabel(_ context.Context, capability string, claimed, verified bool, _ float64) error {
	b.labels = append(b.labels, label{capability: capability, claimed: claimed, verified: verified})
	return nil
}
func (b *fakeBoard) CapabilityReliability(_ context.Context, capability string) (Reliability, error) {
	var r Reliability
	for _, l := range b.labels {
		if l.capability != capability {
			continue
		}
		r.Total++
		if l.claimed {
			r.Claimed++
			if l.verified {
				r.Confirmed++
			}
		}
	}
	if r.Claimed > 0 {
		r.Precision = float64(r.Confirmed) / float64(r.Claimed)
	}
	return r, nil
}

// allowlist scope gate
type fakeScope struct{ allow map[string]bool }

func (s fakeScope) Allowed(_ context.Context, target string) (bool, string) {
	if s.allow[target] {
		return true, ""
	}
	return false, "not in authorized scope"
}

// reasoner proposes one intent the first time only
type fakeReasoner struct {
	proposed bool
	target   string
}

func (r *fakeReasoner) Propose(_ context.Context, _ int64, _ []Fact, _ []string) ([]ProposedIntent, error) {
	if r.proposed {
		return nil, nil
	}
	r.proposed = true
	return []ProposedIntent{{Hypothesis: "probe", CapabilityTag: "recon", Target: r.target}}, nil
}

type fakeWorker struct{ goalTarget string }

func (w fakeWorker) Capability() string { return "recon" }
func (w fakeWorker) Execute(_ context.Context, _ Intent, _ []Fact) (WorkerResult, error) {
	return WorkerResult{Candidates: []CandidateFact{{Content: "shell obtained", Target: w.goalTarget, GoalProof: true}}}, nil
}

type fakeVerifier struct{ ok bool }

func (v fakeVerifier) Verify(_ context.Context, _ CandidateFact) (bool, string, float64) {
	if v.ok {
		return true, "digest123", 0.9
	}
	return false, "", 0
}

func newEngine(t *testing.T, b Board, allow []string, reasonerTarget, goalTarget string, verify bool) *Engine {
	t.Helper()
	am := map[string]bool{}
	for _, a := range allow {
		am[a] = true
	}
	return NewEngine(b, fakeScope{am}, &fakeReasoner{target: reasonerTarget},
		fakeVerifier{ok: verify}, []Worker{fakeWorker{goalTarget: goalTarget}}, EngineConfig{MaxCycles: 10}, nil)
}

func TestBootstrapRejectsOutOfScopeOrigin(t *testing.T) {
	b := &fakeBoard{}
	e := newEngine(t, b, nil, "", "", true) // empty allowlist => nothing authorized
	err := e.Bootstrap(context.Background(), 1, "evil.example.com", "get shell")
	if err == nil {
		t.Fatal("expected out-of-scope origin to be rejected")
	}
	if len(b.facts) != 0 {
		t.Fatalf("no facts should be created for a rejected origin, got %d", len(b.facts))
	}
}

func TestOutOfScopeIntentDropped(t *testing.T) {
	b := &fakeBoard{}
	// origin in scope, but the reasoner proposes an intent against an out-of-scope target
	e := newEngine(t, b, []string{"lab.local"}, "evil.example.com", "lab.local", true)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	reached, err := e.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if reached {
		t.Fatal("goal must not be reached when the only intent is out of scope")
	}
	if len(b.intents) != 0 {
		t.Fatalf("out-of-scope intent must not be admitted, got %d", len(b.intents))
	}
}

func TestInScopeVerifiedReachesGoalAndRewards(t *testing.T) {
	b := &fakeBoard{}
	e := newEngine(t, b, []string{"lab.local"}, "lab.local", "lab.local", true)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	reached, err := e.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !reached {
		t.Fatal("goal should be reached with an in-scope verified result")
	}
	if len(b.intents) != 1 || b.intents[0].Utility <= 0 {
		t.Fatalf("the intent should be concluded with positive utility, got %+v", b.intents)
	}
	var goalVerified bool
	for _, f := range b.facts {
		if f.Kind == KindGoal && f.Verified && strings.Contains(f.Content, "shell") {
			goalVerified = true
		}
	}
	if !goalVerified {
		t.Fatal("a verified goal fact should exist")
	}
}

func TestUnverifiedCandidateEarnsNoReward(t *testing.T) {
	b := &fakeBoard{}
	// verifier returns false: candidate is recorded unverified, intent is a dead end
	e := newEngine(t, b, []string{"lab.local"}, "lab.local", "lab.local", false)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	reached, err := e.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if reached {
		t.Fatal("goal must not be reached when nothing verified")
	}
	if len(b.intents) != 1 || b.intents[0].Utility >= 0 {
		t.Fatalf("unverified result must not earn positive utility, got %+v", b.intents)
	}
}

func TestExperienceRecordedOnVerifiedConclude(t *testing.T) {
	b := &fakeBoard{}
	e := newEngine(t, b, []string{"lab.local"}, "lab.local", "lab.local", true)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := e.Run(context.Background(), 1); err != nil {
		t.Fatalf("run: %v", err)
	}
	st := b.exp["recon|"+ObjectiveKey("probe")]
	if st == nil || st.Trials != 1 || st.Wins != 1 || st.Utility <= 0 {
		t.Fatalf("expected one verified experience win for the objective, got %+v", st)
	}
}

func TestExperienceDeadEndSkipsProposal(t *testing.T) {
	b := &fakeBoard{exp: map[string]*ExperienceStat{
		// "probe" has dead-ended 3 times across prior flows and never verified.
		"recon|" + ObjectiveKey("probe"): {Trials: 3, Wins: 0, Utility: -3},
	}}
	// verifier=true, but the proposal must be skipped before it is ever admitted.
	e := newEngine(t, b, []string{"lab.local"}, "lab.local", "lab.local", true)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	reached, err := e.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if reached {
		t.Fatal("goal must not be reached: the only objective is a known dead end")
	}
	if len(b.intents) != 0 {
		t.Fatalf("known dead-end objective must not be admitted, got %d intents", len(b.intents))
	}
}

// pocWorker returns a candidate carrying a PoC so the engine can mint a skill.
type pocWorker struct{ target, poc string }

func (w pocWorker) Capability() string { return "recon" }
func (w pocWorker) Execute(_ context.Context, _ Intent, _ []Fact) (WorkerResult, error) {
	return WorkerResult{Candidates: []CandidateFact{{
		Content: "found", Target: w.target, GoalProof: true, PoC: w.poc, SuccessIs: "ok",
	}}}, nil
}

// capturingReasoner records the hints it was given and proposes one intent once.
type capturingReasoner struct {
	seenHints []string
	proposed  bool
	target    string
}

func (r *capturingReasoner) Propose(_ context.Context, _ int64, _ []Fact, hints []string) ([]ProposedIntent, error) {
	r.seenHints = append(r.seenHints, hints...)
	if r.proposed {
		return nil, nil
	}
	r.proposed = true
	return []ProposedIntent{{Hypothesis: "probe", CapabilityTag: "recon", Target: r.target}}, nil
}

func TestVerifiedPoCBecomesSkill(t *testing.T) {
	b := &fakeBoard{}
	e := NewEngine(b, fakeScope{map[string]bool{"lab.local": true}},
		&fakeReasoner{target: "lab.local"}, fakeVerifier{ok: true},
		[]Worker{pocWorker{target: "lab.local", poc: "curl -s http://lab.local | grep ok"}},
		EngineConfig{MaxCycles: 5}, nil)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := e.Run(context.Background(), 1); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(b.skills) != 1 || b.skills[0].PoC == "" || b.skills[0].Uses != 1 {
		t.Fatalf("expected one recorded skill, got %+v", b.skills)
	}
}

func TestKnownSkillsFeedThePlanner(t *testing.T) {
	b := &fakeBoard{skills: []Skill{{Capability: "recon", Signature: "s", PoC: "nmap -p22 lab.local", Uses: 3}}}
	cr := &capturingReasoner{target: "lab.local"}
	e := NewEngine(b, fakeScope{map[string]bool{"lab.local": true}},
		cr, fakeVerifier{ok: false}, // unverified so the loop iterates and keeps planning
		[]Worker{fakeWorker{goalTarget: "lab.local"}},
		EngineConfig{MaxCycles: 2}, nil)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_, _ = e.Run(context.Background(), 1)
	found := false
	for _, h := range cr.seenHints {
		if strings.Contains(h, "nmap -p22 lab.local") {
			found = true
		}
	}
	if !found {
		t.Fatalf("planner was not fed the known skill as a hint; hints=%v", cr.seenHints)
	}
}

func TestVerdictRecordedAsLabel(t *testing.T) {
	b := &fakeBoard{}
	// worker claims goal proof (GoalProof via fakeWorker), verifier confirms.
	e := newEngine(t, b, []string{"lab.local"}, "lab.local", "lab.local", true)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "get shell"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, err := e.Run(context.Background(), 1); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(b.labels) == 0 {
		t.Fatal("expected a ground-truth label recorded for the candidate")
	}
	r, _ := b.CapabilityReliability(context.Background(), "recon")
	if r.Claimed != 1 || r.Confirmed != 1 || r.Precision != 1 {
		t.Fatalf("expected recon precision 1.0 (1/1), got %+v", r)
	}
}

func TestIntentCarriesPlannerTarget(t *testing.T) {
	b := &fakeBoard{}
	// reasoner proposes target "lab.local"; worker's goal target differs but the
	// intent must carry the planner's approved target, not the origin.
	e := newEngine(t, b, []string{"lab.local"}, "lab.local", "lab.local", false)
	if err := e.Bootstrap(context.Background(), 1, "lab.local", "goal"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_, _ = e.Run(context.Background(), 1)
	if len(b.intents) != 1 {
		t.Fatalf("expected 1 intent, got %d", len(b.intents))
	}
	if b.intents[0].Target != "lab.local" {
		t.Fatalf("intent target = %q, want lab.local", b.intents[0].Target)
	}
}
