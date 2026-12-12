//go:build compat

package compat_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// pinnedRelease matches a raw download URL of this repository pinned to a release tag.
var pinnedRelease = regexp.MustCompile(`raw\.githubusercontent\.com/ai-pipes/mcp-registry/v(\d+\.\d+\.\d+)/`)

// pinProblems lists every pinned release tag in content that is not v<version>, and a file that
// pins none (each of these files is meant to carry the install command of the current release).
func pinProblems(name, content, version string) []string {
	var problems []string
	matches := pinnedRelease.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		problems = append(problems, name+" pins no release tag")
	}
	for _, m := range matches {
		if m[1] != version {
			problems = append(problems, name+" pins v"+m[1]+", the VERSION file says "+version)
		}
	}
	if name == "scripts/install.sh" {
		if m := regexp.MustCompile(`(?m)^RELEASE=(\S*)$`).FindStringSubmatch(content); m == nil || m[1] != version {
			problems = append(problems, "scripts/install.sh has no RELEASE="+version)
		}
	}
	return problems
}

// The documented install commands (the quick start, the installer and the prompt for an AI agent)
// download files of one release by tag: every place pins the tag of the VERSION file, so a release
// cannot ship a README that installs the previous one (CONTRIBUTING.md, "Releasing", step 3).
func TestTheInstallCommandsPinTheRelease(t *testing.T) {
	raw, err := os.ReadFile("../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	version := strings.TrimSpace(string(raw))
	for _, name := range []string{"README.md", "AGENTS.md", "quickstart.compose.yml", "scripts/install.sh"} {
		content, err := os.ReadFile("../" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pinProblems(name, string(content), version) {
			t.Error(p)
		}
	}
}

func TestPinProblemsCatchesAStalePin(t *testing.T) {
	stale := "curl https://raw.githubusercontent.com/ai-pipes/mcp-registry/v2.6.1/x | sh\n"
	if got := pinProblems("README.md", stale, "2.6.2"); len(got) != 1 {
		t.Errorf("a stale pin: %v, want one problem", got)
	}
	if got := pinProblems("README.md", "no command here\n", "2.6.2"); len(got) != 1 {
		t.Errorf("no pin: %v, want one problem", got)
	}
	script := "RELEASE=2.6.1\ncurl https://raw.githubusercontent.com/ai-pipes/mcp-registry/v2.6.2/x\n"
	if got := pinProblems("scripts/install.sh", script, "2.6.2"); len(got) != 1 {
		t.Errorf("a stale RELEASE: %v, want one problem", got)
	}
	ok := "RELEASE=2.6.2\ncurl https://raw.githubusercontent.com/ai-pipes/mcp-registry/v2.6.2/x\n"
	if got := pinProblems("scripts/install.sh", ok, "2.6.2"); len(got) != 0 {
		t.Errorf("current pins: %v, want none", got)
	}
}
