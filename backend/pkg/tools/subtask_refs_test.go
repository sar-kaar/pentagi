package tools

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubtaskRefs_UnmarshalJSON_NeverFailsThePlan(t *testing.T) {
	for in, want := range map[string]SubtaskRefs{
		`[1, 2]`:       {1, 2},
		`["1", "2"]`:   {1, 2},
		`"[1, 2]"`:     {1, 2},
		`"1, 2"`:       {1, 2},
		`3`:            {3},
		`[]`:           {},
		`null`:         nil,
		`[1, "x", -4]`: {1},
		`["x"]`:        nil,
		`{"a": 1}`:     nil,
		`""`:           nil,
	} {
		var info SubtaskInfo
		require.NoError(t, json.Unmarshal([]byte(`{"title":"t","depends_on":`+in+`}`), &info), in)
		assert.Equal(t, want, info.DependsOn, in)
	}
}
