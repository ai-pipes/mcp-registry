//go:build compat

package harness

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// egressTrapPackage is the trap program (compat/cmd/egress-trap), built for the database image's
// architecture and run in a container of that image (already pulled for every stack, and it has
// no program of ours: the binary is copied in).
const egressTrapPackage = "github.com/ai-pipes/mcp-registry/compat/cmd/egress-trap"

// EgressTrap records the app container's attempts to reach anything outside the stack by name.
// Given in Options.Egress, it is started on the stack's network before the app, and the app
// container (not the one-off CLI containers) gets its address as --dns: Docker's embedded
// resolver answers the stack's own names (db, the container names; host.docker.internal is in
// /etc/hosts) itself and forwards every other lookup to the trap, which records it, answers A
// queries with its own address and records the connections that follow on ports 80 and 443. It
// sees names, not connections to literal addresses. It is removed with the stack.
type EgressTrap struct {
	container string
	address   string
}

var egressBuild struct {
	once sync.Once
	path string
	err  error
}

// buildEgressTrap builds the trap once per test process, for the architecture of dbImage.
func buildEgressTrap() (string, error) {
	egressBuild.once.Do(func() {
		arch, err := inspectArch(dbImage)
		if err != nil {
			egressBuild.err = err
			return
		}
		dir, err := os.MkdirTemp("", "compat-egress-")
		if err != nil {
			egressBuild.err = err
			return
		}
		out := filepath.Join(dir, "egress-trap")
		cmd := exec.Command("go", "build", "-tags", "compat", "-o", out, egressTrapPackage)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
		if msg, err := cmd.CombinedOutput(); err != nil {
			egressBuild.err = fmt.Errorf("building the egress trap: %w: %s", err, strings.TrimSpace(string(msg)))
			return
		}
		egressBuild.path = out
	})
	return egressBuild.path, egressBuild.err
}

// start runs the trap on the stack's network and waits for its `ready <address>` line.
func (e *EgressTrap) start(s *Stack) error {
	bin, err := buildEgressTrap()
	if err != nil {
		return err
	}
	e.container = s.network + "-egress"
	create := append([]string{"create", "--name", e.container, "--network", s.network, "--entrypoint", "/egress-trap"}, s.labels()...)
	if _, err = dockerErr(append(create, dbImage)...); err != nil {
		return err
	}
	if _, err = dockerErr("cp", bin, e.container+":/egress-trap"); err != nil {
		return err
	}
	if _, err = dockerErr("start", e.container); err != nil {
		return err
	}
	return waitFor("the egress trap to listen", 30*time.Second, func() (bool, error) {
		logs, err := dockerLogs(e.container, "")
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(logs, "\n") {
			if addr, ok := strings.CutPrefix(strings.TrimSpace(line), "ready "); ok {
				e.address = addr
				return true, nil
			}
		}
		return false, nil
	})
}

// Address is the trap's address on the stack's network (the app's --dns).
func (e *EgressTrap) Address() string { return e.address }

// Records returns what the trap recorded so far, one entry per line: `dns <type> <name>` for a
// forwarded lookup, `tcp <port> <first line or tls or ->` for a connection.
// A trap that is no longer running is an error: lookups would go unrecorded.
func (e *EgressTrap) Records() ([]string, error) {
	running, err := dockerErr("inspect", "-f", "{{.State.Running}}", e.container)
	if err != nil {
		return nil, err
	}
	if running != "true" {
		return nil, fmt.Errorf("the egress trap %s is not running", e.container)
	}
	logs, err := dockerLogs(e.container, "")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "ready ") {
			out = append(out, line)
		}
	}
	return out, nil
}
