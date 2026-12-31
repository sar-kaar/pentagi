package providers

import "testing"

func TestParseWorkerPoC(t *testing.T) {
	t.Run("well-formed block", func(t *testing.T) {
		res := "I confirmed the issue.\n<<<POC>>>\nCOMMAND: curl -s http://t:8099 | grep -c ok\nSUCCESS: 1\n<<<END>>>\n"
		poc, success, ok := parseWorkerPoC(res)
		if !ok {
			t.Fatal("expected ok")
		}
		if poc != "curl -s http://t:8099 | grep -c ok" {
			t.Errorf("poc = %q", poc)
		}
		if success != "1" {
			t.Errorf("success = %q", success)
		}
	})

	t.Run("no block = unconfirmed", func(t *testing.T) {
		if _, _, ok := parseWorkerPoC("Could not confirm anything."); ok {
			t.Fatal("expected not ok without a PoC block")
		}
	})

	t.Run("block without command = unconfirmed", func(t *testing.T) {
		res := "<<<POC>>>\nSUCCESS: x\n<<<END>>>"
		if _, _, ok := parseWorkerPoC(res); ok {
			t.Fatal("expected not ok when COMMAND is missing")
		}
	})

	t.Run("unterminated block = unconfirmed", func(t *testing.T) {
		res := "<<<POC>>>\nCOMMAND: echo hi"
		if _, _, ok := parseWorkerPoC(res); ok {
			t.Fatal("expected not ok when end marker is missing")
		}
	})
}
