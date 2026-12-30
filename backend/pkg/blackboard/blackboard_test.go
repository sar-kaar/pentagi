package blackboard

import (
	"testing"
)

func TestEngineEnabled(t *testing.T) {
	cases := map[string]bool{
		"blackboard":  true,
		"BlackBoard":  true,
		" blackboard": true,
		"":            false,
		"queue":       false,
		"linear":      false,
	}
	for val, want := range cases {
		t.Setenv("PENTAGI_ENGINE", val)
		if got := EngineEnabled(); got != want {
			t.Errorf("EngineEnabled() with PENTAGI_ENGINE=%q = %v, want %v", val, got, want)
		}
	}
}

func TestNz(t *testing.T) {
	if got := nz("", KindFact); got != KindFact {
		t.Errorf("nz empty = %q, want %q", got, KindFact)
	}
	if got := nz(KindGoal, KindFact); got != KindGoal {
		t.Errorf("nz non-empty = %q, want %q", got, KindGoal)
	}
}
