//go:build compat

package compat_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// releaseNotesChangelog has an unreleased section, a release with sub-headings and an older one.
const releaseNotesChangelog = `# Changelog

## [Unreleased]

### Added

- next thing

## [2.7.0] - 2027-01-01

## [2.5.0] - 2026-12-20

### Upgrade notes

1. note five

### Added

- five added

## [2.4.0] - 2026-12-05

- four
`

// The release workflow writes each tag's GitHub Release from scripts/release-notes.mjs: the
// dated changelog section of the version, whole, the commands that verify its images and, from
// 3.0.0, the client CLI's release assets with the command that verifies their build provenance.
func TestReleaseNotesTakeTheChangelogSection(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed (the release workflow runs the script with Node 22)")
	}
	script, err := os.ReadFile("../scripts/release-notes.mjs")
	if err != nil {
		t.Fatal(err)
	}
	runWith := func(t *testing.T, version, staged string, args ...string) (string, int) {
		t.Helper()
		root := t.TempDir()
		files := map[string]string{
			"scripts/release-notes.mjs": string(script),
			"VERSION":                   version + "\n",
			// staged goes right after the unreleased section, where the project stages a version.
			"CHANGELOG.md": strings.Replace(releaseNotesChangelog, "## [2.7.0]", staged+"## [2.7.0]", 1),
		}
		for name, content := range files {
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		out, err := exec.Command(node, append([]string{filepath.Join(root, "scripts/release-notes.mjs")}, args...)...).CombinedOutput()
		code := 0
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	run := func(t *testing.T, version string, args ...string) (string, int) {
		t.Helper()
		return runWith(t, version, "", args...)
	}
	has := func(t *testing.T, out string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("the notes lack %q:\n%s", w, out)
			}
		}
	}
	lacks := func(t *testing.T, out string, unwanted ...string) {
		t.Helper()
		for _, u := range unwanted {
			if strings.Contains(out, u) {
				t.Errorf("the notes hold %q:\n%s", u, out)
			}
		}
	}

	t.Run("a release takes its whole section and both images", func(t *testing.T) {
		out, code := run(t, "2.5.0", "2.5.0", "Ai-Pipes/mcp-registry")
		if code != 0 {
			t.Fatalf("exit %d, want 0: %s", code, out)
		}
		has(t, out, "### Upgrade notes", "1. note five", "### Added", "- five added",
			"ghcr.io/ai-pipes/mcp-registry:2.5.0", "ghcr.io/ai-pipes/mcp-registry-ee:2.5.0",
			"-R Ai-Pipes/mcp-registry", `release\.yml@refs/tags/v`)
		lacks(t, out, "- four", "next thing")
	})
	t.Run("a release before 2.5.0 has no enterprise image", func(t *testing.T) {
		out, code := run(t, "2.5.0", "2.4.0", "ai-pipes/mcp-registry")
		if code != 0 {
			t.Fatalf("exit %d, want 0: %s", code, out)
		}
		has(t, out, "- four", "ghcr.io/ai-pipes/mcp-registry:2.4.0")
		lacks(t, out, "mcp-registry-ee")
	})
	t.Run("from 3.0.0 the notes end with the client CLI's assets", func(t *testing.T) {
		out, code := runWith(t, "3.0.0", "## [3.0.0] - 2027-02-01\n\n- three\n\n", "3.0.0", "ai-pipes/mcp-registry")
		if code != 0 {
			t.Fatalf("exit %d, want 0: %s", code, out)
		}
		has(t, out, "- three", "## Client CLI",
			"skills-registry-linux-amd64", "skills-registry-linux-arm64", "skills-registry-darwin-amd64",
			"skills-registry-darwin-arm64", "skills-registry-windows-amd64.exe", "skills-registry-windows-arm64.exe",
			"SHA256SUMS", "NOTICES", "sha256sum -c SHA256SUMS --ignore-missing", "skills-registry login <PUBLIC_URL>",
			"gh attestation verify skills-registry-<os>-<arch> -R ai-pipes/mcp-registry --source-ref refs/tags/v3.0.0")
		cli := strings.Index(out, "## Client CLI")
		if cli < strings.Index(out, "## Verify the images") {
			t.Errorf("the client CLI block is not the last one:\n%s", out)
		}
	})
	t.Run("before 3.0.0 the notes have no client CLI block", func(t *testing.T) {
		out, code := runWith(t, "2.6.2", "## [2.6.2] - 2026-12-30\n\n- six two\n\n", "2.6.2", "ai-pipes/mcp-registry")
		if code != 0 {
			t.Fatalf("exit %d, want 0: %s", code, out)
		}
		has(t, out, "- six two")
		lacks(t, out, "Client CLI", "SHA256SUMS", "skills-registry")
	})
	t.Run("a version without a dated entry is refused", func(t *testing.T) {
		if out, code := run(t, "2.6.0", "2.6.0", "ai-pipes/mcp-registry"); code != 1 || !strings.Contains(out, "no dated entry for 2.6.0") {
			t.Errorf("exit %d (%s), want 1 naming the missing entry", code, out)
		}
	})
	t.Run("an empty section is refused", func(t *testing.T) {
		if out, code := run(t, "2.7.0", "2.7.0", "ai-pipes/mcp-registry"); code != 1 || !strings.Contains(out, "no notes for 2.7.0") {
			t.Errorf("exit %d (%s), want 1 naming the empty section", code, out)
		}
	})
	t.Run("a rehearsal takes the unreleased section until the version is dated", func(t *testing.T) {
		out, code := run(t, "2.6.0", "--rehearsal", "ai-pipes/mcp-registry")
		if code != 0 {
			t.Fatalf("exit %d, want 0: %s", code, out)
		}
		has(t, out, "next thing", "ghcr.io/ai-pipes/mcp-registry:2.6.0")
		out, code = run(t, "2.5.0", "--rehearsal", "ai-pipes/mcp-registry")
		if code != 0 {
			t.Fatalf("exit %d, want 0: %s", code, out)
		}
		has(t, out, "- five added")
		lacks(t, out, "next thing")
	})
	t.Run("a rehearsal takes the version's own Unreleased section", func(t *testing.T) {
		// The project stages a release as `## [X.Y.Z] - Unreleased` until it is dated.
		out, code := runWith(t, "2.6.0", "## [2.6.0] - Unreleased\n\n- six staged\n\n", "--rehearsal", "ai-pipes/mcp-registry")
		if code != 0 {
			t.Fatalf("exit %d, want 0: %s", code, out)
		}
		has(t, out, "- six staged")
		lacks(t, out, "next thing")
		if out, code := runWith(t, "2.6.0", "## [2.6.0] - Unreleased\n\n- six staged\n\n", "2.6.0", "ai-pipes/mcp-registry"); code != 1 {
			t.Errorf("a tag of an undated version: exit %d (%s), want 1", code, out)
		}
	})
	t.Run("missing arguments are a usage error", func(t *testing.T) {
		for _, args := range [][]string{{}, {"2.5.0"}, {"--rehearsal"}} {
			if out, code := run(t, "2.5.0", args...); code != 2 {
				t.Errorf("%v: exit %d (%s), want 2", args, code, out)
			}
		}
	})
}
