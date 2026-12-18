package domain_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

const patchHeader = "Index: f.txt\n===================================================================\n--- f.txt\n+++ f.txt\n"

func numbered(n int, changed ...int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		line := fmt.Sprintf("line %d", i)
		for _, c := range changed {
			if c == i {
				line = fmt.Sprintf("LINE %d", i)
			}
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func TestUnifiedPatch(t *testing.T) {
	cases := []struct {
		name, old, new, want string
	}{
		{"one line changed", "a\nb\nc\n", "a\nB\nc\n", patchHeader + "@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"},
		{"added file", "", "x\n", patchHeader + "@@ -0,0 +1,1 @@\n+x\n"},
		{"removed file", "x\ny\n", "", patchHeader + "@@ -1,2 +0,0 @@\n-x\n-y\n"},
		{"newline added", "x", "x\n", patchHeader + "@@ -1,1 +1,1 @@\n-x\n\\ No newline at end of file\n+x\n"},
		{"newline removed", "x\n", "x", patchHeader + "@@ -1,1 +1,1 @@\n-x\n+x\n\\ No newline at end of file\n"},
		{"equal", "a\nb\n", "a\nb\n", patchHeader},
		{"both empty", "", "", patchHeader},
		{"insert in the middle", "a\nc\n", "a\nb\nc\n", patchHeader + "@@ -1,2 +1,3 @@\n a\n+b\n c\n"},
		{"unterminated context", "a\nb", "a\nB", patchHeader + "@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+B\n\\ No newline at end of file\n"},
		{"unterminated equal tail", "a\nb\nz", "a\nB\nz", patchHeader + "@@ -1,3 +1,3 @@\n a\n-b\n+B\n z\n\\ No newline at end of file\n"},
		{"deletions before additions", "a\nb\nc\n", "b\nx\nc\n", patchHeader + "@@ -1,3 +1,3 @@\n-a\n b\n+x\n c\n"},
		{"replaced block", "k\na\nb\nz\n", "k\nx\ny\nz\n", patchHeader + "@@ -1,4 +1,4 @@\n k\n-a\n-b\n+x\n+y\n z\n"},
		{"swap", "a\nb\nc\nd\n", "d\nc\nb\na\n", patchHeader + "@@ -1,4 +1,4 @@\n-a\n-b\n-c\n d\n+c\n+b\n+a\n"},
	}
	for _, c := range cases {
		got, ok := domain.UnifiedPatch("f.txt", c.old, c.new, 10000)
		if !ok || got != c.want {
			t.Errorf("%s:\n got %q (ok %v)\nwant %q", c.name, got, ok, c.want)
		}
	}
}

func TestUnifiedPatchHunks(t *testing.T) {
	// changes at 2 and 18 are 15 equal lines apart: two hunks, 4 lines of context each
	got, _ := domain.UnifiedPatch("f.txt", numbered(20), numbered(20, 2, 18), 10000)
	if n := strings.Count(got, "\n@@ "); n != 2 || !strings.Contains(got, "@@ -1,6 +1,6 @@\n") || !strings.Contains(got, "@@ -14,7 +14,7 @@\n") {
		t.Fatalf("far changes:\n%s", got)
	}
	// changes at 5 and 12 have 6 equal lines between them: one hunk
	got, _ = domain.UnifiedPatch("f.txt", numbered(20), numbered(20, 5, 12), 10000)
	if n := strings.Count(got, "\n@@ "); n != 1 || !strings.Contains(got, "@@ -1,16 +1,16 @@\n") {
		t.Fatalf("near changes:\n%s", got)
	}
	// 8 equal lines between (the merge limit) still merge, 9 do not
	got, _ = domain.UnifiedPatch("f.txt", numbered(30), numbered(30, 5, 14), 10000)
	if n := strings.Count(got, "\n@@ "); n != 1 {
		t.Fatalf("8 equal lines apart:\n%s", got)
	}
	got, _ = domain.UnifiedPatch("f.txt", numbered(30), numbered(30, 5, 15), 10000)
	if n := strings.Count(got, "\n@@ "); n != 2 {
		t.Fatalf("9 equal lines apart:\n%s", got)
	}
}

func TestUnifiedPatchGivesUp(t *testing.T) {
	var a, b strings.Builder
	for i := 0; i < 30000; i++ {
		fmt.Fprintf(&a, "old %d\n", i)
		fmt.Fprintf(&b, "new %d\n", i)
	}
	start := time.Now()
	patch, ok := domain.UnifiedPatch("f.txt", a.String(), b.String(), 10000)
	if ok || patch != "" {
		t.Fatalf("ok = %v, patch length %d", ok, len(patch))
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
	// the same distance under a bigger budget succeeds
	if _, ok := domain.UnifiedPatch("f.txt", "a\nb\nc\n", "x\ny\nz\n", 6); !ok {
		t.Fatal("6 edits refused under a budget of 6")
	}
	if _, ok := domain.UnifiedPatch("f.txt", "a\nb\nc\n", "x\ny\nz\n", 5); ok {
		t.Fatal("6 edits accepted under a budget of 5")
	}
}

func TestUnifiedPatchLargeButSimilar(t *testing.T) {
	old := numbered(20000)
	changed := numbered(20000, 1, 10000, 20000)
	got, ok := domain.UnifiedPatch("f.txt", old, changed, 10000)
	if !ok || strings.Count(got, "\n@@ ") != 3 {
		t.Fatalf("ok = %v, hunks = %d", ok, strings.Count(got, "\n@@ "))
	}
}

// The patch applies: applying it to the old text gives the new one (a model of git apply good
// enough for the shapes below).
func TestUnifiedPatchRoundTrip(t *testing.T) {
	texts := []string{
		"", "a\n", "a", "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\nl\n", "a\nb\nb\nb\nc\n", "b\na\nb\na\nb\n",
		"x\ny\nz\n", "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\nl\nm", "j\nk\nl\n",
	}
	for _, o := range texts {
		for _, n := range texts {
			patch, ok := domain.UnifiedPatch("f", o, n, 10000)
			if !ok {
				t.Fatalf("%q -> %q gave up", o, n)
			}
			assertDeletionsFirst(t, patch)
			if got := applyPatch(t, o, patch); got != n {
				t.Fatalf("%q -> %q: patch\n%s\napplied gives %q", o, n, patch, got)
			}
		}
	}
}

// assertDeletionsFirst fails when a "+" line precedes a "-" line inside one block of changes.
func assertDeletionsFirst(t *testing.T, patch string) {
	t.Helper()
	sawAdd := false
	for _, l := range strings.SplitAfter(patch, "\n")[4:] {
		switch {
		case strings.HasPrefix(l, "+"):
			sawAdd = true
		case strings.HasPrefix(l, "-"):
			if sawAdd {
				t.Fatalf("a + line precedes a - line in one block:\n%s", patch)
			}
		case strings.HasPrefix(l, "\\"):
		default:
			sawAdd = false
		}
	}
}

// applyPatch applies the hunks of a patch to text, line by line.
func applyPatch(t *testing.T, text, patch string) string {
	t.Helper()
	old := splitKeep(text)
	var out []string
	pos := 0
	lines := strings.SplitAfter(patch, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if !strings.HasPrefix(l, "@@ ") {
			continue
		}
		var os, ol, ns, nl int
		if _, err := fmt.Sscanf(l, "@@ -%d,%d +%d,%d @@", &os, &ol, &ns, &nl); err != nil {
			t.Fatalf("bad hunk header %q", l)
		}
		if ol == 0 {
			os++
		}
		out = append(out, old[pos:os-1]...)
		pos = os - 1
		for i+1 < len(lines) && lines[i+1] != "" && !strings.HasPrefix(lines[i+1], "@@ ") {
			i++
			body := lines[i]
			if strings.HasPrefix(body, "\\") {
				// the previous line has no terminator
				if prev := lines[i-1]; prev[0] != '-' {
					out[len(out)-1] = strings.TrimSuffix(out[len(out)-1], "\n")
				}
				continue
			}
			switch body[0] {
			case ' ':
				out = append(out, body[1:])
				pos++
			case '-':
				pos++
			case '+':
				out = append(out, body[1:])
			}
		}
	}
	out = append(out, old[pos:]...)
	return strings.Join(out, "")
}

func splitKeep(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}
