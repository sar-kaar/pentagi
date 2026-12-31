package blackboard

import (
	"context"
	"errors"
	"testing"
)

func fakeRunner(results ...RunResult) Runner {
	i := 0
	return func(context.Context, string) RunResult {
		if i >= len(results) {
			return RunResult{Err: errors.New("unexpected run")}
		}
		result := results[i]
		i++
		return result
	}
}

func TestPoCVerify(t *testing.T) {
	t.Run("verified with two identical successful runs", func(t *testing.T) {
		v := NewPoCVerifier(fakeRunner(RunResult{Stdout: " success\n", ExitCode: 0}, RunResult{Stdout: "success", ExitCode: 0}))
		got := v.verify(context.Background(), Candidate{PoC: "run", SuccessSubstr: "success"})
		if !got.Verified || got.Confidence != 1 || got.EvidenceDigest == "" {
			t.Fatalf("unexpected verdict: %+v", got)
		}
	})

	t.Run("withhold on empty PoC", func(t *testing.T) {
		got := NewPoCVerifier(fakeRunner()).verify(context.Background(), Candidate{})
		if got.Verified || got.Reason != "no PoC to verify" {
			t.Fatalf("unexpected verdict: %+v", got)
		}
	})

	t.Run("fail on nonzero exit", func(t *testing.T) {
		got := NewPoCVerifier(fakeRunner(RunResult{Stdout: "output", ExitCode: 1}, RunResult{Stdout: "output", ExitCode: 1})).verify(context.Background(), Candidate{PoC: "run"})
		if got.Verified || got.Reason != "poc failed to run" {
			t.Fatalf("unexpected verdict: %+v", got)
		}
	})

	t.Run("fail when success marker absent", func(t *testing.T) {
		got := NewPoCVerifier(fakeRunner(RunResult{Stdout: "nope", ExitCode: 0}, RunResult{Stdout: "nope", ExitCode: 0})).verify(context.Background(), Candidate{PoC: "run", SuccessSubstr: "success"})
		if got.Verified || got.Reason != "success marker absent" {
			t.Fatalf("unexpected verdict: %+v", got)
		}
	})

	t.Run("fail on unstable output", func(t *testing.T) {
		got := NewPoCVerifier(fakeRunner(RunResult{Stdout: "first", ExitCode: 0}, RunResult{Stdout: "second", ExitCode: 0})).verify(context.Background(), Candidate{PoC: "run"})
		if got.Verified || got.Reason != "unstable output across runs" {
			t.Fatalf("unexpected verdict: %+v", got)
		}
	})

	t.Run("digest is stable and normalized", func(t *testing.T) {
		got := NewPoCVerifier(fakeRunner(RunResult{Stdout: "  alpha\n beta ", ExitCode: 0}, RunResult{Stdout: "alpha beta", ExitCode: 0})).verify(context.Background(), Candidate{PoC: "run"})
		want := NewPoCVerifier(fakeRunner(RunResult{Stdout: "alpha beta", ExitCode: 0}, RunResult{Stdout: "alpha beta", ExitCode: 0})).verify(context.Background(), Candidate{PoC: "run"})
		if !got.Verified || got.EvidenceDigest == "" || got.EvidenceDigest != want.EvidenceDigest {
			t.Fatalf("unexpected verdicts: got %+v, want %+v", got, want)
		}
	})
}

func TestTrivialPoCRejected(t *testing.T) {
	ran := false
	runner := func(_ context.Context, _ string) RunResult {
		ran = true
		return RunResult{Stdout: "HTB{x}", ExitCode: 0}
	}
	v := NewPoCVerifier(runner)
	for _, poc := range []string{
		"echo HTB{x}", "printf 'HTB{x}'", "true", "sh -c 'echo HTB{x}'", "/bin/bash -c \"echo HTB{x}\"", "cat",
	} {
		vd := v.verify(context.Background(), Candidate{PoC: poc, SuccessSubstr: "HTB{x}"})
		if vd.Verified {
			t.Errorf("trivial PoC %q was verified; must be rejected", poc)
		}
	}
	if ran {
		t.Error("trivial PoC should be rejected before the runner executes it")
	}
}

func TestNonTrivialPoCStillVerifies(t *testing.T) {
	runner := func(_ context.Context, _ string) RunResult { return RunResult{Stdout: "200", ExitCode: 0} }
	v := NewPoCVerifier(runner)
	vd := v.verify(context.Background(), Candidate{PoC: "curl -s -o /dev/null -w '%{http_code}' http://t", SuccessSubstr: "200"})
	if !vd.Verified {
		t.Fatalf("legitimate PoC should verify, got %+v", vd)
	}
	// a cat with a file path is legitimate proof
	vd2 := v.verify(context.Background(), Candidate{PoC: "cat /flag", SuccessSubstr: "200"})
	if !vd2.Verified {
		t.Fatalf("cat <file> should be allowed, got %+v", vd2)
	}
}
