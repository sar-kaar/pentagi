package blackboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

type RunResult struct {
	Stdout   string
	ExitCode int
	Err      error
}

type Runner func(ctx context.Context, command string) RunResult

type Candidate struct {
	PoC           string
	SuccessSubstr string
}

type Verdict struct {
	Verified       bool
	EvidenceDigest string
	Confidence     float64
	Reason         string
}

type PoCVerifier struct {
	Runner  Runner
	Repeats int
}

func NewPoCVerifier(r Runner) *PoCVerifier {
	return &PoCVerifier{Runner: r, Repeats: 2}
}

func (v *PoCVerifier) verify(ctx context.Context, c Candidate) (verdict Verdict) {
	defer func() {
		if recover() != nil {
			verdict = Verdict{Verified: false, Confidence: 0, Reason: "poc failed to run"}
		}
	}()

	if c.PoC == "" {
		return Verdict{Reason: "no PoC to verify"}
	}
	if trivialPoC(c.PoC) {
		// A command whose output comes only from its own arguments (echo HTB{...})
		// proves nothing about the target: re-running it always "matches". Reject
		// it so a hallucinated marker can never earn verification/reward/skill.
		return Verdict{Reason: "trivial self-proving PoC rejected"}
	}
	if v == nil || v.Runner == nil {
		return Verdict{Reason: "poc failed to run"}
	}
	repeats := v.Repeats
	if repeats <= 0 {
		repeats = 2
	}

	var first string
	var hasOutput bool
	allSucceeded := true
	markerAbsent := false
	unstable := false
	for i := 0; i < repeats; i++ {
		run := v.Runner(ctx, c.PoC)
		normalized := normalize(run.Stdout)
		if run.Stdout != "" {
			hasOutput = true
			if i == 0 || first == "" {
				first = normalized
			}
		}
		if i > 0 && normalized != first {
			unstable = true
		}
		if run.Err != nil || run.ExitCode != 0 {
			allSucceeded = false
		}
		if c.SuccessSubstr != "" && !strings.Contains(run.Stdout, c.SuccessSubstr) {
			allSucceeded = false
			markerAbsent = true
		}
	}

	if hasOutput {
		digest := sha256.Sum256([]byte(first))
		verdict.EvidenceDigest = hex.EncodeToString(digest[:])
	}
	if !allSucceeded {
		verdict.Reason = "poc failed to run"
		if markerAbsent {
			verdict.Reason = "success marker absent"
		}
		return verdict
	}
	if unstable {
		verdict.Reason = "unstable output across runs"
		return verdict
	}
	verdict.Verified = true
	verdict.Confidence = 1.0
	return verdict
}

func normalize(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

// trivialPoC reports whether a command produces output solely from its own
// arguments (echo/printf/true/:/yes ...), optionally wrapped in a shell. Such a
// command's output is a constant the agent chose, so re-running it is not proof.
func trivialPoC(poc string) bool {
	s := strings.TrimSpace(poc)
	// Peel a leading "sh -c '...'" / "bash -lc \"...\"" wrapper.
	for _, pfx := range []string{"sh -c", "bash -c", "sh -lc", "bash -lc", "/bin/sh -c", "/bin/bash -c"} {
		if strings.HasPrefix(s, pfx) {
			s = strings.TrimSpace(s[len(pfx):])
			s = strings.Trim(s, "'\"")
			s = strings.TrimSpace(s)
			break
		}
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return true
	}
	switch strings.ToLower(fields[0]) {
	case "echo", "printf", "true", ":", "yes", "print", "cat":
		// `cat <file>` can be legitimate proof, but `cat` with no file (or a heredoc)
		// is not; treat bare echo-family as trivial. `cat FILE` has an arg that is a
		// path, so only reject cat when it has no path-like argument.
		if strings.ToLower(fields[0]) == "cat" {
			return len(fields) < 2
		}
		return true
	}
	return false
}
