package providers

import "testing"

func TestParseIntentProposals(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []IntentProposal
	}{
		{
			name: "bare array",
			in:   `[{"hypothesis":"open ssh","capability":"recon","target":"10.0.0.1:22"}]`,
			want: []IntentProposal{{Hypothesis: "open ssh", Capability: "recon", Target: "10.0.0.1:22"}},
		},
		{
			name: "intents envelope",
			in:   `{"intents":[{"hypothesis":"sqli login","capability":"exploit","target":"http://x/login"}]}`,
			want: []IntentProposal{{Hypothesis: "sqli login", Capability: "exploit", Target: "http://x/login"}},
		},
		{
			name: "code fenced json",
			in:   "```json\n[{\"hypothesis\":\"h\",\"target\":\"t\"}]\n```",
			want: []IntentProposal{{Hypothesis: "h", Capability: "recon", Target: "t"}}, // empty capability -> recon
		},
		{
			name: "drops entries missing hypothesis or target",
			in:   `[{"hypothesis":"","target":"t"},{"hypothesis":"h","target":""},{"hypothesis":"ok","target":"tt","capability":"coder"}]`,
			want: []IntentProposal{{Hypothesis: "ok", Capability: "coder", Target: "tt"}},
		},
		{name: "empty array", in: `[]`, want: nil},
		{name: "blank", in: "   ", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseIntentProposals(tt.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d proposals, want %d (%+v)", len(got), len(tt.want), got)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("proposal %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestParseIntentProposals_Garbage(t *testing.T) {
	if _, err := parseIntentProposals("not json at all"); err == nil {
		t.Fatal("expected an error for unparseable, non-empty output")
	}
}
