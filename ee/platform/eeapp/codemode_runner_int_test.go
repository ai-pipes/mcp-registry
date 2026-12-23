// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

// The code runner the end-to-end tests of code mode run against: the test target of the runner's
// Dockerfile (the licence issuer's keys replaced by the test pair), run hardened with the docker
// CLI, its port published on the host's loopback. The tests depend only on the runner's HTTP
// protocol (design 8), never on how the runner is built.
//
// Every container carries the label mcp-registry.test=code-runner and is removed when its test
// ends. A run that was killed can leave some behind; remove them with:
//
//	docker rm -f $(docker ps -aq --filter label=mcp-registry.test=code-runner)

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// codeRunnerImage is the test target of the runner's Dockerfile.
	codeRunnerImage = "mcp-registry-code-runner:test"
	// eeRepoRoot is the repository root, from this package.
	eeRepoRoot = "../../.."
	// msgRunnerImagesElsewhere skips the runner's tests when another job tests its images.
	msgRunnerImagesElsewhere = "code runner images are tested by the code-runner job"
)

// runnerCPUs is the CPU limit (--cpus) of every runner container: fixed, so that the runner sees
// the same CPU count on every host, and at most 16. Keep it equal to runnerCPUs in
// ee/modules/codemode/infra/runner/fixture_int_test.go.
const runnerCPUs = "2"

// hardenedRunner are the flags of every runner container (ee/code-runner/README.md): a read-only
// root, no capabilities, no new privileges, an unprivileged user.
var hardenedRunner = []string{"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", "65534"}

var (
	runnerImageOnce sync.Once
	runnerImageErr  error
)

// runnerImage builds the runner's test image once per package run, unless the environment says
// otherwise (as the runner client's own integration tests read it):
//
//	CODE_RUNNER_INT_DOCKERFILE   the Dockerfile, from the repository root (default ee/code-runner/Dockerfile)
//	CODE_RUNNER_INT_BUILD_ARGS   build arguments, "--build-arg A=1 --build-arg B=2"
//	CODE_RUNNER_INT_PREBUILT=1   build nothing: use the image codeRunnerImage as it is
//	CODE_RUNNER_INT_SKIP=1       skip every test that needs a runner
func runnerImage(t *testing.T) {
	t.Helper()
	if os.Getenv("CODE_RUNNER_INT_SKIP") == "1" {
		t.Skip(msgRunnerImagesElsewhere)
	}
	runnerImageOnce.Do(func() {
		if os.Getenv("CODE_RUNNER_INT_PREBUILT") == "1" {
			return
		}
		dockerfile := os.Getenv("CODE_RUNNER_INT_DOCKERFILE")
		if dockerfile == "" {
			dockerfile = "ee/code-runner/Dockerfile"
		}
		args := append([]string{"build", "-q", "-f", eeRepoRoot + "/" + dockerfile}, strings.Fields(os.Getenv("CODE_RUNNER_INT_BUILD_ARGS"))...)
		args = append(args, "--target", "test", "-t", codeRunnerImage, eeRepoRoot)
		if _, err := dockerCLI(nil, args...); err != nil {
			runnerImageErr = fmt.Errorf("build the code runner image (is Docker running?): %w", err)
		}
	})
	if runnerImageErr != nil {
		t.Fatal(runnerImageErr)
	}
}

// runnerContainer is a runner container and its address on the host's loopback.
type runnerContainer struct {
	name string
	url  string
}

var runnerSeq struct {
	sync.Mutex
	n int
}

// startCodeRunner runs one hardened runner container with its port published on 127.0.0.1 and
// returns its URL; it is removed when the test ends. The image is built once per package run.
// Memory and processes are sized for workers by the rule of ee/code-runner/README.md at the default
// memoryBytes of 64 MiB: workers x (64 + 112) MiB + 128 MiB, workers x 3 + 32, on runnerCPUs CPUs (at most 16, so the rule's tasks term for
// CPUs above 16 is 0).
func startCodeRunner(t *testing.T, workers int) (url string, c runnerContainer) {
	t.Helper()
	runnerImage(t)
	runnerSeq.Lock()
	runnerSeq.n++
	n := runnerSeq.n
	runnerSeq.Unlock()
	name := fmt.Sprintf("code-runner-eeapp-%d-%d-%d", os.Getpid(), time.Now().UnixNano(), n)
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := dockerCLI(nil, "logs", "--tail", "30", name)
			t.Logf("last log lines of %s:\n%s", name, logs)
		}
		_, _ = dockerCLI(nil, "rm", "-f", "-v", name)
	})
	args := append([]string{"run", "-d", "--name", name, "--label", "mcp-registry.test=code-runner"}, hardenedRunner...)
	args = append(args,
		"--cpus", runnerCPUs, "--memory", strconv.Itoa(workers*(64+112)+128)+"m", "--pids-limit", strconv.Itoa(workers*3+32),
		"-p", "127.0.0.1::8080",
		"-e", "CODE_RUNNER_TOKEN", "-e", "CODE_RUNNER_WORKERS="+strconv.Itoa(workers), codeRunnerImage)
	// The token goes through the docker CLI's environment, not its arguments.
	if _, err := dockerCLI([]string{"CODE_RUNNER_TOKEN=" + runnerToken}, args...); err != nil {
		t.Fatal(err)
	}
	out, err := dockerCLI(nil, "port", name, "8080/tcp")
	if err != nil {
		t.Fatal(err)
	}
	c = runnerContainer{name: name, url: "http://" + strings.TrimSpace(strings.Split(out, "\n")[0])}
	deadline := time.Now().Add(60 * time.Second)
	for {
		if code, _ := c.get("/healthz"); code == http.StatusOK {
			return c.url, c
		}
		if running, _ := dockerCLI(nil, "inspect", "-f", "{{.State.Running}}", name); running != "true" {
			t.Fatalf("%s stopped before it was healthy", name)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s was not healthy within a minute", name)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// get sends GET path to the runner: the status (0 when it was not reached) and the headers.
func (c runnerContainer) get(path string) (int, http.Header) {
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(c.url + path)
	if err != nil {
		return 0, nil
	}
	_ = res.Body.Close()
	return res.StatusCode, res.Header
}

// stop is docker stop: its runs are lost.
func (c runnerContainer) stop(t *testing.T) {
	t.Helper()
	if _, err := dockerCLI(nil, "stop", "-t", "2", c.name); err != nil {
		t.Fatal(err)
	}
}

// busy is the runner's busy workers, from X-Code-Runner-Load of GET /readyz.
func (c runnerContainer) busy(t *testing.T) int {
	t.Helper()
	code, h := c.get("/readyz")
	load := h.Get("X-Code-Runner-Load")
	busy, _, ok := strings.Cut(load, "/")
	n, err := strconv.Atoi(busy)
	if code != http.StatusOK || !ok || err != nil {
		t.Fatalf("%s /readyz: %d, load %q", c.name, code, load)
	}
	return n
}

// dockerCLI runs the docker CLI with env added to this process's environment: its output.
func dockerCLI(env []string, args ...string) (string, error) {
	cmd := exec.Command("docker", args...) //nolint:gosec // G204: the test's own docker commands, with constants and generated names
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return strings.TrimSpace(errb.String()), fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}
