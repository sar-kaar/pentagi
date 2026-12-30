package controller

import (
	"context"
	"testing"

	"pentagi/pkg/database"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubtasks_NextSubtask_HonoursDependencies(t *testing.T) {
	const (
		created  = database.SubtaskStatusCreated
		waiting  = database.SubtaskStatusWaiting
		finished = database.SubtaskStatusFinished
		failed   = database.SubtaskStatusFailed
	)
	for _, tc := range []struct {
		name string
		rows []database.Subtask
		want int64
	}{
		{"finished prerequisite", []database.Subtask{
			{ID: 1, Status: finished}, {ID: 2, Status: created, DependsOn: []int64{1}}, {ID: 3, Status: created}}, 2},
		{"failed prerequisite defers", []database.Subtask{
			{ID: 1, Status: failed}, {ID: 2, Status: created, DependsOn: []int64{1}}, {ID: 3, Status: created}}, 3},
		{"deferral is transitive", []database.Subtask{
			{ID: 1, Status: failed}, {ID: 2, Status: created, DependsOn: []int64{1}},
			{ID: 3, Status: created, DependsOn: []int64{2}}, {ID: 4, Status: created}}, 4},
		{"deferred work still runs last", []database.Subtask{
			{ID: 1, Status: failed}, {ID: 2, Status: created, DependsOn: []int64{1}}}, 2},
		{"deleted prerequisite is satisfied", []database.Subtask{
			{ID: 2, Status: created, DependsOn: []int64{99}}, {ID: 3, Status: created}}, 2},
		{"waiting subtask resumes first", []database.Subtask{
			{ID: 2, Status: created}, {ID: 3, Status: waiting}}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var planned []database.Subtask
			for _, row := range tc.rows {
				if row.Status == created || row.Status == waiting {
					planned = append(planned, row)
				}
			}
			stc := &subtaskController{taskCtx: &TaskContext{
				TaskID: 5, FlowContext: FlowContext{DB: &generatorFakeQuerier{subtasks: tc.rows}},
			}}

			got, err := stc.nextSubtask(context.Background(), planned)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got.ID)
		})
	}
}
