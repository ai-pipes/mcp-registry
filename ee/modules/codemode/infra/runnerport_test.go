// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/infra/runner"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const portRunID = "00000000-0000-4000-8000-000000000001"

type fakeRunner struct {
	mu       sync.Mutex
	requests []string
	bodies   map[string]string
	resume   int // status of resume
	deleted  chan struct{}
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{resume: http.StatusOK, bodies: map[string]string{}, deleted: make(chan struct{}, 10)}
}

func (f *fakeRunner) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r == key {
			n++
		}
	}
	return n
}

func (f *fakeRunner) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	key := r.Method + " " + r.URL.Path
	f.mu.Lock()
	f.requests = append(f.requests, key)
	f.bodies[key] = string(body)
	resume := f.resume
	f.mu.Unlock()
	switch {
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		f.deleted <- struct{}{}
	case r.URL.Path == "/readyz":
		_, _ = io.WriteString(w, `{"busy":0,"workers":1}`)
	case r.URL.Path == "/v1/runs":
		_, _ = io.WriteString(w, `{"type":"call","seq":1,"function":"f","arguments":{"a":1},"line":7}`)
	default:
		if resume != http.StatusOK {
			w.WriteHeader(resume)
			_, _ = io.WriteString(w, `{"error":"conflict"}`)
			return
		}
		_, _ = io.WriteString(w, `{"type":"done","result":{"ok":true}}`)
	}
}

func clientFor(t *testing.T, url string) func() (*runner.Client, error) {
	return func() (*runner.Client, error) {
		c, err := runner.New(runner.Config{
			URLs:    []string{url},
			Token:   kernel.NewSecret("runner-token"),
			Licence: func() string { return "licence" },
			Logger:  slog.New(slog.DiscardHandler),
		})
		if err == nil {
			t.Cleanup(c.Close)
		}
		return c, err
	}
}

func TestRunnerPortStartCallResumeDone(t *testing.T) {
	f := newFakeRunner()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	port := NewRunnerPort(clientFor(t, srv.URL))
	snapshot := domain.DefaultLimits()
	snapshot.CPUMs, snapshot.MemoryBytes, snapshot.ResultBytes, snapshot.RunTimeoutMs = 2500, 96<<20, 7000, 45_000
	run, step, err := port.Start(context.Background(), app.StartRequest{
		RunID: portRunID, Script: "s", Stubs: "st", Functions: []string{"f"}, Limits: snapshot,
	})
	if err != nil {
		t.Fatal(err)
	}
	if step.Type != app.StepCall || step.Seq != 1 || step.Function != "f" || step.Line != 7 || string(step.Arguments["a"]) != "1" {
		t.Fatalf("%+v", step)
	}
	var sent runner.StartRun
	if err := json.Unmarshal([]byte(f.bodies["POST /v1/runs"]), &sent); err != nil {
		t.Fatal(err)
	}
	// The start carries the run's snapshot; the idle time is derived from its run timeout.
	want := runner.StartRun{
		Protocol: 1, RunID: portRunID, Script: "s", Stubs: "st", Functions: []string{"f"},
		Limits: runner.Limits{CPUMs: 2500, MemoryBytes: 96 << 20, IdleMs: 55_000, ResultBytes: 7000},
	}
	if sent.Protocol != want.Protocol || sent.RunID != want.RunID || sent.Script != "s" || sent.Stubs != "st" || sent.Limits != want.Limits {
		t.Fatalf("sent %+v", sent)
	}
	step, err = run.Resume(context.Background(), 1, app.Reply{OK: true, Value: json.RawMessage(`[1]`)})
	if err != nil {
		t.Fatal(err)
	}
	if step.Type != app.StepDone || string(step.Result) != `{"ok":true}` {
		t.Fatalf("%+v", step)
	}
	if !strings.Contains(f.bodies["POST /v1/runs/"+portRunID+"/resume"], `"value":[1]`) {
		t.Errorf("resume body %s", f.bodies["POST /v1/runs/"+portRunID+"/resume"])
	}
}

func TestRunnerPortResume409IsFinal(t *testing.T) {
	f := newFakeRunner()
	f.resume = http.StatusConflict
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	port := NewRunnerPort(clientFor(t, srv.URL))
	run, _, err := port.Start(context.Background(), app.StartRequest{RunID: portRunID, Script: "s", Functions: []string{"f"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = run.Resume(context.Background(), 1, app.Reply{Message: "boom"})
	if !errors.Is(err, app.ErrRunnerUnavailable) {
		t.Fatalf("got %v", err)
	}
	select { // the client cancels the run in the background
	case <-f.deleted:
	case <-time.After(5 * time.Second):
		t.Fatal("no DELETE")
	}
	if n := f.count("POST /v1/runs/" + portRunID + "/resume"); n != 1 {
		t.Fatalf("%d resumes", n)
	}
}

func TestRunnerPortCancelUsesItsOwnContext(t *testing.T) {
	f := newFakeRunner()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	port := NewRunnerPort(clientFor(t, srv.URL))
	run, _, err := port.Start(context.Background(), app.StartRequest{RunID: portRunID, Script: "s", Functions: []string{"f"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the caller's context is gone, the DELETE still goes out
	run.Cancel(ctx)
	if n := f.count("DELETE /v1/runs/" + portRunID); n != 1 {
		t.Fatalf("%d deletes", n)
	}
}

func TestRunnerPortFailedStep(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			return
		}
		_, _ = io.WriteString(w, `{"type":"failed","kind":"limit","message":"too slow","line":3,"limit":"cpu_time"}`)
	}))
	t.Cleanup(srv.Close)
	port := NewRunnerPort(clientFor(t, srv.URL))
	_, step, err := port.Start(context.Background(), app.StartRequest{RunID: portRunID, Script: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if step.Type != app.StepFailed || step.Kind != "limit" || step.Message != "too slow" || step.Line != 3 || step.Limit != "cpu_time" {
		t.Fatalf("%+v", step)
	}
}

func TestRunnerPortStartFailureWrapsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(srv.Close)
	port := NewRunnerPort(clientFor(t, srv.URL))
	_, _, err := port.Start(context.Background(), app.StartRequest{RunID: portRunID, Script: "s"})
	if !errors.Is(err, app.ErrRunnerUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestRunnerPortConstructionErrorIsRetried(t *testing.T) {
	f := newFakeRunner()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var calls atomic.Int32
	build := clientFor(t, srv.URL)
	port := NewRunnerPort(func() (*runner.Client, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("not ready")
		}
		return build()
	})
	req := app.StartRequest{RunID: portRunID, Script: "s", Functions: []string{"f"}}
	if _, _, err := port.Start(context.Background(), req); !errors.Is(err, app.ErrRunnerUnavailable) {
		t.Fatalf("first: %v", err)
	}
	if _, _, err := port.Start(context.Background(), req); err != nil {
		t.Fatalf("second: %v", err)
	}
	if _, _, err := port.Start(context.Background(), req); err != nil {
		t.Fatalf("third: %v", err)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("constructor called %d times, want 2 (a client once built is kept)", n)
	}
}

func TestRunnerPortConcurrentStartsBuildOneClient(t *testing.T) {
	f := newFakeRunner()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var calls atomic.Int32
	build := clientFor(t, srv.URL)
	port := NewRunnerPort(func() (*runner.Client, error) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return build()
	})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
			if _, _, err := port.Start(context.Background(), app.StartRequest{RunID: id, Script: "s", Functions: []string{"f"}}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Errorf("constructor called %d times", n)
	}
}

func TestRunnerPortLimitsOfTheDefaultsAreTheDefaultLimits(t *testing.T) {
	if got := portLimits(domain.DefaultLimits()); got != runner.DefaultLimits {
		t.Fatalf("%+v != %+v", got, runner.DefaultLimits)
	}
	// The longest run's idle time is the runner's ceiling, not past it.
	l := domain.DefaultLimits()
	l.RunTimeoutMs = 600_000
	if got := portLimits(l); got.IdleMs != 600_000 {
		t.Fatalf("idle %d", got.IdleMs)
	}
}
