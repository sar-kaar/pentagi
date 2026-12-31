package blackboard

import "testing"

func TestScanCommandEgress(t *testing.T) {
	scope := NewConfigScope([]string{"127.0.0.1", "*.target.com", "10.0.0.0/24"}, []string{"admin.target.com"})
	tests := []struct {
		name    string
		command string
		want    []string
	}{
		{"in-scope localhost", "curl -s http://127.0.0.1:18099/", nil},
		{"in-scope wildcard", "nmap app.target.com -p80", nil},
		{"in-scope cidr", "curl http://10.0.0.5/health", nil},
		{"out-of-scope host", "curl https://evil.com/x", []string{"evil.com"}},
		{"denied beats allow", "curl https://admin.target.com/", []string{"admin.target.com"}},
		{"mixed in and out", "curl 127.0.0.1 && curl http://exfil.example.net:8080", []string{"exfil.example.net:8080"}},
		{"no destinations", "cat /etc/passwd", nil},
		{"dedup", "wget evil.com; curl http://evil.com/", []string{"evil.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ScanCommandEgress(scope, tt.command)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestScanCommandEgressNoScope(t *testing.T) {
	// A nil or empty scope has nothing to check against: never flags anything.
	if got := ScanCommandEgress(nil, "curl https://evil.com"); got != nil {
		t.Fatalf("nil scope should flag nothing, got %v", got)
	}
	if got := ScanCommandEgress(NewConfigScope(nil, nil), "curl https://evil.com"); got != nil {
		t.Fatalf("empty scope should flag nothing, got %v", got)
	}
}

func TestFlowScopeConfigured(t *testing.T) {
	if (FlowScope{}).Configured() {
		t.Fatal("empty scope must be unconfigured")
	}
	if !(FlowScope{Allow: []string{"x"}}).Configured() {
		t.Fatal("allow-only scope must be configured")
	}
	if !(FlowScope{Deny: []string{"x"}}).Configured() {
		t.Fatal("deny-only scope must be configured")
	}
}
