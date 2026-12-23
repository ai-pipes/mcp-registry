// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

// The harness of the integration tests against the real code runner image
// (ee/code-runner/Dockerfile), run hardened with the docker CLI, as gitea_contract_int_test.go
// does: this layer does not use Testcontainers.
//
// Every test has its own internal network, which only its runners and a relay join. The relay is
// this test binary, compiled for Linux and run in a container on that network and on a second,
// ordinary one with a port published on the host's loopback. The client under test runs here, in
// the test: it resolves host names with the network's own DNS through the relay (Config.Resolver)
// and dials runners through it (an HTTP CONNECT tunnel under Config.HTTP's transport). That works
// the same on Linux and on macOS, where Docker Desktop reaches neither container addresses nor the
// network's DNS from the host, and it keeps the runners on a network with no way out.
//
// Every container and network of these tests carries the label mcp-registry.test=code-runner and is
// removed when its test ends. A run that was killed (Ctrl-C twice, a timeout) can leave some
// behind; remove them, containers first, with:
//
//	docker rm -f $(docker ps -aq --filter label=mcp-registry.test=code-runner); docker network rm $(docker network ls -q --filter label=mcp-registry.test=code-runner)

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/platform/license/licensetest"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const (
	// testImage is the test target of the runner's Dockerfile: the licence issuer's keys replaced
	// by the test pair. runtimeImage is the published target, built to check its keys.
	testImage    = "mcp-registry-code-runner:test"
	runtimeImage = "mcp-registry-code-runner:int-runtime"
	repoRoot     = "../../../../.."
	// relayEnv makes this test binary a relay instead of running tests; its value is the port.
	relayEnv  = "CODE_RUNNER_TEST_RELAY"
	relayPort = "9000"
	// intToken is the runners' token, at least 32 bytes.
	intToken = "integration-test-token-0123456789abcdef"
	// pauseScript stops at its first call until it is resumed.
	pauseScript = "result = f()"
	pauseStubs  = "def f() -> int: ...\n"
)

// hardened are the flags of every runner container (ee/code-runner/README.md): a read-only root,
// no capabilities, no new privileges, an unprivileged user. Memory and process limits are added per
// runner, sized for its CODE_RUNNER_WORKERS.
var hardened = []string{"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", "65534"}

// TestMain builds the runner's two images, unless the environment says otherwise:
//
//	CODE_RUNNER_INT_DOCKERFILE   the Dockerfile, from the repository root (default ee/code-runner/Dockerfile)
//	CODE_RUNNER_INT_BUILD_ARGS   build arguments, "--build-arg A=1 --build-arg B=2"
//	CODE_RUNNER_INT_PREBUILT=1   build nothing: use the images testImage and runtimeImage as they are
//	CODE_RUNNER_INT_SKIP=1       skip the whole package (another job tests the images)
func TestMain(m *testing.M) {
	if port := os.Getenv(relayEnv); port != "" {
		serveRelay(port)
		return
	}
	if os.Getenv("CODE_RUNNER_INT_SKIP") == "1" {
		fmt.Println("code runner images are tested by the code-runner job")
		return
	}
	if os.Getenv("CODE_RUNNER_INT_PREBUILT") != "1" {
		dockerfile := os.Getenv("CODE_RUNNER_INT_DOCKERFILE")
		if dockerfile == "" {
			dockerfile = "ee/code-runner/Dockerfile"
		}
		buildArgs := strings.Fields(os.Getenv("CODE_RUNNER_INT_BUILD_ARGS"))
		for _, b := range [][]string{
			{"--target", "test", "-t", testImage},
			{"--target", "runtime", "-t", runtimeImage},
		} {
			args := append([]string{"build", "-q", "-f", repoRoot + "/" + dockerfile}, buildArgs...)
			args = append(args, b...)
			if out, err := docker(nil, append(args, repoRoot)...); err != nil {
				fmt.Fprintf(os.Stderr, "build the code runner image (is Docker running?): %v\n%s\n", err, out)
				os.Exit(1)
			}
		}
	}
	code := m.Run()
	if relayBinary != "" {
		_ = os.RemoveAll(filepath.Dir(relayBinary))
	}
	os.Exit(code)
}

// fixture is one test's internal network and the relay into it.
type fixture struct {
	name  string // prefix of its containers and networks
	label []string
	relay string       // the relay's address on the host's loopback
	http  *http.Client // to the internal network, through the relay
	plain *http.Client // to the relay itself
}

// runner is a runner container.
type runnerContainer struct {
	name string
	ip   string // its address on the internal network
}

var (
	relayBinary     string
	relayBinaryErr  error
	relayBinaryOnce sync.Once
)

// buildRelay compiles this test binary for the Docker server's Linux, once.
func buildRelay(t *testing.T) string {
	t.Helper()
	relayBinaryOnce.Do(func() {
		arch, err := docker(nil, "version", "-f", "{{.Server.Arch}}")
		if err != nil {
			relayBinaryErr = err
			return
		}
		dir, err := os.MkdirTemp("", "code-runner-relay-")
		if err != nil {
			relayBinaryErr = err
			return
		}
		relayBinary = filepath.Join(dir, "relay")
		cmd := exec.Command("go", "test", "-c", "-tags", "integration", "-o", relayBinary, ".") //nolint:gosec // G204: constant arguments
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			relayBinaryErr = fmt.Errorf("compile the relay: %w: %s", err, out)
		}
	})
	if relayBinaryErr != nil {
		t.Fatal(relayBinaryErr)
	}
	return relayBinary
}

// newFixture makes the test's networks and starts its relay. All of it is removed when the test
// ends.
func newFixture(t *testing.T, what string) *fixture {
	t.Helper()
	bin := buildRelay(t)
	f := &fixture{
		name:  fmt.Sprintf("code-runner-%s-%d-%d", what, os.Getpid(), time.Now().UnixNano()),
		label: []string{"--label", "mcp-registry.test=code-runner"},
	}
	edge := f.name + "-edge"
	for _, n := range [][]string{{"--internal", f.name}, {edge}} {
		if _, err := docker(nil, append(append([]string{"network", "create"}, f.label...), n...)...); err != nil {
			t.Fatalf("%v (is Docker running?)", err)
		}
		t.Cleanup(func() { _, _ = docker(nil, "network", "rm", n[len(n)-1]) })
	}

	relay := f.name + "-relay"
	t.Cleanup(func() { _, _ = docker(nil, "rm", "-f", "-v", relay) })
	// The runner's own image serves as the relay's base: it is built already and pinned by digest.
	if _, err := docker(nil, append(append([]string{"create", "--name", relay}, f.label...),
		"--network", edge, "-p", "127.0.0.1::"+relayPort, "-e", relayEnv+"="+relayPort,
		"--user", "65534", "--entrypoint", "/relay", testImage)...); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"network", "connect", f.name, relay},
		{"cp", bin, relay + ":/relay"},
		{"start", relay},
	} {
		if _, err := docker(nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	out, err := docker(nil, "port", relay, relayPort+"/tcp")
	if err != nil {
		t.Fatal(err)
	}
	f.relay = strings.TrimSpace(strings.Split(out, "\n")[0])
	f.http = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DialContext: f.dial}}
	f.plain = &http.Client{Timeout: 10 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := f.lookup("localhost"); err == nil {
			return f
		}
		if time.Now().After(deadline) {
			logs, _ := docker(nil, "logs", relay)
			t.Fatalf("the relay did not answer: %s", logs)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// sizing is a runner container's memory and process limits (docker's --memory and --pids-limit).
type sizing struct{ memory, pids string }

// runnerCPUs is the CPU limit (--cpus) of every runner container. Fixed, so that the runner sees
// the same CPU count on every host, and at most 16, so that the tasks term of the README's rule for
// CPUs above 16 is 0. Keep it equal to runnerCPUs in ee/platform/eeapp/codemode_runner_int_test.go.
const runnerCPUs = "2"

// sized returns the sizing that ee/code-runner/README.md gives a runner of workers workers on
// runnerCPUs CPUs at the default memoryBytes of 64 MiB: workers × (64 + 112) MiB + 128 MiB of
// memory and workers × 3 + 32 tasks (no per-CPU term: runnerCPUs is at most 16).
func sized(workers int) sizing {
	return sizing{memory: strconv.Itoa(workers*sizedWorkerMiB+128) + "m", pids: strconv.Itoa(workers*3 + 32)}
}

// sizedWorkerMiB is the README's memory per worker at the default memoryBytes: 64 MiB + 112 MiB.
const sizedWorkerMiB = 64 + 112

// runnerOf is runner for the given image.
func (f *fixture) runnerOf(t *testing.T, image, name, alias string, workers int, l sizing) runnerContainer {
	t.Helper()
	r := f.startRunnerOf(t, image, name, alias, workers, l)
	f.awaitHealthy(t, r)
	return r
}

// runner starts a hardened runner container on the internal network under alias, with workers
// workers and the given memory and process limits, and waits for its /healthz.
func (f *fixture) runner(t *testing.T, name, alias string, workers int, l sizing) runnerContainer {
	t.Helper()
	r := f.startRunner(t, name, alias, workers, l)
	f.awaitHealthy(t, r)
	return r
}

// startRunner starts the container without waiting for it.
func (f *fixture) startRunner(t *testing.T, name, alias string, workers int, l sizing) runnerContainer {
	t.Helper()
	return f.startRunnerOf(t, testImage, name, alias, workers, l)
}

// startRunnerOf is startRunner for the given image.
func (f *fixture) startRunnerOf(t *testing.T, image, name, alias string, workers int, l sizing) runnerContainer {
	t.Helper()
	full := f.name + "-" + name
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "30", full).CombinedOutput() //nolint:gosec // G204: a container this test named
			t.Logf("last log lines of %s:\n%s", full, logs)
		}
		_, _ = docker(nil, "rm", "-f", "-v", full)
	})
	args := append(append([]string{"run", "-d", "--name", full}, f.label...), hardened...)
	args = append(args, "--cpus", runnerCPUs, "--memory", l.memory, "--pids-limit", l.pids, "--stop-timeout", "140",
		"--network", f.name, "--network-alias", alias,
		"-e", "CODE_RUNNER_TOKEN", "-e", "CODE_RUNNER_WORKERS="+strconv.Itoa(workers), image)
	// The token goes through the docker CLI's environment, not its arguments.
	if _, err := docker([]string{"CODE_RUNNER_TOKEN=" + intToken}, args...); err != nil {
		t.Fatal(err)
	}
	ip, err := docker(nil, "inspect", "-f", `{{(index .NetworkSettings.Networks "`+f.name+`").IPAddress}}`, full)
	if err != nil || ip == "" {
		t.Fatalf("the address of %s: %q, %v", full, ip, err)
	}
	return runnerContainer{name: full, ip: ip}
}

// awaitHealthy polls the runner's /healthz until it answers 200.
func (f *fixture) awaitHealthy(t *testing.T, r runnerContainer) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if f.get(t, r.ip, "/healthz") == http.StatusOK {
			return
		}
		if running, _ := docker(nil, "inspect", "-f", "{{.State.Running}}", r.name); running != "true" {
			t.Fatalf("%s stopped before it was healthy", r.name)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s was not healthy within a minute", r.name)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// get sends GET path to the runner at ip and returns the status, 0 when it was not reached.
func (f *fixture) get(t *testing.T, ip, path string) int {
	t.Helper()
	code, _ := f.fetch(ip, path)
	return code
}

func (f *fixture) fetch(ip, path string) (int, string) {
	resp, err := f.http.Get("http://" + net.JoinHostPort(ip, "8080") + path)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

var busyLine = regexp.MustCompile(`(?m)^code_runner_workers_busy (\d+)$`)

// busy is the runner's code_runner_workers_busy.
func (f *fixture) busy(t *testing.T, r runnerContainer) int {
	t.Helper()
	code, body := f.fetch(r.ip, "/metrics")
	m := busyLine.FindStringSubmatch(body)
	if code != http.StatusOK || m == nil {
		t.Fatalf("%s /metrics: %d %q", r.name, code, body)
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// client is a Client for url that resolves and dials through the relay and sends licence (none
// when it is empty).
func (f *fixture) client(t *testing.T, url, licence string) *Client {
	t.Helper()
	c, err := New(Config{
		URLs:     []string{url},
		Token:    kernel.NewSecret(intToken),
		Licence:  func() string { return licence },
		Resolver: relayResolver{f},
		Refresh:  time.Second,
		HTTP:     &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: f.dial}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// dial opens a connection to addr on the internal network: a CONNECT tunnel through the relay. A
// runner the relay could not reach is a dial error, as a refused connection is.
func (f *fixture) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", f.relay)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (net.Conn, error) {
		_ = conn.Close()
		return nil, &net.OpError{Op: "dial", Net: network, Err: err}
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr); err != nil {
		return fail(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return fail(err)
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fail(fmt.Errorf("relay: %s", bytes.TrimSpace(msg)))
	}
	if br.Buffered() > 0 {
		return fail(errors.New("relay: bytes after the CONNECT answer"))
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// lookup asks the relay for the addresses of host on the internal network.
func (f *fixture) lookup(host string) ([]string, error) {
	resp, err := f.plain.Get("http://" + f.relay + "/lookup?host=" + url.QueryEscape(host))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var addrs []string
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("lookup %s: %s", host, bytes.TrimSpace(msg))
	}
	return addrs, json.NewDecoder(resp.Body).Decode(&addrs)
}

// relayResolver resolves with the internal network's DNS, through the relay.
type relayResolver struct{ f *fixture }

func (r relayResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	return r.f.lookup(host)
}

// serveRelay is the relay, in its container: GET /lookup?host= answers the addresses of a host
// name as a JSON list, and CONNECT opens a tunnel to an address of the internal network.
func serveRelay(port string) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			tunnel(w, r)
			return
		}
		addrs, err := net.DefaultResolver.LookupHost(r.Context(), r.URL.Query().Get("host"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(addrs)
	})
	srv := &http.Server{Addr: ":" + port, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func tunnel(w http.ResponseWriter, r *http.Request) {
	up, err := net.DialTimeout("tcp", r.Host, 2*time.Second) //nolint:gosec // G704: the relay of a test network, which holds only its runners
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = up.Close()
		http.Error(w, "no hijacking", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	down, buf, err := hj.Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	go func() {
		_, _ = io.Copy(up, buf)
		_ = up.Close()
	}()
	_, _ = io.Copy(down, up)
	_ = down.Close()
}

// licenceKey is a licence key with code_mode, valid for a year, signed by the test pair of
// ee/platform/license.
func licenceKey(t *testing.T) string {
	t.Helper()
	now := time.Now()
	return licensetest.Sign(t, licensetest.Claims{
		Customer: "Integration", Seats: 5, Features: []string{"code_mode"},
		IssuedAt: now.Add(-24 * time.Hour), ExpiresAt: now.Add(365 * 24 * time.Hour),
	})
}

// startMessage is a start of code with a fresh run id.
func startMessage(script, stubs string, functions []string, limits Limits) StartRun {
	if functions == nil {
		functions = []string{}
	}
	return StartRun{Protocol: 1, RunID: newRunID(), Script: script, Stubs: stubs, Functions: functions, Limits: limits}
}

var (
	runSeq   atomic.Int64
	runEpoch = time.Now().UnixNano()
)

// newRunID is a run id unique to this process and its start: the pid, the start time and a
// counter, in the shape of a UUID.
func newRunID() string {
	return fmt.Sprintf("%08x-%04x-4000-8000-%012x", os.Getpid()&0xffffffff, runEpoch>>16&0xffff,
		(runEpoch<<16+runSeq.Add(1))&(1<<48-1))
}

// docker runs the docker CLI with env added to this process's environment and returns its output.
func docker(env []string, args ...string) (string, error) {
	cmd := exec.Command("docker", args...) //nolint:gosec // G204: the test's own docker commands, with constants and generated names
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return strings.TrimSpace(errb.String()), fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}
