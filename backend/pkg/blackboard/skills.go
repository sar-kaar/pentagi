package blackboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Skill is a reusable, cross-flow technique: a verified PoC the engine can reuse
// on later flows. It is the H2 skill library entry.
type Skill struct {
	Capability string
	Signature  string
	PoC        string
	SuccessIs  string
	Uses       int64
}

// SkillSignature is the dedupe key for a technique: sha256 of its normalized PoC
// command (lowercased, whitespace-collapsed), so the same technique collapses to
// one entry regardless of incidental formatting.
func SkillSignature(poc string) string {
	norm := strings.Join(strings.Fields(strings.ToLower(poc)), " ")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// RecordSkill stores (or bumps the use count of) a verified technique. A skill
// with no PoC is not storable and is silently ignored.
func (s *Store) RecordSkill(ctx context.Context, capability, poc, successIs string) error {
	if strings.TrimSpace(poc) == "" {
		return nil
	}
	const q = `INSERT INTO bb_skills (capability, signature, poc, success_is, uses, last_used)
		VALUES ($1, $2, $3, $4, 1, now())
		ON CONFLICT (capability, signature) DO UPDATE
			SET uses = bb_skills.uses + 1, last_used = now()`
	_, err := s.db.ExecContext(ctx, q, capability, SkillSignature(poc), poc, successIs)
	return err
}

// ListSkills returns the most-used techniques (across all capabilities), capped
// at limit, most-used first. These seed the planner as known-working methods.
func (s *Store) ListSkills(ctx context.Context, limit int) ([]Skill, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT capability, signature, poc, success_is, uses
		 FROM bb_skills ORDER BY uses DESC, last_used DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Skill
	for rows.Next() {
		var sk Skill
		if err := rows.Scan(&sk.Capability, &sk.Signature, &sk.PoC, &sk.SuccessIs, &sk.Uses); err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}
