// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

// The metrics and drain groups of the conformance suite. Each has a runner of its own: the
// counters of the one must start at zero, and the others stop their runner.

import (
	"bytes"
	"context"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// metricsText is the runner's /metrics.
func (c *conformance) metricsText(t *testing.T) string {
	t.Helper()
	a := c.send(t, http.MethodGet, "/metrics", nil, noToken())
	if a.status != 200 {
		t.Fatalf("/metrics = %d", a.status)
	}
	return a.body
}

// TestConformanceMetrics runs a known series of starts and reads the counters back.
func TestConformanceMetrics(t *testing.T) {
	c := newConformance(t, "metrics")
	validStart := startBody(t, scriptRun{script: "result = 1"}.message())

	// One run left idle until it expires, then two paused to fill the runner, a start refused for
	// want of a worker, a start refused for want of a licence, and the two cancelled.
	l := DefaultLimits
	l.IdleMs = 300
	_, a := c.start(t, scriptRun{script: pauseScript, stubs: pauseStubs, functions: []string{"f"}, limits: &l})
	a.step(t)
	c.awaitIdle(t)
	ids := []string{c.pause(t), c.pause(t)}
	c.send(t, http.MethodPost, "/v1/runs", validStart).wantError(t, 429, "no free worker")
	c.send(t, http.MethodPost, "/v1/runs", validStart, noLicence()).wantError(t, 403, "licence: missing")
	c.cancelAll(t, ids...)

	text := c.metricsText(t)
	t.Run("the series", func(t *testing.T) {
		for _, line := range []string{
			`code_runner_runs_refused_total{reason="licence"} 1`,
			`code_runner_runs_refused_total{reason="busy"} 1`,
			`code_runner_runs_started_total 3`,
			`code_runner_run_duration_seconds_count{kind="expired"} 1`,
			`code_runner_run_duration_seconds_count{kind="cancelled"} 2`,
			`code_runner_workers_busy 0`,
			`code_runner_workers_total 2`,
			// Buckets are cumulative: the run that expired (after at least 300 ms) is in none up to
			// 0.1 s and in every one from 5 s (with slack for a slow host); no run was done.
			`code_runner_run_duration_seconds_bucket{kind="expired",le="0.1"} 0`,
			`code_runner_run_duration_seconds_bucket{kind="expired",le="5"} 1`,
			`code_runner_run_duration_seconds_bucket{kind="expired",le="130"} 1`,
			`code_runner_run_duration_seconds_bucket{kind="expired",le="+Inf"} 1`,
			`code_runner_run_duration_seconds_bucket{kind="done",le="130"} 0`,
		} {
			if !regexp.MustCompile("(?m)^" + regexp.QuoteMeta(line) + "$").MatchString(text) {
				t.Errorf("no line %q in\n%s", line, text)
			}
		}
	})
	t.Run("every kind and bucket", func(t *testing.T) {
		kinds := []string{"done", "syntax", "type", "runtime", "tool", "limit", "cancelled", "expired"}
		les := []string{"0.01", "0.05", "0.1", "0.5", "1", "5", "10", "30", "60", "130", "+Inf"}
		for _, k := range kinds {
			for _, le := range les {
				if !strings.Contains(text, `code_runner_run_duration_seconds_bucket{kind="`+k+`",le="`+le+`"} `) {
					t.Errorf("no bucket kind=%s le=%s", k, le)
				}
			}
			for _, suffix := range []string{"_sum", "_count"} {
				if !strings.Contains(text, `code_runner_run_duration_seconds`+suffix+`{kind="`+k+`"} `) {
					t.Errorf("no %s of kind=%s", suffix, k)
				}
			}
		}
	})
	t.Run("a TYPE line for every name", func(t *testing.T) {
		for _, name := range []string{
			"code_runner_workers_busy", "code_runner_workers_total", "code_runner_runs_started_total",
			"code_runner_runs_refused_total", "code_runner_run_duration_seconds",
		} {
			if !strings.Contains(text, "# TYPE "+name+" ") {
				t.Errorf("no # TYPE line for %s", name)
			}
		}
	})
}

// term sends SIGTERM to the runner.
func term(t *testing.T, r runnerContainer) {
	t.Helper()
	if _, err := docker(nil, "kill", "--signal", "TERM", r.name); err != nil {
		t.Fatal(err)
	}
}

// waitExit waits for the container to stop and returns its exit code.
func waitExit(t *testing.T, r runnerContainer, within time.Duration) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), within)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "wait", r.name).Output() //nolint:gosec // G204: a container this test named
	if err != nil {
		t.Fatalf("docker wait %s: %v", r.name, err)
	}
	return strings.TrimSpace(string(out))
}

// TestConformanceDrain stops a runner holding a paused run: it refuses new runs, finishes the one
// it has and exits 0.
func TestConformanceDrain(t *testing.T) {
	c := newConformance(t, "drain")
	id := c.pause(t)
	term(t, c.r)

	deadline := time.Now().Add(10 * time.Second)
	for {
		a := c.send(t, http.MethodGet, "/readyz", nil, noToken())
		if a.status == http.StatusServiceUnavailable {
			a.wantError(t, 503, "the runner is stopping")
			if got := a.header.Get(loadHeader); got != "2/2" {
				t.Fatalf("%s = %q, want 2/2", loadHeader, got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("/readyz did not turn 503")
		}
		time.Sleep(50 * time.Millisecond)
	}
	a := c.send(t, http.MethodPost, "/v1/runs", startBody(t, scriptRun{script: "result = 1"}.message()))
	a.wantError(t, 429, "the runner is stopping")
	if got := a.header.Get(loadHeader); got != "2/2" {
		t.Fatalf("%s = %q, want 2/2", loadHeader, got)
	}
	if s := c.resume(t, id, 1, "1").step(t); s.Type != "done" {
		t.Fatalf("resume on the draining runner: %+v", s)
	}
	if code := waitExit(t, c.r, 30*time.Second); code != "0" {
		t.Fatalf("exit code %s, want 0", code)
	}
}

// TestConformanceDrainTwice sends two SIGTERMs to a runner whose script does not end: the second
// stops it at once, with a failure. "At once" is timed by the Docker daemon, from its kill event of
// the second signal to the container's die event: timed here, around the docker CLI, it took in
// the CLI's own latency, over 2 s on a loaded machine while the runner had exited 0.7 s after the
// signal.
func TestConformanceDrainTwice(t *testing.T) {
	c := newConformance(t, "twice")
	body := startBody(t, scriptRun{script: "while True:\n    pass"}.message())
	go func() { // the start does not answer until the runner dies
		req, err := http.NewRequest(http.MethodPost, "http://"+c.r.ip+":8080/v1/runs", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+intToken)
		req.Header.Set(licenceHeader, c.key)
		if resp, err := c.f.http.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for c.f.busy(t, c.r) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the script did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	since := time.Now().Add(-time.Second) // the daemon's clock may lag this one a little
	term(t, c.r)
	time.Sleep(300 * time.Millisecond)
	t0 := time.Now()
	term(t, c.r)
	code := waitExit(t, c.r, 10*time.Second)
	seen := time.Since(t0)
	took := stopTime(t, c.r, since)
	t.Logf("exit code %s, %s after the second SIGTERM (%s as the test saw it)", code, took.Round(time.Millisecond), seen.Round(time.Millisecond))
	if code == "0" || took >= 2*time.Second {
		t.Fatalf("exit code %s after %s, want nonzero within 2 s", code, took)
	}
}

// stopTime is how long the container took from its last signal to its exit, both as the Docker
// daemon recorded them (its kill and die events since the given time).
func stopTime(t *testing.T, r runnerContainer, since time.Time) time.Duration {
	t.Helper()
	out, err := docker(nil, "events", "--since", strconv.FormatInt(since.Unix(), 10),
		"--until", strconv.FormatInt(time.Now().Add(time.Second).Unix(), 10),
		"--filter", "container="+r.name, "--filter", "event=kill", "--filter", "event=die",
		"--format", "{{.Action}} {{.TimeNano}}")
	if err != nil {
		t.Fatal(err)
	}
	var kill, die int64
	for _, line := range strings.Split(out, "\n") {
		action, at, _ := strings.Cut(line, " ")
		n, err := strconv.ParseInt(at, 10, 64)
		if err != nil {
			continue
		}
		switch action {
		case "kill":
			if die == 0 {
				kill = n
			}
		case "die":
			die = n
		}
	}
	if kill == 0 || die == 0 {
		t.Fatalf("no kill and die events of %s: %q", r.name, out)
	}
	return time.Duration(die - kill)
}
