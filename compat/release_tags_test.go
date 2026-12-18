//go:build compat

package compat_test

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// The release workflow's publish job moves the tags X.Y, X and latest only as
// scripts/release-tags.mjs decides from the repository's v* tags: each moves only forward, so a
// maintenance release (2.6.3 from release/2.x) never takes latest from a newer major, and a re-run
// of an older release moves nothing back.
func TestReleaseTagsMoveOnlyForward(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed (the release workflow runs the script with Node 22)")
	}
	run := func(t *testing.T, tags string, args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(node, append([]string{"../scripts/release-tags.mjs"}, args...)...)
		cmd.Stdin = strings.NewReader(tags)
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("running the script: %v", err)
			}
			code = exit.ExitCode()
		}
		return string(out), code
	}
	// What `git ls-remote --tags --refs origin 'v*' | awk '{print $2}'` prints, plus the noise the
	// script must ignore (a peeled line, a pre-release, a tag that is no version).
	history := "refs/tags/v1.0.0\nrefs/tags/v2.6.1\nrefs/tags/v2.6.2\nrefs/tags/v2.6.2^{}\nrefs/tags/v3.0.0-rc.3\nrefs/tags/vnext\n"
	cases := []struct {
		name, tags, version, want string
	}{
		{"3.0.0 over 2.x takes everything", history + "refs/tags/v3.0.0\n", "3.0.0", "latest=true\nmajor=true\nminor=true\n"},
		{"2.6.3 after 3.0.0 keeps 2 and 2.6 but not latest", history + "refs/tags/v3.0.0\nrefs/tags/v2.6.3\n", "2.6.3", "latest=false\nmajor=true\nminor=true\n"},
		{"2.6.3 before any 3.x takes latest", history + "refs/tags/v2.6.3\n", "2.6.3", "latest=true\nmajor=true\nminor=true\n"},
		{"a re-run of 2.6.2 after 2.6.3 moves nothing", history + "refs/tags/v2.6.3\n", "2.6.2", "latest=false\nmajor=false\nminor=false\n"},
		{"2.5.4 after 2.6.x keeps only 2.5", history + "refs/tags/v2.5.4\n", "2.5.4", "latest=false\nmajor=false\nminor=true\n"},
		{"10.0.0 is above 9.9.9 (numbers, not text)", "v9.9.9\nv10.0.0\n", "10.0.0", "latest=true\nmajor=true\nminor=true\n"},
		{"local tag names work too", "v2.6.2\nv3.0.0\n", "3.0.0", "latest=true\nmajor=true\nminor=true\n"},
		{"3.0.1 after 3.1.0 keeps only 3.0", "v3.0.0\nv3.1.0\nv3.0.1\n", "3.0.1", "latest=false\nmajor=false\nminor=true\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, code := run(t, c.tags, c.version)
			if code != 0 || out != c.want {
				t.Errorf("exit %d, output %q; want 0 and %q", code, out, c.want)
			}
		})
	}
	refused := []struct {
		name, tags string
		args       []string
		want       int
	}{
		{"an empty listing (a failed ls-remote)", "", []string{"3.0.0"}, 1},
		{"a listing without the released tag", history, []string{"3.0.0"}, 1},
		{"a pre-release version", history + "refs/tags/v3.0.0-rc.4\n", []string{"3.0.0-rc.4"}, 1},
		{"no version", history, nil, 2},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			if out, code := run(t, c.tags, c.args...); code != c.want || strings.Contains(out, "latest=") {
				t.Errorf("exit %d, output %q; want %d and no decision", code, out, c.want)
			}
		})
	}
}
