package blackboard

import "context"

// pocVerifierAdapter makes PoCVerifier satisfy the engine's Verifier interface
// by mapping a CandidateFact to a reproducible PoC command.
type pocVerifierAdapter struct{ v *PoCVerifier }

// NewVerifier wraps a command Runner into the engine's Verifier (the D1 gate).
func NewVerifier(r Runner) Verifier { return pocVerifierAdapter{v: NewPoCVerifier(r)} }

func (a pocVerifierAdapter) Verify(ctx context.Context, c CandidateFact) (bool, string, float64) {
	verdict := a.v.verify(ctx, Candidate{PoC: c.PoC, SuccessSubstr: c.SuccessIs})
	return verdict.Verified, verdict.EvidenceDigest, verdict.Confidence
}

var _ Verifier = pocVerifierAdapter{}
