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
