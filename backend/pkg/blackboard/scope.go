package blackboard

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ConfigScope is the config-driven ScopeChecker: the hosts and networks a tool is authorized to access.
// Deny rules always take precedence over allow rules.
type ConfigScope struct {
	Allow []string
	Deny  []string
}

// New constructs a scope from allow and deny rules.
func NewConfigScope(allow, deny []string) *ConfigScope {
	return &ConfigScope{Allow: append([]string(nil), allow...), Deny: append([]string(nil), deny...)}
}

type target struct {
	host string
	port string
	ip   net.IP
}

func parseTarget(raw string) (target, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return target{}, fmt.Errorf("empty target")
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return target{}, fmt.Errorf("malformed URL target")
		}
		s = u.Host
	}

	host, port, err := splitHostPort(s)
	if err != nil {
		return target{}, err
	}
	host = normalizeHost(host)
	if host == "" {
		return target{}, fmt.Errorf("empty host")
	}
	if ip := net.ParseIP(host); ip != nil {
		return target{host: host, port: port, ip: ip}, nil
	}
	if strings.ContainsAny(host, "/?#@[] \t\r\n") {
		return target{}, fmt.Errorf("malformed host")
	}
	return target{host: host, port: port}, nil
}

func splitHostPort(s string) (string, string, error) {
	if strings.HasPrefix(s, "[") {
		h, p, err := net.SplitHostPort(s)
		if err != nil {
			return "", "", fmt.Errorf("malformed host or port")
		}
		if !validPort(p) {
			return "", "", fmt.Errorf("malformed port")
		}
		return h, p, nil
	}
	if ip := net.ParseIP(s); ip != nil {
		return s, "", nil
	}
	if strings.Count(s, ":") > 1 {
		return "", "", fmt.Errorf("IPv6 targets must use brackets when specifying a port")
	}
	if i := strings.LastIndexByte(s, ':'); i >= 0 {
		h, p := s[:i], s[i+1:]
		if h == "" || !validPort(p) {
			return "", "", fmt.Errorf("malformed host or port")
		}
		return h, p, nil
	}
	return s, "", nil
}

func validPort(p string) bool {
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

func normalizeHost(h string) string {
	h = strings.TrimSuffix(strings.TrimSpace(h), ".")
	return strings.ToLower(h)
}

// Allowed reports whether target is in the authorized scope. A matching deny
// rule takes precedence, and malformed targets are always refused.
func (s *ConfigScope) Allowed(_ context.Context, raw string) (bool, string) {
	t, err := parseTarget(raw)
	if err != nil {
		return false, "unparseable target: " + err.Error()
	}
	if s == nil {
		return false, "empty scope authorizes nothing"
	}
	for _, rule := range s.Deny {
		if ruleMatches(rule, t) {
			return false, "denied by rule " + rule
		}
	}
	if len(s.Allow) == 0 {
		return false, "empty scope authorizes nothing"
	}
	for _, rule := range s.Allow {
		if ruleMatches(rule, t) {
			return true, ""
		}
	}
	return false, "not in authorized scope"
}

func ruleMatches(raw string, t target) bool {
	r := strings.TrimSpace(raw)
	if r == "" {
		return false
	}
	if _, network, err := net.ParseCIDR(r); err == nil {
		return t.ip != nil && network.Contains(t.ip)
	}

	host, port, err := splitHostPort(r)
	if err != nil {
		return false
	}
	if port != "" && port != t.port {
		return false
	}
	host = normalizeHost(host)
	if host == "" {
		return false
	}
	if strings.HasPrefix(host, "*.") {
		suffix := strings.TrimPrefix(host, "*.")
		return suffix != "" && strings.HasSuffix(t.host, "."+suffix) && len(t.host) > len(suffix)+1
	}
	return host == t.host
}
