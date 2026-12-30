package controller

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"pentagi/pkg/database"
	"pentagi/pkg/providers"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type incompleteProvider struct {
	providers.FlowProvider

	err error
}

func (p incompleteProvider) EnsureChainConsistency(context.Context, int64) error { return nil }

func (p incompleteProvider) PerformAgentChain(context.Context, int64, int64, int64) (providers.PerformResult, error) {
	return providers.PerformResultError, p.err
}

type incompleteQuerier struct {
	database.Querier

	statuses []database.SubtaskStatus
	result   string
}

func (q *incompleteQuerier) UpdateSubtaskStatus(
	_ context.Context, arg database.UpdateSubtaskStatusParams,
) (database.Subtask, error) {
	q.statuses = append(q.statuses, arg.Status)
	return database.Subtask{}, nil
}

func (q *incompleteQuerier) UpdateSubtaskResult(
	_ context.Context, arg database.UpdateSubtaskResultParams,
) (database.Subtask, error) {
	q.result = arg.Result
	return database.Subtask{}, nil
}

type ignoringUpdater struct{}

func (ignoringUpdater) SetStatus(context.Context, database.TaskStatus) error { return nil }

func TestSubtask_Run_RecordsAnExhaustedBudgetAsAnIncompleteResult(t *testing.T) {
	incomplete := &providers.AgentIncompleteError{Limit: 6, Progress: "terminal x6"}

	for _, tt := range []struct {
		name       string
		err        error
		wantErr    bool
		wantStatus database.SubtaskStatus
		wantResult string
	}{
		{
			name: "an exhausted budget", err: fmt.Errorf("wrapped: %w", incomplete),
			wantStatus: database.SubtaskStatusFailed, wantResult: incomplete.Report(),
		},
		{
			name: "a model failure still waits for the operator", err: providers.ErrAgentModelCall, wantErr: true,
			wantStatus: database.SubtaskStatusWaiting,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := &incompleteQuerier{}
			stw := &subtaskWorker{mx: &sync.RWMutex{}, updater: ignoringUpdater{}, subtaskCtx: &SubtaskContext{
				TaskContext: TaskContext{FlowContext: FlowContext{DB: db, Provider: incompleteProvider{err: tt.err}}},
			}}

			err := stw.Run(context.Background())

			if tt.wantErr {
				require.ErrorIs(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantStatus, db.statuses[len(db.statuses)-1])
			assert.Equal(t, tt.wantResult, db.result)
		})
	}
}
