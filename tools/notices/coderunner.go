package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The code runner's image (ee/code-runner/Dockerfile.rust) ships its notices in
// /usr/share/licenses/mcp-registry-code-runner/, next to ee/LICENSE.
const (
	codeRunnerWorkspace = "ee/code-runner"
	codeRunnerLock      = "ee/code-runner/Cargo.lock"
	codeRunnerCargo     = "ee/code-runner/third_party/cargo/NOTICES"
)

// codeRunnerBinaries are the packages of the code runner's cargo workspace whose binaries the
// image holds: the service (code-runner) and the run process (code-runner-run). Built with their
// default features, as the published image is.
var codeRunnerBinaries = []string{"code-runner", "code-runner-run"}

// codeRunnerOwn are the workspace's own crates (ee/LICENSE), left out of the notices.
var codeRunnerOwn = []string{"code-runner", "code-runner-run", "code-runner-protocol", "code-runner-engine"}

// cargoInputsRe finds the recorded hash of the Cargo.lock the notices were made from.
var cargoInputsRe = regexp.MustCompile(`(?m)^Inputs: ` + regexp.QuoteMeta(codeRunnerLock) + ` sha256:([0-9a-f]{64})$`)

// cargoLockHash is the SHA-256 of the code runner's Cargo.lock.
func cargoLockHash(root string) (string, error) {
	lock, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(codeRunnerLock))) //nolint:gosec // G304: a fixed path in the repository
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(lock)
	return hex.EncodeToString(sum[:]), nil
}

// renderCodeRunner lists the crates compiled into the image's two binaries for both of its
// platforms, from the workspace's Cargo.lock (cargo fetches the crate sources its cache lacks).
func renderCodeRunner(root string) ([]byte, error) {
	workspace := filepath.Join(root, filepath.FromSlash(codeRunnerWorkspace))
	crates, err := linkedCrates(workspace, codeRunnerBinaries, codeRunnerOwn...)
	if err != nil {
		return nil, err
	}
	inputs, err := cargoLockHash(root)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("Rust crates compiled into the code runner's binaries (/app/code-runner and\n" +
		"/app/code-runner-run)\n")
	fmt.Fprintf(&b, gen, "code-runner")
	b.WriteString("Inputs: " + codeRunnerLock + " sha256:" + inputs + "\n")
	fmt.Fprintf(&b, "\nThe crates %s with their normal dependencies for\n%s, from %s.\n"+
		"Each crate is listed with the licence its manifest declares and the licence files it ships (for\n"+
		"a choice such as \"MIT OR Apache-2.0\" the recipient may use either); a crate that ships none\n"+
		"is listed with the authors and repository its manifest names. The workspace's own crates are\n"+
		"the code runner's (ee/LICENSE). Monty's crates come from github.com/pydantic/monty at the\n"+
		"commit Cargo.lock records. colored (MPL-2.0) is used unmodified; its source is that version of\n"+
		"the crate on crates.io. The Inputs line is the hash of the Cargo.lock listed from; a test fails\n"+
		"when the file no longer gives it.\n\n",
		strings.Join(codeRunnerBinaries, " and "), strings.Join(rustTargets, " and "), codeRunnerLock)
	if err := crateSections(&b, crates, workspace); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeCodeRunner writes the notices of the code runner's image, after judging them with
// codeRunnerPolicy: nothing is written when a component is refused.
func writeCodeRunner(root string) error {
	data, err := renderCodeRunner(root)
	if err != nil {
		return err
	}
	if problems := codeRunnerPolicy.judge(noticesComponents(codeRunnerCargo, string(data))); len(problems) > 0 {
		return fmt.Errorf("the code runner's notices are not written:\n  %s", strings.Join(problems, "\n  "))
	}
	return writeFile(root, filepath.FromSlash(codeRunnerCargo), data)
}

// codeRunnerComponents is every third-party component the code runner's image redistributes, read
// from its committed notices.
func codeRunnerComponents(root string) ([]component, error) {
	text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(codeRunnerCargo))) //nolint:gosec // G304: a fixed path in the repository
	if err != nil {
		return nil, err
	}
	comps := noticesComponents(codeRunnerCargo, string(text))
	if len(comps) == 0 {
		return nil, fmt.Errorf("%s names no component", codeRunnerCargo)
	}
	return comps, nil
}
