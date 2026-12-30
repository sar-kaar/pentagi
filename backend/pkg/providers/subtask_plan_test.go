package providers

import (
	"context"
	"testing"

	"pentagi/pkg/database"
	"pentagi/pkg/tools"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type planRecorder struct {
	rows []database.CreateSubtaskParams
}

func (r *planRecorder) CreateSubtask(_ context.Context, arg database.CreateSubtaskParams) (database.Subtask, error) {
	r.rows = append(r.rows, arg)
	return database.Subtask{ID: int64(100 + len(r.rows))}, nil
}

func TestCreatePlannedSubtasks_OrdersByDependencies(t *testing.T) {
	type row struct {
		title string
		deps  []int64
	}
	for _, tc := range []struct {
		name string
		plan []tools.SubtaskInfo
		want []row
	}{
		{"no dependencies keeps the order",
			[]tools.SubtaskInfo{{Title: "a"}, {Title: "b"}},
			[]row{{"a", nil}, {"b", nil}}},
		{"prerequisite moves first",
			[]tools.SubtaskInfo{{Title: "a", DependsOn: tools.SubtaskRefs{3}}, {Title: "b"}, {Title: "c"}},
			[]row{{"b", nil}, {"c", nil}, {"a", []int64{102}}}},
		{"cycle is broken",
			[]tools.SubtaskInfo{{Title: "a", DependsOn: tools.SubtaskRefs{2}}, {Title: "b", DependsOn: tools.SubtaskRefs{1}}},
			[]row{{"a", nil}, {"b", []int64{101}}}},
		{"self and unknown positions are ignored",
			[]tools.SubtaskInfo{{Title: "a", DependsOn: tools.SubtaskRefs{1, 9}}},
			[]row{{"a", nil}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &planRecorder{}
			require.NoError(t, CreatePlannedSubtasks(context.Background(), db, 5, tc.plan))
			var got []row
			for _, r := range db.rows {
				got = append(got, row{r.Title, r.DependsOn})
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRefinement_CarriesDependenciesToRecreatedRows(t *testing.T) {
	id := int64(12)
	planned := []database.Subtask{
		{ID: 11, Title: "scan", DependsOn: []int64{7}},
		{ID: 12, Title: "exploit", DependsOn: []int64{7}},
		{ID: 13, Title: "report", DependsOn: []int64{11, 12}},
	}
	patch := tools.SubtaskPatch{Operations: tools.SubtaskOperations{
		{Op: tools.SubtaskOpModify, ID: &id, DependsOn: tools.SubtaskRefs{11}},
	}}
	require.NoError(t, patch.Validate())

	result, err := applySubtaskOperations(planned, patch, logrus.NewEntry(logrus.New()))
	require.NoError(t, err)
	db := &planRecorder{}
	require.NoError(t, CreatePlannedSubtasks(context.Background(), db, 5, convertSubtaskInfoPatch(result)))

	require.Len(t, db.rows, 3)
	assert.Equal(t, []int64{7}, db.rows[0].DependsOn, "a completed prerequisite keeps its id")
	assert.Equal(t, []int64{101}, db.rows[1].DependsOn, "the modified dependency replaces the old one")
	assert.Equal(t, []int64{101, 102}, db.rows[2].DependsOn, "planned prerequisites follow their new ids")
}
