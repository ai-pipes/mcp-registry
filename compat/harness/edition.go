//go:build compat

package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// The edition of the image under test. Two images are built from this tree: the core
// (mcp-registry:compat) and the enterprise edition (mcp-registry-ee:compat, make compat-image-ee).
// Without a licence key the enterprise image answers as the core, except where the editions differ
// by design: it applies its own migration set `ee` (ee/migrations: ee_0001_platform.sql with
// ee_platform.restrictions, and the files after it), it has no downgrade guard (it IS the edition
// the guard protects), the reference 2.4.0 refuses a database it migrated, and every start logs
// one `licence none` warning. The few scenarios that touch these differences have an enterprise
// branch (`if harness.EE()`), next to the core's and the reference's, which stay as strict as
// before.
//
// The edition is declared, not guessed: COMPAT_EDITION is `core` (unset or empty: the default, the
// core image and the reference) or `ee` (make compat-ee). Every start of the image under test is
// then checked against the `edition` field of its `starting` record (absent in the reference 2.4.0,
// which is the core), so a run that names the enterprise image but declares the core (or the other
// way round) fails at the first boot instead of passing through the wrong branches.
const (
	editionVar   = "COMPAT_EDITION"
	EditionCore  = "core"
	EditionEE    = "ee"
	eeImageVar   = "COMPAT_EE_IMAGE"
	defaultEE    = "mcp-registry-ee:compat"
	eeCLI        = "mcp-registry"
	startingMsg  = "starting"
	editionField = "edition"
)

// parseEdition reads the value of COMPAT_EDITION.
func parseEdition(value string) (string, error) {
	switch value {
	case "", EditionCore:
		return EditionCore, nil
	case EditionEE:
		return EditionEE, nil
	}
	return "", fmt.Errorf("%s: %q is neither %s nor %s", editionVar, value, EditionCore, EditionEE)
}

// Edition is the declared edition of the image under test; an invalid value fails every boot (see
// checkEdition), so here it reads as the core.
func Edition() string {
	e, err := parseEdition(os.Getenv(editionVar))
	if err != nil {
		return EditionCore
	}
	return e
}

// EE reports whether the image under test is declared the enterprise edition.
func EE() bool { return Edition() == EditionEE }

// EEImage is the enterprise image the core run hands a database to and from (the edition hand-over
// scenario): COMPAT_EE_IMAGE, else mcp-registry-ee:compat (make compat-image-ee). EECLI is its CLI.
func EEImage() string { return envOr(eeImageVar, defaultEE) }

// EECLI is the invocation prefix of the enterprise image's CLI (the same command as the core's).
func EECLI() string { return eeCLI }

// RequireEEImage fails the test with a clear message when the enterprise image is not in the local
// Docker image store. Nothing is built here: make compat-image-ee builds it from this tree.
func RequireEEImage(t *testing.T) string {
	t.Helper()
	image := EEImage()
	if _, err := dockerErr("image", "inspect", "-f", "{{.Id}}", image); err != nil {
		t.Fatalf("the enterprise image %q is not present locally (%v): build it with `make compat-image-ee`, or name another one in %s; the database hand-over between the editions needs it", image, err, eeImageVar)
	}
	return image
}

// FixedInEnv reports whether COMPAT_FIXED selects d, for a scenario that decides before it boots a
// stack (Stack.Fixed says the same for a stack). An invalid value fails the test.
func FixedInEnv(t *testing.T, d Deviation) bool {
	t.Helper()
	fixed, err := fixedFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	return fixed[d]
}

// editionOfLog returns the edition the first `starting` record of an app log names: its `edition`
// field, or the core when the record has none (the reference 2.4.0 logs no edition). Lines that are
// not JSON are skipped. A log without a `starting` record is an error.
func editionOfLog(logs string) (string, error) {
	for _, line := range strings.Split(logs, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil || rec["msg"] != startingMsg {
			continue
		}
		switch e := rec[editionField].(type) {
		case nil:
			return EditionCore, nil
		case string:
			return e, nil
		default:
			return "", fmt.Errorf("the starting record's edition is %v, not a string", e)
		}
	}
	return "", fmt.Errorf("the app logged no %q record", startingMsg)
}

// judgeEdition compares the declared edition (the value of COMPAT_EDITION) with the one an app log
// names.
func judgeEdition(declared, logs string) error {
	want, err := parseEdition(declared)
	if err != nil {
		return err
	}
	got, err := editionOfLog(logs)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("the image under test starts as the %q edition, but %s declares %q: run the enterprise image with %s=ee (make compat-ee), the core and the reference without it", got, editionVar, want, editionVar)
	}
	return nil
}

// checkEdition judges a started app against COMPAT_EDITION when it runs the image under test
// (other images, such as the reference as an upgrade source, are not judged).
func (s *Stack) checkEdition() error {
	if s.image != DefaultImage() {
		return nil
	}
	logs, err := dockerLogs(s.app, "")
	if err != nil {
		return fmt.Errorf("docker logs: %w", err)
	}
	return judgeEdition(os.Getenv(editionVar), logs)
}
