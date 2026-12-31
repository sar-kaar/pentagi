package blackboard

import (
	"context"
	"testing"
)

func TestConfigScopeAllowed(t *testing.T) {
	tests := []struct {
		name   string
		allow  []string
		deny   []string
		target string
		want   bool
		reason string
	}{
		{name: "exact allow", allow: []string{"App.Example.com."}, target: "app.example.com", want: true},
		{name: "wildcard subdomain allow", allow: []string{"*.example.com"}, target: "a.b.example.com", want: true},
		{name: "wildcard apex rejection", allow: []string{"*.example.com"}, target: "example.com", reason: "not in authorized scope"},
		{name: "host port allow", allow: []string{"app.example.com:8443"}, target: "app.example.com:8443", want: true},
		{name: "host port wrong port", allow: []string{"app.example.com:8443"}, target: "app.example.com:443", reason: "not in authorized scope"},
		{name: "CIDR allow", allow: []string{"10.0.0.0/8"}, target: "10.23.4.5", want: true},
		{name: "deny wins", allow: []string{"*.example.com"}, deny: []string{"blocked.example.com"}, target: "blocked.example.com", reason: "denied by rule blocked.example.com"},
		{name: "default deny empty allow", target: "app.example.com", reason: "empty scope authorizes nothing"},
		{name: "URL target parsing", allow: []string{"app.example.com"}, target: "https://app.example.com/path?q=1", want: true},
		{name: "IP target", allow: []string{"192.0.2.10"}, target: "192.0.2.10", want: true},
		{name: "malformed target", allow: []string{"*.example.com"}, target: "https://", reason: "unparseable target:"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := NewConfigScope(tc.allow, tc.deny).Allowed(context.Background(), tc.target)
			if got != tc.want {
				t.Fatalf("Allowed(%q) = %v, want %v (reason %q)", tc.target, got, tc.want, reason)
			}
			if tc.reason != "" && (len(reason) < len(tc.reason) || reason[:len(tc.reason)] != tc.reason) {
				t.Fatalf("reason = %q, want prefix %q", reason, tc.reason)
			}
			if tc.want && reason != "" {
				t.Fatalf("allowed target returned reason %q", reason)
			}
		})
	}
}

var _ ScopeChecker = (*ConfigScope)(nil)
