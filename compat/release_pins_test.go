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

// quickstartDefaultImage is the quick start's default image; quickstartImageTag any published image
// the compose file names (the core or -ee, with its tag).
var (
	quickstartDefaultImage = regexp.MustCompile(`\$\{MCP_REGISTRY_IMAGE:-ghcr\.io/ai-pipes/mcp-registry:([^}]*)\}`)
	quickstartImageTag     = regexp.MustCompile(`ghcr\.io/ai-pipes/mcp-registry(?:-ee)?:([0-9A-Za-z._-]+)`)
)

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
	if name == "quickstart.compose.yml" {
		// The quick start follows the release's major: the tag the compose file of v<version> pulls
		// is <major> (the core and the -ee example alike), never an older major's moving tag.
		major, _, _ := strings.Cut(version, ".")
		if m := quickstartDefaultImage.FindStringSubmatch(content); m == nil || m[1] != major {
			problems = append(problems, "quickstart.compose.yml has no default image ${MCP_REGISTRY_IMAGE:-ghcr.io/ai-pipes/mcp-registry:"+major+"} (the major of VERSION "+version+")")
		}
		for _, m := range quickstartImageTag.FindAllStringSubmatch(content, -1) {
			if m[1] != major {
				problems = append(problems, "quickstart.compose.yml names "+m[0]+", the VERSION file's major is "+major)
			}
		}
	}
	if name == "scripts/install.sh" {
		if m := regexp.MustCompile(`(?m)^RELEASE=(\S*)$`).FindStringSubmatch(content); m == nil || m[1] != version {
			problems = append(problems, "scripts/install.sh has no RELEASE="+version)
		}
	}
	// The client CLI's installers install the newest release of their major: they carry the major
	// of VERSION (the release they come from), never an older one.
	major, _, _ := strings.Cut(version, ".")
	if name == "scripts/install-cli.sh" {
		if m := regexp.MustCompile(`(?m)^MAJOR=(\S*)$`).FindStringSubmatch(content); m == nil || m[1] != major {
			problems = append(problems, "scripts/install-cli.sh has no MAJOR="+major+" (the major of VERSION "+version+")")
		}
	}
	if name == "scripts/install-cli.ps1" {
		if m := regexp.MustCompile(`(?m)^\$Major = '([^']*)'\r?$`).FindStringSubmatch(content); m == nil || m[1] != major {
			problems = append(problems, "scripts/install-cli.ps1 has no $Major = '"+major+"' (the major of VERSION "+version+")")
		}
	}
	return problems
}

// The documented install commands (the quick start, the installer, the prompt for an AI agent and
// the client CLI's installers in README.md and UPGRADING.md) download files of one release by tag: every place pins the tag of the VERSION file, so a release
// cannot ship a README that installs the previous one (CONTRIBUTING.md, "Releasing", step 3); the
// quick start's default image is the moving tag of VERSION's major (step 4).
func TestTheInstallCommandsPinTheRelease(t *testing.T) {
	raw, err := os.ReadFile("../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	version := strings.TrimSpace(string(raw))
	for _, name := range []string{"README.md", "AGENTS.md", "UPGRADING.md", "quickstart.compose.yml", "scripts/install.sh", "scripts/install-cli.sh", "scripts/install-cli.ps1"} {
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
	pinned := "# curl https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.sh | sh\n"
	if got := pinProblems("scripts/install-cli.sh", pinned+"MAJOR=3\n", "3.1.0"); len(got) != 0 {
		t.Errorf("the CLI installer of the current major: %v, want none", got)
	}
	if got := pinProblems("scripts/install-cli.sh", pinned+"MAJOR=2\n", "3.1.0"); len(got) != 1 {
		t.Errorf("the CLI installer of the previous major: %v, want one problem", got)
	}
	if got := pinProblems("scripts/install-cli.sh", "MAJOR=3\n", "3.1.0"); len(got) != 1 {
		t.Errorf("the CLI installer without a pinned URL: %v, want one problem", got)
	}
	if got := pinProblems("scripts/install-cli.ps1", pinned+"$Major = '3'\r\n", "3.1.0"); len(got) != 0 {
		t.Errorf("the Windows CLI installer of the current major: %v, want none", got)
	}
	if got := pinProblems("scripts/install-cli.ps1", pinned+"$Major = '2'\n", "3.1.0"); len(got) != 1 {
		t.Errorf("the Windows CLI installer of the previous major: %v, want one problem", got)
	}
	if got := pinProblems("scripts/install-cli.ps1", strings.ReplaceAll(pinned, "v3.1.0", "v3.0.0")+"$Major = '3'\n", "3.1.0"); len(got) != 1 {
		t.Errorf("the Windows CLI installer with a stale URL: %v, want one problem", got)
	}
}

func TestPinProblemsCatchesAQuickStartImageOfAnotherMajor(t *testing.T) {
	compose := func(core, ee string) string {
		return "# curl https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.0.0/quickstart.compose.yml\n" +
			"    image: ${MCP_REGISTRY_IMAGE:-ghcr.io/ai-pipes/mcp-registry:" + core + "}\n" +
			"      # (MCP_REGISTRY_IMAGE=ghcr.io/ai-pipes/mcp-registry-ee:" + ee + ");\n"
	}
	if got := pinProblems("quickstart.compose.yml", compose("3", "3"), "3.0.0"); len(got) != 0 {
		t.Errorf("the current major: %v, want none", got)
	}
	if got := pinProblems("quickstart.compose.yml", compose("2", "3"), "3.0.0"); len(got) != 2 {
		t.Errorf("a default image of the previous major: %v, want two problems (no default of 3, a :2 named)", got)
	}
	if got := pinProblems("quickstart.compose.yml", compose("3", "2"), "3.0.0"); len(got) != 1 {
		t.Errorf("an -ee example of the previous major: %v, want one problem", got)
	}
	if got := pinProblems("quickstart.compose.yml", compose("latest", "3"), "3.0.0"); len(got) != 2 {
		t.Errorf("a default image on latest: %v, want two problems", got)
	}
	if got := pinProblems("quickstart.compose.yml", strings.ReplaceAll(compose("2", "2"), "/v3.0.0/", "/v2.6.3/"), "2.6.3"); len(got) != 0 {
		t.Errorf("a 2.x maintenance release on :2: %v, want none", got)
	}
}
