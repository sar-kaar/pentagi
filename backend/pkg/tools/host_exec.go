package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// ErrInfraUnavailable marks a failure that is an infrastructure outage (the
// host-exec gateway is down/unreachable), not a command or logic failure. It
// lets the controller pause/surface "infra unavailable" instead of treating the
// outage as a normal tool failure that triggers replanning and burns the
// subtask budget writing "gateway down" (upstream reliability gap B2).
var ErrInfraUnavailable = errors.New("host-exec infra unavailable")

type hostExecRequest struct {
	Command  string  `json:"command"`
	Cwd      string  `json:"cwd,omitempty"`
	Timeout  float64 `json:"timeout,omitempty"`
	StdinB64 string  `json:"stdin_b64,omitempty"`
}

type hostExecResponse struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
	TimedOut bool   `json:"timed_out"`
}

func hostExecEnabled() bool { return strings.EqualFold(os.Getenv("PENTAGI_HOST_EXEC"), "true") }

func runHostExec(ctx context.Context, command, cwd string, timeout time.Duration, stdin []byte) (hostExecResponse, error) {
	token := os.Getenv("PENTAGI_HOST_EXEC_TOKEN")
	if token == "" {
		return hostExecResponse{}, fmt.Errorf("PENTAGI_HOST_EXEC_TOKEN is required when host exec is enabled")
	}
	url := os.Getenv("PENTAGI_HOST_EXEC_URL")
	if url == "" {
		url = "http://172.17.0.1:8765/exec"
	}
	reqBody := hostExecRequest{Command: command, Cwd: cwd}
	if timeout > 0 {
		reqBody.Timeout = timeout.Seconds()
	}
	if stdin != nil {
		reqBody.StdinB64 = base64.StdEncoding.EncodeToString(stdin)
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return hostExecResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return hostExecResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		// A transport-level failure (dial/connection refused, reset, DNS, TLS,
		// timeout) means the gateway itself is unreachable - an infra outage, not
		// a command failure. Tag it so callers can pause instead of replanning.
		return hostExecResponse{}, fmt.Errorf("%w: host exec request failed: %v", ErrInfraUnavailable, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return hostExecResponse{}, fmt.Errorf("%w: reading host exec response: %v", ErrInfraUnavailable, err)
	}
	// 502/503/504 from the gateway mean the upstream executor is down/overloaded -
	// also an infra outage rather than a legitimate command result.
	if resp.StatusCode == http.StatusBadGateway ||
		resp.StatusCode == http.StatusServiceUnavailable ||
		resp.StatusCode == http.StatusGatewayTimeout {
		return hostExecResponse{}, fmt.Errorf("%w: gateway returned %s: %s", ErrInfraUnavailable, resp.Status, string(data))
	}
	if resp.StatusCode != http.StatusOK {
		return hostExecResponse{}, fmt.Errorf("host exec gateway returned %s: %s", resp.Status, string(data))
	}
	var result hostExecResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return hostExecResponse{}, fmt.Errorf("invalid host exec response: %w", err)
	}
	return result, nil
}

// HostExecResult is the exported outcome of a host-exec command, for callers
// outside this package (the blackboard engine's PoC verifier re-runs commands
// on the Kali host through this).
type HostExecResult struct {
	Output   string
	ExitCode int
	TimedOut bool
}

// HostExecEnabled reports whether host execution is turned on.
func HostExecEnabled() bool { return hostExecEnabled() }

// HostExec runs a command on the Kali host via the host-exec gateway and returns
// its result. It is the exported entry point the blackboard verifier uses to
// re-run a PoC from clean state. An ErrInfraUnavailable error means the gateway
// is down (not a command failure).
func HostExec(ctx context.Context, command, cwd string, timeout time.Duration) (HostExecResult, error) {
	resp, err := runHostExec(ctx, command, cwd, timeout, nil)
	if err != nil {
		return HostExecResult{}, err
	}
	return HostExecResult{Output: resp.Output, ExitCode: resp.ExitCode, TimedOut: resp.TimedOut}, nil
}
