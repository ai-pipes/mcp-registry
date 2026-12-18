// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestScalingAcrossRunners runs several runners behind one DNS name, as a headless service gives
// them (design section 8): runs are spread evenly by one client and by two independent ones (two
// gateway replicas sharing nothing), a runner added is used without a new client, a runner that
// drains finishes its runs and exits 0, and runners that are all full refuse.
func TestScalingAcrossRunners(t *testing.T) {
	f := newFixture(t, "scaling")
	key := licenceKey(t)
	ctx := context.Background()
	const url = "http://code-runner:8080"

	// 32 workers each: 20 runs fit without a 429. The limits are sized for the at most 30 trivial
	// paused runs a runner holds here, each a run host and a Monty worker (about 50 MiB and 10
	// tasks), not by the README's rule for 32 workers; with 1 GiB the OOM killer takes hosts at 20.
	runners := make([]runnerContainer, 3)
	for i := range runners {
		runners[i] = f.startRunner(t, fmt.Sprintf("r%d", i+1), "code-runner", 32, "2g", "512")
	}
	for _, r := range runners {
		f.awaitHealthy(t, r)
	}
	if addrs, err := f.lookup("code-runner"); err != nil || len(addrs) != 3 {
		t.Fatalf("code-runner resolves to %v (%v), want three addresses", addrs, err)
	}

	pause := func(c *Client) (*Run, error) {
		r, step, err := c.Start(ctx, startMessage(pauseScript, pauseStubs, []string{"f"}, DefaultLimits))
		if err == nil && step.Type != "call" {
			err = fmt.Errorf("first step %+v, want a call", step)
		}
		return r, err
	}
	pauseN := func(t *testing.T, c *Client, n int) []*Run {
		t.Helper()
		runs := make([]*Run, 0, n)
		for range n {
			r, err := pause(c)
			if err != nil {
				t.Fatal(err)
			}
			runs = append(runs, r)
		}
		return runs
	}
	evenly := func(t *testing.T, rs []runnerContainer, want int) {
		t.Helper()
		var got []int
		for _, r := range rs {
			got = append(got, f.busy(t, r))
		}
		t.Logf("workers busy per runner: %v", got)
		for i, b := range got {
			if b < want-3 || b > want+3 {
				t.Errorf("%s has %d busy workers, want %d ± 3", rs[i].name, b, want)
			}
		}
	}

	// a lives through the whole test: it is never made again.
	a := f.client(t, url, key)

	if !t.Run("one client spreads 60 runs evenly", func(t *testing.T) {
		runs := pauseN(t, a, 60)
		evenly(t, runners, 20)
		for _, r := range runs {
			if err := r.Cancel(ctx); err != nil {
				t.Fatal(err)
			}
		}
		awaitBusy(t, f, runners, 0)
	}) {
		t.FailNow()
	}

	var held []*Run // paused runs of the two replicas, kept for the drain
	if !t.Run("two independent clients spread 30 runs each evenly", func(t *testing.T) {
		b, c := f.client(t, url, key), f.client(t, url, key)
		var mu sync.Mutex
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for _, cl := range []*Client{b, c} {
			wg.Go(func() {
				for range 30 {
					r, err := pause(cl)
					if err != nil {
						errs <- err
						return
					}
					mu.Lock()
					held = append(held, r)
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
		evenly(t, runners, 20)
	}) {
		t.FailNow()
	}

	if !t.Run("a runner added gets runs within 3 s, with the same client", func(t *testing.T) {
		t0 := time.Now()
		r4 := f.startRunner(t, "r4", "code-runner", 32, "2g", "512")
		f.awaitHealthy(t, r4)
		healthy := time.Now()
		for {
			r, err := pause(a)
			if err != nil {
				t.Fatal(err)
			}
			held = append(held, r)
			if on(r, r4) {
				break
			}
			if time.Since(healthy) > 3*time.Second {
				t.Fatalf("no run reached the new runner within 3 s of its health")
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("the new runner got its first run %s after it was healthy (%s after docker run)",
			time.Since(healthy).Round(time.Millisecond), time.Since(t0).Round(time.Millisecond))
		if n := f.busy(t, r4); n < 1 {
			t.Fatalf("%s has %d busy workers", r4.name, n)
		}
	}) {
		t.FailNow()
	}

	t.Run("a runner that drains finishes its paused runs and exits 0", func(t *testing.T) {
		r1 := runners[0]
		var mine []*Run
		for _, r := range held {
			if on(r, r1) {
				mine = append(mine, r)
			}
		}
		if len(mine) == 0 {
			t.Fatalf("%s holds none of the paused runs", r1.name)
		}
		if _, err := docker(nil, "kill", "--signal", "TERM", r1.name); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for f.get(t, r1.ip, "/readyz") != http.StatusServiceUnavailable {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not start draining", r1.name)
			}
			time.Sleep(50 * time.Millisecond)
		}

		// New runs go to the others; the draining runner answers 429 to any it is offered.
		for range 10 {
			r, err := pause(a)
			if err != nil {
				t.Fatal(err)
			}
			if on(r, r1) {
				t.Fatalf("a new run went to the draining runner %s", r1.name)
			}
			if err := r.Cancel(ctx); err != nil {
				t.Fatal(err)
			}
		}

		for _, r := range mine {
			step, err := r.Resume(ctx, Resume{Seq: 1, Outcome: Outcome{OK: true, Value: json.RawMessage("7")}})
			if err != nil || step.Type != "done" || string(step.Result) != "7" {
				t.Fatalf("resume on the draining runner: %+v, %v", step, err)
			}
		}
		wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(wctx, "docker", "wait", r1.name).Output() //nolint:gosec // G204: a container this test named
		if err != nil {
			t.Fatalf("docker wait %s: %v", r1.name, err)
		}
		if code := strings.TrimSpace(string(out)); code != "0" {
			t.Fatalf("%s exited with %s, want 0", r1.name, code)
		}
		t.Logf("%s finished %d paused runs and exited 0", r1.name, len(mine))
	})

	t.Run("runners that are all full refuse", func(t *testing.T) {
		const one = "code-runner-one"
		small := make([]runnerContainer, 3)
		for i := range small {
			small[i] = f.startRunner(t, fmt.Sprintf("one%d", i+1), one, 1, "256m", "128")
		}
		for _, r := range small {
			f.awaitHealthy(t, r)
		}
		d := f.client(t, "http://"+one+":8080", key)
		seen := map[string]bool{}
		for range 3 {
			r, err := pause(d)
			if err != nil {
				t.Fatal(err)
			}
			seen[r.e.label] = true
		}
		if len(seen) != 3 {
			t.Fatalf("three runs went to %d runners, want 3", len(seen))
		}
		_, _, err := d.Start(ctx, startMessage("result = 1", "", nil, DefaultLimits))
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})
}

// on reports whether run is held by the runner r.
func on(run *Run, r runnerContainer) bool {
	return strings.HasPrefix(run.e.label, "http://"+r.ip+":")
}

// awaitBusy waits until every runner of rs has want busy workers.
func awaitBusy(t *testing.T, f *fixture, rs []runnerContainer, want int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		done := true
		for _, r := range rs {
			if f.busy(t, r) != want {
				done = false
			}
		}
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the runners did not reach %d busy workers", want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
