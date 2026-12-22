// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

// Integration tests of one runner container: probes of its limits and its latency. The harness
// (images, networks, the relay and the runners) is in fixture_int_test.go.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestContainerProbes runs scripts that try to break out of their limits against one hardened
// runner of four workers in 256 MiB of memory.
func TestContainerProbes(t *testing.T) {
	f := newFixture(t, "probes")
	// Tasks by the README's rule for 4 workers (4 × 20 + 30). Memory is far below its 640 MiB on purpose: four bombs must exhaust it.
	r := f.runner(t, "probe", "code-runner", 4, "256m", "110")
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

	// The published target carries the issuer's keys, the test target the test pair's: a key signed
	// with the test pair is taken by the one and refused by the other.
	t.Run("the published target holds the production keys", func(t *testing.T) {
		prod := f.runnerOf(t, runtimeImage, "prod", "code-runner-prod", 1, "256m", "128")
		pc := f.client(t, "http://code-runner-prod:8080", licenceKey(t))
		_, _, err := pc.Start(ctx, startMessage("result = 1", "", nil, DefaultLimits))
		if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "status 403") {
			t.Fatalf("%s: err = %v, want ErrUnavailable with status 403", prod.name, err)
		}
		// The client's error holds the status only; the text is read raw: the key is invalid here.
		(&conformance{f: f, r: prod, key: licenceKey(t)}).send(t, http.MethodPost, "/v1/runs",
			startBody(t, scriptRun{script: "result = 1"}.message())).wantError(t, 403, "licence: invalid")
		step, _ := run(t, "result = 1", DefaultLimits)
		if step.Type != "done" || string(step.Result) != "1" {
			t.Fatalf("the test target: step = %+v, want done 1", step)
		}
	})
}

// TestFreshWorkerLatency measures trivial runs, each in a fresh run host and Monty worker. The
// asserted series is spaced as an agent's calls are, seconds apart at most: 200 ms between runs.
// Back to back and eight at a time a run often waits for its host to start (about 100 ms in a
// container), so those series are only logged.
func TestFreshWorkerLatency(t *testing.T) {
	f := newFixture(t, "latency")
	// Sized by the README's rule for 8 workers: 8 × 176 MiB + 128 MiB, 8 × 20 + 30 tasks.
	f.runner(t, "latency", "code-runner", 8, "1536m", "190")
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

// TestStartsBeyondTheWorkers keeps twice as many runs going as a runner of 8 workers takes, each
// three tool calls answered at once, for 20 s: the runner refuses what it cannot take (429),
// crashes no run and leaves no zombie process. A host's threads once grew with the CPU count
// (Tokio's worker per CPU), and under this churn the README's tasks limit stopped Monty workers
// ("The script's process stopped."). And a Monty worker whose host exited first went to PID 1,
// the runner itself, which never reaped it: about one run in twenty left a zombie, each holding
// a task of the pids limit until none was left.
func TestStartsBeyondTheWorkers(t *testing.T) {
	f := newFixture(t, "churn")
	// Sized by the README's rule for 8 workers: 8 × 176 MiB + 128 MiB, 8 × 20 + 30 tasks.
	r := f.runner(t, "churn", "code-runner", 8, "1536m", "190")
	c := f.client(t, "http://code-runner:8080", licenceKey(t))
	const script = "a = f(n=1)\nb = f(n=2)\nc = f(n=3)\nresult = a + b + c\n"
	const stubs = "def f(n: int) -> int: ...\n"
	until := time.Now().Add(20 * time.Second)
	var done, refused atomic.Int64
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for time.Now().Before(until) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				run, step, err := c.Start(ctx, startMessage(script, stubs, []string{"f"}, DefaultLimits))
				for err == nil && step.Type == "call" {
					step, err = run.Resume(ctx, Resume{Seq: step.Seq, Outcome: Outcome{OK: true, Value: json.RawMessage(strconv.FormatInt(step.Seq, 10))}})
				}
				cancel()
				switch {
				case errors.Is(err, ErrUnavailable) && strings.HasSuffix(err.Error(), "no runner took the run"):
					refused.Add(1)
					time.Sleep(20 * time.Millisecond)
				case err != nil || step.Type != "done" || string(step.Result) != "6":
					t.Errorf("run: %+v, %v", step, err)
					return
				default:
					done.Add(1)
				}
			}
		})
	}
	wg.Wait()
	t.Logf("%d runs done, %d starts refused", done.Load(), refused.Load())
	if done.Load() == 0 {
		t.Fatal("no run was done")
	}
	// Every run has ended; its host and Monty worker are gone within a second or two.
	deadline := time.Now().Add(5 * time.Second)
	for {
		z, err := zombies(r)
		if err != nil {
			t.Fatal(err)
		}
		if z == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d zombie processes in the runner's container after the runs ended", z)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// zombies counts the zombie processes of the runner's container, as the host sees them: the image
// has no ps, and none is needed.
func zombies(r runnerContainer) (int, error) {
	out, err := docker(nil, "top", r.name, "-eo", "pid,stat")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, line := range strings.Split(out, "\n")[1:] {
		if fields := strings.Fields(line); len(fields) == 2 && strings.Contains(fields[1], "Z") {
			n++
		}
	}
	return n, nil
}

func percentile(ds []time.Duration, p int) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[(len(s)-1)*p/100].Round(10 * time.Microsecond)
}
