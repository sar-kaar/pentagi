package providers

import (
	"strings"
	"testing"
)

func TestExtractPatchPattern(t *testing.T) {
	diff := `--- a/auth.go
+++ b/auth.go
@@ -10,7 +10,7 @@
-	if user.Role == "admin" {
-	if user.Role == "admin" {
+	if user.Role == "admin" && user.Verified {
 	context line
-		grantAccess()
`
	got := ExtractPatchPattern(diff, 20)
	// '---' header excluded, '-' lines kept, duplicates removed, '+'/context ignored.
	want := []string{`if user.Role == "admin" {`, `grantAccess()`}
	if len(got) != len(want) {
		t.Fatalf("got %d lines %q, want %d %q", len(got), got, len(want), want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestExtractPatchPattern_Cap(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 50; i++ {
		b.WriteString("-line" + string(rune('a'+i%26)) + string(rune('0'+i)) + "\n")
	}
	if n := len(ExtractPatchPattern(b.String(), 5)); n != 5 {
		t.Fatalf("expected cap at 5, got %d", n)
	}
}

func TestBuildVariantQuestion(t *testing.T) {
	q := buildVariantQuestion("find incomplete fix", "http://t", []string{`role=="admin"`})
	for _, must := range []string{"VARIANT HUNTER", "incomplete fix", "http://t", `role=="admin"`, pocBegin, pocEnd} {
		if !strings.Contains(q, must) {
			t.Errorf("variant question missing %q", must)
		}
	}
}
