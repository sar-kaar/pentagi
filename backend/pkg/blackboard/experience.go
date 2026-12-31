package blackboard

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
)

// ObjectiveKey is the cross-flow fingerprint of a hypothesis: the sha256 of its
// normalized text (lowercased, whitespace-collapsed). Two intents that express
// the same objective in different flows share a key, so their outcomes compound
// in bb_experience.
func ObjectiveKey(hypothesis string) string {
	norm := strings.Join(strings.Fields(strings.ToLower(hypothesis)), " ")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// ExperienceStat is the accumulated cross-flow record for one objective.
type ExperienceStat struct {
	Trials  int64
	Wins    int64
	Utility float64
}

// RecordExperience folds one intent outcome into the cross-flow memory: +1 trial,
// +1 win if verified, and the utility delta. Upsert keyed by (capability, key).
func (s *Store) RecordExperience(ctx context.Context, capability, objectiveKey string, verified bool, utilityDelta float64) error {
	win := 0
	if verified {
		win = 1
	}
	const q = `INSERT INTO bb_experience (capability, objective_key, trials, wins, utility, last_seen)
		VALUES ($1, $2, 1, $3, $4, now())
		ON CONFLICT (capability, objective_key) DO UPDATE
			SET trials   = bb_experience.trials + 1,
			    wins     = bb_experience.wins + $3,
			    utility  = bb_experience.utility + $4,
			    last_seen = now()`
	_, err := s.db.ExecContext(ctx, q, capability, objectiveKey, win, utilityDelta)
	return err
}

// Experience returns the accumulated record for an objective, or a zero stat if
// it has never been seen.
func (s *Store) Experience(ctx context.Context, capability, objectiveKey string) (ExperienceStat, error) {
	var st ExperienceStat
	err := s.db.QueryRowContext(ctx,
		`SELECT trials, wins, utility FROM bb_experience WHERE capability=$1 AND objective_key=$2`,
		capability, objectiveKey).Scan(&st.Trials, &st.Wins, &st.Utility)
	if err == sql.ErrNoRows {
		return ExperienceStat{}, nil
	}
	return st, err
}

// ExperienceDeadEnd reports whether an objective is a known persistent dead end:
// tried at least deadEndTrials times across all flows and never once verified.
// Such proposals are dropped before admission (the persistent no-progress guard).
func (s *Store) ExperienceDeadEnd(ctx context.Context, capability, objectiveKey string, deadEndTrials int) (bool, error) {
	st, err := s.Experience(ctx, capability, objectiveKey)
	if err != nil {
		return false, err
	}
	return st.Trials >= int64(deadEndTrials) && st.Wins == 0, nil
}
