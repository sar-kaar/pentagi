package blackboard

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"
)

// AcquireReasonLease tries to take the per-flow reasoning (planning) mutex so
// only one worker generates intents at a time. It succeeds if no live lease is
// held (none, or the current one has expired). Returns true on success. The
// lease auto-expires after ttl so a crashed holder never deadlocks planning.
func (s *Store) AcquireReasonLease(ctx context.Context, flowID int64, holder string, ttl time.Duration) (bool, error) {
	const q = `INSERT INTO bb_reason_lease (flow_id, holder, acquired_at, expires_at)
		VALUES ($1, $2, now(), now() + make_interval(secs => $3))
		ON CONFLICT (flow_id) DO UPDATE
			SET holder = EXCLUDED.holder, acquired_at = now(), expires_at = EXCLUDED.expires_at
			WHERE bb_reason_lease.expires_at IS NULL OR bb_reason_lease.expires_at < now()
		RETURNING flow_id`
	var got int64
	err := s.db.QueryRowContext(ctx, q, flowID, holder, ttl.Seconds()).Scan(&got)
	if err == sql.ErrNoRows {
		return false, nil // a live lease is held by someone else
	}
	if err != nil {
		return false, fmt.Errorf("acquire reason lease: %w", err)
	}
	return true, nil
}

// ReleaseReasonLease frees the reasoning mutex if this holder still owns it.
func (s *Store) ReleaseReasonLease(ctx context.Context, flowID int64, holder string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM bb_reason_lease WHERE flow_id = $1 AND holder = $2`, flowID, holder)
	return err
}

// Sweeper periodically releases stalled intent claims back to the open pool so
// another worker can pick them up - the engine's self-heal, pairing with the
// host-exec gateway recovery (B2). Run it once per process while the blackboard
// engine is active.
type Sweeper struct {
	store    *Store
	interval time.Duration
	claimTTL time.Duration
	log      logrus.FieldLogger
}

// NewSweeper builds a sweeper. interval is how often it runs; claimTTL is how
// long a claim may go without a heartbeat before it is requeued.
func NewSweeper(store *Store, interval, claimTTL time.Duration, log logrus.FieldLogger) *Sweeper {
	if log == nil {
		log = logrus.StandardLogger()
	}
	return &Sweeper{store: store, interval: interval, claimTTL: claimTTL, log: log}
}

// Run blocks until ctx is cancelled, requeuing stale claims every interval.
func (s *Sweeper) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := s.store.ExpireStale(ctx, s.claimTTL)
			if err != nil {
				s.log.WithError(err).Warn("blackboard sweeper: expire stale claims failed")
				continue
			}
			if n > 0 {
				s.log.WithField("requeued", n).Info("blackboard sweeper: requeued stale intent claims")
			}
		}
	}
}
