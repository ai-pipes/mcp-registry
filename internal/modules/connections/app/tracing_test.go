package app_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
)

// tracedResolve resolves alice's gitea credential under a root span and returns the ended spans.
func (h *harness) tracedResolve() ([]tracetest.Span, app.CredentialResult, error) {
	r := tracetest.New()
	h.d.Tracer = r
	c, root := r.StartRoot(ctx, "root", kernel.SpanServer, kernel.TraceContext{})
	res, err := h.resolveVia(c, h.d, app.ResolveQuery{UserID: "alice", Server: "gitea"})
	spans := r.Spans()
	root.End()
	return spans, res, err
}

func spansNamed(spans []tracetest.Span, name string) []tracetest.Span {
	var out []tracetest.Span
	for _, s := range spans {
		if s.Name == name {
			out = append(out, s)
		}
	}
	return out
}

func TestAValidTokenOpensNoRenewalSpan(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(3_600_000)), "R1", "alice")
	spans, r, err := h.tracedResolve()
	wantOK(t, r, err, "A1")
	if len(spans) != 0 {
		t.Fatalf("spans %+v", spans)
	}
}

func TestRenewalSpans(t *testing.T) {
	answer := func(s app.TokenSet, err error) func(*harness) {
		return func(h *harness) {
			h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) { return s, err }
		}
	}
	for name, tc := range map[string]struct {
		setup   func(*harness)
		renewal string // error.type of credentials.renewal
		refresh string // error.type of oauth.refresh
		noAsk   bool   // the provider is not asked
	}{
		"renewed":          {setup: func(*harness) {}},
		"grant refused":    {setup: answer(app.TokenSet{}, &app.TokenEndpointError{Status: 400, Code: "invalid_grant"}), renewal: "expired", refresh: "http_400"},
		"provider failing": {setup: answer(app.TokenSet{}, fmt.Errorf("wrapped: %w", &app.TokenEndpointError{Status: 503, Code: "secret-code"})), renewal: "unavailable", refresh: "http_503"},
		"no answer":        {setup: answer(app.TokenSet{}, errors.New("secret-text")), renewal: "unavailable", refresh: "no_answer"},
		"no access token":  {setup: answer(app.TokenSet{}, nil), renewal: "unavailable", refresh: "no_answer"},
		"panic": {setup: func(h *harness) {
			h.oauth.refreshFn = func(context.Context, string) (app.TokenSet, error) { panic("secret-text") }
		}, renewal: "errors.errorString", refresh: "no_answer"},
		"token no key opens": {setup: func(h *harness) { h.box.failOpenOf("R1") }, renewal: "unavailable", noAsk: true},
		"store failure":      {setup: func(h *harness) { h.store.failLock = errors.New("secret-text") }, renewal: "errors.errorString", noAsk: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.seedOAuth(tp(at(-1000)), "R1", "alice")
			tc.setup(h)
			spans, _, _ := h.tracedResolve()

			renewals := spansNamed(spans, "credentials.renewal")
			if len(renewals) != 1 {
				t.Fatalf("spans %+v", spans)
			}
			rn := renewals[0]
			if rn.ErrorType != tc.renewal || rn.Kind != kernel.SpanInternal || !maps.Equal(rn.Attrs, map[string]any{"mcp_registry.shared": false}) {
				t.Errorf("renewal %+v, want error.type %q", rn, tc.renewal)
			}
			asked := spansNamed(spans, "oauth.refresh")
			if tc.noAsk {
				if len(asked) != 0 {
					t.Fatalf("the provider was not asked, yet %+v", asked)
				}
			} else if len(asked) != 1 || asked[0].ErrorType != tc.refresh || asked[0].Kind != kernel.SpanClient ||
				asked[0].ParentID != rn.SpanID || len(asked[0].Attrs) != 0 {
				t.Errorf("oauth.refresh %+v, want error.type %q under %s", asked, tc.refresh, rn.SpanID)
			}
			if all := fmt.Sprintf("%+v", spans); strings.Contains(all, "secret-") || strings.Contains(all, "alice") || strings.Contains(all, "invalid_grant") {
				t.Errorf("a private value in %s", all)
			}
		})
	}
}

// gatedRenewal is an expired connection of alice whose provider waits for the returned gate.
func gatedRenewal(t *testing.T) (h *harness, r *tracetest.Recorder, gate chan struct{}) {
	t.Helper()
	h = newHarness(t)
	h.v.setStrict(false) // calls overlap on purpose
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	gate = make(chan struct{})
	h.oauth.gate, h.oauth.entered = gate, make(chan string, 2)
	r = tracetest.New()
	h.d.Tracer = r
	return h, r, gate
}

// resolveInTrace resolves in the background in a trace of its own.
func (h *harness) resolveInTrace(parent context.Context, r *tracetest.Recorder) (traceID string, done chan error) {
	c, root := r.StartRoot(parent, "root", kernel.SpanServer, kernel.TraceContext{})
	done = make(chan error, 1)
	go func() {
		defer root.End()
		_, err := h.resolveVia(c, h.d, app.ResolveQuery{UserID: "alice", Server: "gitea"})
		done <- err
	}()
	return root.Context().TraceID(), done
}

func (h *harness) waitForJoined(n int) {
	h.t.Helper()
	k := "alice\x00gitea\x00" + h.fingerprintOf(h.gitea())
	for deadline := time.Now().Add(10 * time.Second); h.d.Flights.Joined(k) != n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("%d callers wait, want %d", h.d.Flights.Joined(k), n)
		}
	}
}

func TestSharedRenewalIsVisibleToEveryCaller(t *testing.T) {
	h, r, gate := gatedRenewal(t)
	first, done1 := h.resolveInTrace(ctx, r)
	<-h.oauth.entered
	second, done2 := h.resolveInTrace(ctx, r)
	h.waitForJoined(2)
	close(gate)
	for _, done := range []chan error{done1, done2} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	spans := r.Spans()
	asked := spansNamed(spans, "oauth.refresh")
	if len(asked) != 1 || asked[0].TraceID != first {
		t.Fatalf("oauth.refresh %+v, want one in the first caller's trace %s", asked, first)
	}
	shared := map[string]any{}
	for _, s := range spansNamed(spans, "credentials.renewal") {
		shared[s.TraceID] = s.Attrs["mcp_registry.shared"]
	}
	if !maps.Equal(shared, map[string]any{first: false, second: true}) {
		t.Fatalf("shared by trace %v, want %s false and %s true", shared, first, second)
	}
}

func TestACallerThatLeftDoesNotSayWhoseRenewalItWas(t *testing.T) {
	h, r, gate := gatedRenewal(t)
	_, done1 := h.resolveInTrace(ctx, r)
	<-h.oauth.entered
	leaving, leave := context.WithCancel(ctx)
	left, done2 := h.resolveInTrace(leaving, r)
	h.waitForJoined(2)
	leave()
	if err := <-done2; !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v", err)
	}
	got := spansNamed(r.Spans(), "credentials.renewal")
	if len(got) != 1 || got[0].TraceID != left || got[0].ErrorType == "" || len(got[0].Attrs) != 0 {
		t.Fatalf("renewal spans %+v, want the ended one of %s without attributes", got, left)
	}
	close(gate)
	if err := <-done1; err != nil {
		t.Fatal(err)
	}
}

// The catalog's synchronisation resolves without a span around it: nothing is opened.
func TestARenewalOutsideATraceOpensNoSpan(t *testing.T) {
	h := newHarness(t)
	h.seedOAuth(tp(at(-1000)), "R1", "alice")
	r := tracetest.New()
	h.d.Tracer = r
	res, err := h.resolve("alice", "gitea")
	wantOK(t, res, err, "A-new")
	if got := r.Spans(); len(got) != 0 {
		t.Fatalf("spans %+v", got)
	}
}
