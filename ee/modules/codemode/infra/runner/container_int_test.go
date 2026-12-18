// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

// Integration tests against the real code runner image (ee/code-runner/Dockerfile), run hardened
// with the docker CLI, as gitea_contract_int_test.go does: this layer does not use Testcontainers.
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
	"slices"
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

func TestMain(m *testing.M) {
	if port := os.Getenv(relayEnv); port != "" {
		serveRelay(port)
		return
	}
	for _, b := range [][]string{
		{"--target", "test", "-t", testImage},
		{"--target", "runtime", "-t", runtimeImage},
	} {
		args := append([]string{"build", "-q", "-f", repoRoot + "/ee/code-runner/Dockerfile"}, b...)
		if out, err := docker(nil, append(args, repoRoot)...); err != nil {
			fmt.Fprintf(os.Stderr, "build the code runner image (is Docker running?): %v\n%s\n", err, out)
			os.Exit(1)
		}
	}
	code := m.Run()
	if relayBinary != "" {
		_ = os.RemoveAll(filepath.Dir(relayBinary))
	}
	os.Exit(code)
}

// TestContainerProbes runs scripts that try to break out of their limits against one hardened
// runner of four workers in 256 MiB of memory.
func TestContainerProbes(t *testing.T) {
	f := newFixture(t, "probes")
	// Tasks by the README's rule for 4 workers (4 × 24 + 40; at 64 a third paused run could not
	// start). Memory is far below its 640 MiB on purpose: four bombs must exhaust it.
	r := f.runner(t, "probe", "code-runner", 4, "256m", "136")
	c := f.client(t, "http://code-runner:8080", licenceKey(t))
	ctx := context.Background()

	run := func(t *testing.T, code string, limits Limits) (Step, time.Duration) {
		t.Helper()
		t0 := time.Now()
		_, step, err := c.Start(ctx, startMessage(code, "", nil, limits))
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		return step, time.Since(t0)
	}
	failedWith := func(t *testing.T, step Step, kind, limit string) {
		t.Helper()
		if step.Type != "failed" || step.Kind != kind || step.Limit != limit {
			t.Fatalf("step = %+v, want failed %s %s", step, kind, limit)
		}
	}
	const memoryBomb = "x = []\nwhile True:\n    x.append('a' * 1000000)\n"

	t.Run("an endless loop ends at its CPU time", func(t *testing.T) {
		step, took := run(t, "while True:\n    pass\n", DefaultLimits)
		failedWith(t, step, "limit", "cpu_time")
		t.Logf("ended after %s", took.Round(time.Millisecond))
		if took > 12*time.Second {
			t.Fatalf("ended after %s, want at most 12 s", took)
		}
	})

	t.Run("a memory bomb ends at its memory, and the next run is done", func(t *testing.T) {
		step, _ := run(t, memoryBomb, DefaultLimits)
		failedWith(t, step, "limit", "memory")
		step, _ = run(t, "result = 1", DefaultLimits)
		if step.Type != "done" || string(step.Result) != "1" {
			t.Fatalf("step = %+v, want done 1", step)
		}
	})

	// Four bombs at once need more than the container has: Monty stops some, the kernel's OOM
	// killer takes the hosts of others (never the runner), and a spare host it took is replaced.
	t.Run("four memory bombs at once in 256 MiB leave the runner serving", func(t *testing.T) {
		for round := range 3 {
			steps := make([]Step, 4)
			errs := make([]error, 4)
			var wg sync.WaitGroup
			for i := range 4 {
				wg.Go(func() {
					_, steps[i], errs[i] = c.Start(ctx, startMessage(memoryBomb, "", nil, DefaultLimits))
				})
			}
			wg.Wait()
			for i := range 4 {
				if errs[i] != nil {
					t.Fatalf("round %d, bomb %d: %v", round, i, errs[i])
				}
				s := steps[i]
				memoryOrRuntime := s.Kind == "runtime" || s.Kind == "limit" && s.Limit == "memory"
				if s.Type != "failed" || !memoryOrRuntime {
					t.Fatalf("round %d, bomb %d: step = %+v, want failed memory or runtime", round, i, s)
				}
			}
			if code := f.get(t, r.ip, "/healthz"); code != http.StatusOK {
				t.Fatalf("round %d: /healthz = %d", round, code)
			}
			step, took := run(t, "result = 1", Limits{CPUMs: 1000, MemoryBytes: 64 << 20, IdleMs: 1000, ResultBytes: 24_000})
			if step.Type != "done" || took > 2*time.Second {
				t.Fatalf("round %d: the next run: %+v after %s, want done at once", round, step, took)
			}
		}
		if running, _ := docker(nil, "inspect", "-f", "{{.State.Running}}", r.name); running != "true" {
			t.Fatal("the runner stopped")
		}
	})

	t.Run("deep recursion is a runtime error", func(t *testing.T) {
		step, _ := run(t, "def f(n):\n    return f(n + 1)\nresult = f(0)\n", DefaultLimits)
		failedWith(t, step, "runtime", "")
	})

	t.Run("a result over its limit", func(t *testing.T) {
		step, _ := run(t, "result = 'a' * 30000", DefaultLimits)
		failedWith(t, step, "limit", "result_size")
	})

	t.Run("no file system", func(t *testing.T) {
		step, _ := run(t, "import os\nresult = os.listdir('/')\n", DefaultLimits)
		failedWith(t, step, "runtime", "")
	})

	t.Run("no licence is refused", func(t *testing.T) {
		unlicensed := f.client(t, "http://code-runner:8080", "")
		_, _, err := unlicensed.Start(ctx, startMessage("result = 1", "", nil, DefaultLimits))
		if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "status 403") {
			t.Fatalf("err = %v, want ErrUnavailable with status 403", err)
		}
	})

	t.Run("a paused run is dropped after its idle time", func(t *testing.T) {
		limits := DefaultLimits
		limits.IdleMs = 500
		r, step, err := c.Start(ctx, startMessage(pauseScript, pauseStubs, []string{"f"}, limits))
		if err != nil || step.Type != "call" {
			t.Fatalf("start: %+v, %v", step, err)
		}
		time.Sleep(time.Second)
		_, err = r.Resume(ctx, Resume{Seq: 1, Outcome: Outcome{OK: true, Value: json.RawMessage("1")}})
		if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "status 404") {
			t.Fatalf("err = %v, want ErrUnavailable with status 404", err)
		}
	})

	t.Run("the published target holds the production keys", func(t *testing.T) {
		want, err := os.ReadFile(repoRoot + "/ee/code-runner/src/licence-keys.ts")
		if err != nil {
			t.Fatal(err)
		}
		for image, same := range map[string]bool{runtimeImage: true, testImage: false} {
			got, err := docker(nil, "run", "--rm", "--entrypoint", "cat", image, "/app/src/licence-keys.ts")
			if err != nil {
				t.Fatal(err)
			}
			if (got == strings.TrimSpace(string(want))) != same {
				t.Fatalf("%s: the keys equal the committed ones: %v, want %v", image, !same, same)
			}
		}
	})
}

// TestFreshWorkerLatency measures trivial runs, each in a fresh run host and Monty worker. The
// asserted series is spaced as an agent's calls are, seconds apart at most: 200 ms between runs.
// Back to back and eight at a time a run often waits for its host to start (about 100 ms in a
// container), so those series are only logged.
func TestFreshWorkerLatency(t *testing.T) {
	f := newFixture(t, "latency")
	// Sized by the README's rule for 8 workers: 8 × 128 MiB + 128 MiB, 8 × 24 + 40 tasks.
	f.runner(t, "latency", "code-runner", 8, "1152m", "232")
	c := f.client(t, "http://code-runner:8080", licenceKey(t))
	ctx := context.Background()
	once := func() time.Duration {
		t0 := time.Now()
		_, step, err := c.Start(ctx, startMessage("result = 1", "", nil, DefaultLimits))
		took := time.Since(t0)
		if err != nil || step.Type != "done" {
			t.Errorf("run: %+v, %v", step, err)
		}
		return took
	}
	for range 10 { // warm up the connection and the file cache
		once()
	}

	const n = 200
	spaced := make([]time.Duration, n)
	for i := range n {
		time.Sleep(200 * time.Millisecond)
		spaced[i] = once()
	}
	backToBack := make([]time.Duration, n)
	for i := range n {
		backToBack[i] = once()
	}
	parallel := make([]time.Duration, n)
	var wg sync.WaitGroup
	next := make(chan int, n)
	for i := range n {
		next <- i
	}
	close(next)
	for range 8 {
		wg.Go(func() {
			for i := range next {
				parallel[i] = once()
			}
		})
	}
	wg.Wait()

	p50 := percentile(spaced, 50)
	t.Logf("200 ms apart: p50 %s, p95 %s", p50, percentile(spaced, 95))
	t.Logf("back to back: p50 %s, p95 %s", percentile(backToBack, 50), percentile(backToBack, 95))
	t.Logf("8 in parallel: p50 %s, p95 %s", percentile(parallel, 50), percentile(parallel, 95))
	if p50 >= 50*time.Millisecond {
		t.Errorf("p50 of runs 200 ms apart = %s, want under 50 ms", p50)
	}
}

func percentile(ds []time.Duration, p int) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[(len(s)-1)*p/100].Round(10 * time.Microsecond)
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

// runner starts a hardened runner container on the internal network under alias, with workers
// workers and the given memory and process limits, and waits for its /healthz.
func (f *fixture) runner(t *testing.T, name, alias string, workers int, memory, pids string) runnerContainer {
	t.Helper()
	r := f.startRunner(t, name, alias, workers, memory, pids)
	f.awaitHealthy(t, r)
	return r
}

// startRunner starts the container without waiting for it.
func (f *fixture) startRunner(t *testing.T, name, alias string, workers int, memory, pids string) runnerContainer {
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
	args = append(args, "--memory", memory, "--pids-limit", pids, "--stop-timeout", "140",
		"--network", f.name, "--network-alias", alias,
		"-e", "CODE_RUNNER_TOKEN", "-e", "CODE_RUNNER_WORKERS="+strconv.Itoa(workers), testImage)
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
