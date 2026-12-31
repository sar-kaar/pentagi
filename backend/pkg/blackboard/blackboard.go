// Package blackboard is the state-space search core of the unified engine: a
// Fact/Intent/Hint graph over which roleless workers search from an origin fact
// to a goal fact. It is a clean-room reimplementation of the Cairn model (no
// AGPL code copied) and is inert until PENTAGI_ENGINE=blackboard is set; the
// live linear subtask queue is untouched.
//
// The authorization gate is NOT implemented here: callers must scope-check an
// origin/goal/intent before it is created or claimed. This package stores and
// schedules graph state only.
package blackboard

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// EngineEnabled reports whether the blackboard engine is selected. Default off.
func EngineEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("PENTAGI_ENGINE")), "blackboard")
}

// Intent status values (mirror the BB_INTENT_STATUS enum).
const (
	StatusOpen      = "open"
	StatusClaimed   = "claimed"
	StatusConcluded = "concluded"
	StatusDead      = "dead"
)

// Fact kinds.
const (
	KindOrigin = "origin"
	KindGoal   = "goal"
	KindFact   = "fact"
	KindSkill  = "skill"
)

// Fact is a node on the board. Verified is set only by the D1 verifier.
type Fact struct {
	ID             int64
	FlowID         int64
	Kind           string
	Content        string
	EvidenceDigest string
	Verified       bool
	Confidence     float64
	CreatedBy      string
	CreatedAt      time.Time
}

// Intent is a declared hypothesis/edge toward a target fact. Utility is the
// self-evolving reward signal (raised on a verified result, lowered on a dead end).
type Intent struct {
	ID            int64
	FlowID        int64
	Status        string
	Hypothesis    string
	CapabilityTag string
	Target        string
	TargetFactID  sql.NullInt64
	WorkerID      string
	Utility       float64
	LastHeartbeat sql.NullTime
	ConcludedAt   sql.NullTime
	CreatedAt     time.Time
}

// Store is the graph persistence + scheduler. It needs *sql.DB because atomic
// claiming runs inside a transaction (FOR UPDATE SKIP LOCKED).
type Store struct {
	db *sql.DB
}

// New returns a Store over an open database handle.
func New(db *sql.DB) *Store { return &Store{db: db} }

// AddFact writes a fact and returns its id.
func (s *Store) AddFact(ctx context.Context, f Fact) (int64, error) {
	const q = `INSERT INTO bb_facts
		(flow_id, kind, content, evidence_digest, verified, confidence, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`
	var id int64
	err := s.db.QueryRowContext(ctx, q,
		f.FlowID, nz(f.Kind, KindFact), f.Content, f.EvidenceDigest, f.Verified, f.Confidence, f.CreatedBy,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("add fact: %w", err)
	}
	return id, nil
}

// AddIntent writes an open intent and links its source facts (the DAG edges).
// Callers must scope-check the intent before calling this.
func (s *Store) AddIntent(ctx context.Context, in Intent, sourceFactIDs []int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // rolled back unless committed

	const q = `INSERT INTO bb_intents
		(flow_id, status, hypothesis, capability_tag, target, target_fact_id, utility)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`
	var id int64
	if err := tx.QueryRowContext(ctx, q,
		in.FlowID, nz(in.Status, StatusOpen), in.Hypothesis, in.CapabilityTag, in.Target, in.TargetFactID, in.Utility,
	).Scan(&id); err != nil {
		return 0, fmt.Errorf("add intent: %w", err)
	}
	for _, fid := range sourceFactIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO bb_intent_sources (intent_id, fact_id) VALUES ($1,$2)
			 ON CONFLICT DO NOTHING`, id, fid); err != nil {
			return 0, fmt.Errorf("link intent source %d: %w", fid, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// ClaimOpenIntent atomically claims the oldest open intent for a flow that a
// worker of the given capability can take, marks it claimed, stamps a heartbeat
// and returns it. ok=false means nothing was available. Highest-utility-first is
// NOT used here (open intents have no prior utility); ordering is oldest-first so
// the frontier is explored fairly. Uses FOR UPDATE SKIP LOCKED so parallel
// workers never grab the same intent.
func (s *Store) ClaimOpenIntent(ctx context.Context, flowID int64, capability, workerID string) (Intent, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Intent{}, false, err
	}
	defer tx.Rollback() //nolint:errcheck

	// An empty capability on the intent means "any worker".
	const sel = `SELECT id FROM bb_intents
		WHERE flow_id = $1 AND status = 'open'
		  AND (capability_tag = '' OR capability_tag = $2)
		ORDER BY created_at ASC
		FOR UPDATE SKIP LOCKED
		LIMIT 1`
	var id int64
	if err := tx.QueryRowContext(ctx, sel, flowID, capability).Scan(&id); err != nil {
		if err == sql.ErrNoRows {
			return Intent{}, false, nil
		}
		return Intent{}, false, fmt.Errorf("select open intent: %w", err)
	}

	const upd = `UPDATE bb_intents
		SET status='claimed', worker_id=$2, last_heartbeat_at=now()
		WHERE id=$1
		RETURNING id, flow_id, status, hypothesis, capability_tag, target, target_fact_id,
		          worker_id, utility, last_heartbeat_at, concluded_at, created_at`
	in, err := scanIntent(tx.QueryRowContext(ctx, upd, id, workerID))
	if err != nil {
		return Intent{}, false, fmt.Errorf("claim intent: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Intent{}, false, err
	}
	return in, true, nil
}

// Heartbeat refreshes a claimed intent's liveness; a worker calls it periodically.
func (s *Store) Heartbeat(ctx context.Context, intentID int64, workerID string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE bb_intents SET last_heartbeat_at=now()
		 WHERE id=$1 AND worker_id=$2 AND status='claimed'`, intentID, workerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("heartbeat: intent %d not held by %q", intentID, workerID)
	}
	return nil
}

// ExpireStale releases claimed intents whose heartbeat is older than ttl back to
// 'open' so another worker can pick them up (self-heal). Returns how many were
// requeued.
func (s *Store) ExpireStale(ctx context.Context, ttl time.Duration) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE bb_intents
		 SET status='open', worker_id='', last_heartbeat_at=NULL
		 WHERE status='claimed'
		   AND last_heartbeat_at IS NOT NULL
		   AND last_heartbeat_at < now() - make_interval(secs => $1)`,
		ttl.Seconds())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// Conclude marks an intent done ('concluded' for a useful result, 'dead' for a
// dead end) and applies a utility delta (the self-evolving reward).
func (s *Store) Conclude(ctx context.Context, intentID int64, dead bool, utilityDelta float64) error {
	status := StatusConcluded
	if dead {
		status = StatusDead
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE bb_intents
		 SET status=$2, utility=utility+$3, concluded_at=now()
		 WHERE id=$1`, intentID, status, utilityDelta)
	return err
}

// VerifyFact marks a fact verified with its evidence digest (called by the D1
// verifier after a PoC re-runs from clean state).
func (s *Store) VerifyFact(ctx context.Context, factID int64, evidenceDigest string, confidence float64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE bb_facts SET verified=TRUE, evidence_digest=$2, confidence=$3 WHERE id=$1`,
		factID, evidenceDigest, confidence)
	return err
}

// GoalReached reports whether the flow's goal fact is verified.
func (s *Store) GoalReached(ctx context.Context, flowID int64) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM bb_facts WHERE flow_id=$1 AND kind='goal' AND verified)`,
		flowID).Scan(&ok)
	return ok, err
}

// ListFacts returns all facts for a flow, oldest first.
func (s *Store) ListFacts(ctx context.Context, flowID int64) ([]Fact, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, flow_id, kind, content, evidence_digest, verified, confidence, created_by, created_at
		 FROM bb_facts WHERE flow_id=$1 ORDER BY created_at ASC, id ASC`, flowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Fact
	for rows.Next() {
		var f Fact
		if err := rows.Scan(&f.ID, &f.FlowID, &f.Kind, &f.Content, &f.EvidenceDigest,
			&f.Verified, &f.Confidence, &f.CreatedBy, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// AddHint writes a free-text hint for a flow (e.g. a patch diff pattern the
// variant hunter should look for). Hints are fed to the reasoner each cycle.
func (s *Store) AddHint(ctx context.Context, flowID int64, content string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO bb_hints (flow_id, content) VALUES ($1, $2)`, flowID, content)
	return err
}

// ListHints returns all hints for a flow, oldest first.
func (s *Store) ListHints(ctx context.Context, flowID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT content FROM bb_hints WHERE flow_id=$1 ORDER BY created_at ASC, id ASC`, flowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanIntent(row *sql.Row) (Intent, error) {
	var in Intent
	err := row.Scan(&in.ID, &in.FlowID, &in.Status, &in.Hypothesis, &in.CapabilityTag,
		&in.Target, &in.TargetFactID, &in.WorkerID, &in.Utility, &in.LastHeartbeat, &in.ConcludedAt, &in.CreatedAt)
	return in, err
}

func nz(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
