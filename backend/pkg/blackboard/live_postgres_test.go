//go:build postgres

// Live integration test for the blackboard engine against a real Postgres
// (the bb_* schema must be migrated). Run with:
//
//	PENTAGI_TEST_DATABASE_URL='postgres://user:pass@127.0.0.1:5432/pentagidb?sslmode=disable' \
//	  go test -tags postgres -run TestLive ./pkg/blackboard/
//
// It exercises the real *sql.DB Store (atomic claim with FOR UPDATE SKIP LOCKED,
// reason lease, conclude/verify/goal) through the full Engine loop, then cleans
// up every row it created. It reuses an existing flows row to satisfy the FK.
package blackboard

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/sirupsen/logrus"
)

type liveReasoner struct{ done bool }

func (r *liveReasoner) Propose(_ context.Context, _ int64, facts []Fact, _ []string) ([]ProposedIntent, error) {
	if r.done {
		return nil, nil
	}
	hasOrigin := false
	for _, f := range facts {
		if f.Kind == KindOrigin {
			hasOrigin = true
		}
	}
	if !hasOrigin {
		return nil, nil
	}
	r.done = true
	return []ProposedIntent{{
		Hypothesis:    "probe 127.0.0.1 reachable",
		CapabilityTag: "recon",
		Target:        "127.0.0.1",
	}}, nil
}

type liveWorker struct{}

func (liveWorker) Capability() string { return "recon" }
func (liveWorker) Execute(_ context.Context, intent Intent, _ []Fact) (WorkerResult, error) {
	return WorkerResult{Candidates: []CandidateFact{{
		Content:   intent.Hypothesis,
		Target:    "127.0.0.1",
		GoalProof: true,
		PoC:       "echo 200",
		SuccessIs: "200",
	}}}, nil
}

func TestLiveEngineOnPostgres(t *testing.T) {
	dsn := os.Getenv("PENTAGI_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PENTAGI_TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var flowID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM flows ORDER BY id LIMIT 1`).Scan(&flowID); err != nil {
		t.Fatalf("need an existing flows row for the FK: %v", err)
	}

	// Clean any rows from a prior run of this flow, and clean up on exit.
	expKey := ObjectiveKey("probe 127.0.0.1 reachable")
	cleanup := func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM bb_reason_lease WHERE flow_id=$1`, flowID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM bb_intents WHERE flow_id=$1`, flowID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM bb_facts WHERE flow_id=$1`, flowID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM bb_hints WHERE flow_id=$1`, flowID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM bb_experience WHERE capability='recon' AND objective_key=$1`, expKey)
	}
	cleanup()
	defer cleanup()

	store := New(db)
	scope := NewConfigScope([]string{"127.0.0.1"}, nil)
	// echo 200 returns "200"; the verifier re-runs it and matches SuccessIs.
	runner := func(_ context.Context, _ string) RunResult { return RunResult{Stdout: "200", ExitCode: 0} }
	engine := NewEngine(store, scope, &liveReasoner{}, NewVerifier(runner),
		[]Worker{liveWorker{}}, EngineConfig{WorkerID: "livetest", MaxCycles: 16}, logrus.New())

	if err := engine.Bootstrap(ctx, flowID, "127.0.0.1", "prove 127.0.0.1 reachable"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	reached, err := engine.Run(ctx, flowID)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !reached {
		t.Fatal("goal not reached on live postgres")
	}

	// Verify the graph persisted: a verified goal fact and a concluded intent.
	var verifiedGoals, concluded int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM bb_facts WHERE flow_id=$1 AND kind='goal' AND verified`, flowID).Scan(&verifiedGoals); err != nil {
		t.Fatal(err)
	}
	if verifiedGoals == 0 {
		t.Fatal("expected a verified goal fact persisted")
	}
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM bb_intents WHERE flow_id=$1 AND status='concluded'`, flowID).Scan(&concluded); err != nil {
		t.Fatal(err)
	}
	if concluded == 0 {
		t.Fatal("expected a concluded intent with reward persisted")
	}

	// H1: the verified outcome must have folded into cross-flow experience memory.
	var trials, wins int64
	if err := db.QueryRowContext(ctx,
		`SELECT trials, wins FROM bb_experience WHERE capability='recon' AND objective_key=$1`, expKey).Scan(&trials, &wins); err != nil {
		t.Fatalf("expected a bb_experience row for the objective: %v", err)
	}
	if trials < 1 || wins < 1 {
		t.Fatalf("expected experience trials>=1 wins>=1, got trials=%d wins=%d", trials, wins)
	}
	t.Logf("live engine OK: verified_goals=%d concluded_intents=%d experience(trials=%d wins=%d)",
		verifiedGoals, concluded, trials, wins)
}
