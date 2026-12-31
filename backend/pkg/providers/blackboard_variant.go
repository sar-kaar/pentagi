package providers

import (
	"fmt"
	"strings"
)

// CapabilityVariant is the variant-hunter role: given a known/patched weakness,
// it looks for an incomplete fix and sibling occurrences of the same pattern
// elsewhere on the target - the "one bug found -> search the pattern everywhere"
// and "patched CVE -> look for the incomplete fix" hunting strategies.
const CapabilityVariant = "variant"

// ExtractPatchPattern pulls the pre-patch (vulnerable) lines out of a unified
// diff: the lines removed by the fix (leading '-', excluding the '---' file
// header). Those lines are the signature the variant hunter searches for. It
// returns at most maxLines de-duplicated, trimmed, non-empty lines.
func ExtractPatchPattern(diff string, maxLines int) []string {
	if maxLines <= 0 {
		maxLines = 20
	}
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(diff, "\n") {
		if !strings.HasPrefix(line, "-") || strings.HasPrefix(line, "---") {
			continue
		}
		code := strings.TrimSpace(line[1:])
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

// buildVariantQuestion asks the agent to hunt variants of a patched weakness: an
// incomplete fix at the patched site and sibling occurrences of the same pattern
// elsewhere on the target. It carries the same PoC-block contract as the
// pentester worker so findings are verifiable.
func buildVariantQuestion(hypothesis, target string, patternLines []string) string {
	var b strings.Builder
	b.WriteString("You are a VARIANT HUNTER. A weakness was patched; hunt for (a) an incomplete fix at the patched site and (b) sibling occurrences of the same pattern elsewhere on the AUTHORIZED target.\n")
	fmt.Fprintf(&b, "HYPOTHESIS: %s\nTARGET: %s\n", strings.TrimSpace(hypothesis), strings.TrimSpace(target))
	if len(patternLines) > 0 {
		b.WriteString("\nVULNERABLE PATTERN (pre-patch lines removed by the fix):\n")
		for _, l := range patternLines {
			fmt.Fprintf(&b, "  - %s\n", l)
		}
	}
	b.WriteString("\nStay strictly on this target; do not touch anything out of scope.\n")
	b.WriteString("When (and ONLY when) you confirm a reachable variant, end your result with EXACTLY this block:\n")
	b.WriteString(pocBegin + "\n")
	b.WriteString("COMMAND: <one non-interactive shell command that reproduces the variant from a clean state>\n")
	b.WriteString("SUCCESS: <a substring that appears in that command's output only when the variant is real>\n")
	b.WriteString(pocEnd + "\n")
	b.WriteString("If you cannot confirm a variant, do NOT emit the block.")
	return b.String()
}
