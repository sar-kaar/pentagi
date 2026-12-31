package blackboard

import "context"

// Reliability is a capability's measured track record against ground truth (the
// D1 verifier): how many candidates it produced, how many it claimed as proof,
// and how many of those claims the verifier confirmed. Precision is the share of
// claimed proofs that were real (0 when nothing was claimed).
type Reliability struct {
	Total     int64
	Claimed   int64
	Confirmed int64 // claimed AND verified
	Precision float64
}

// RecordLabel stores one ground-truth label for a candidate: what the worker
// claimed versus what the verifier confirmed (H3).
func (s *Store) RecordLabel(ctx context.Context, capability string, claimed, verified bool, confidence float64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO bb_labels (capability, claimed, verified, confidence) VALUES ($1,$2,$3,$4)`,
		capability, claimed, verified, confidence)
	return err
}

// CapabilityReliability aggregates a capability's labels across all flows into a
// precision-of-claimed-proofs signal the planner can use to calibrate trust.
func (s *Store) CapabilityReliability(ctx context.Context, capability string) (Reliability, error) {
	var r Reliability
	err := s.db.QueryRowContext(ctx,
		`SELECT count(*),
		        count(*) FILTER (WHERE claimed),
		        count(*) FILTER (WHERE claimed AND verified)
		 FROM bb_labels WHERE capability = $1`, capability).
		Scan(&r.Total, &r.Claimed, &r.Confirmed)
	if err != nil {
		return Reliability{}, err
	}
	if r.Claimed > 0 {
		r.Precision = float64(r.Confirmed) / float64(r.Claimed)
	}
	return r, nil
}
