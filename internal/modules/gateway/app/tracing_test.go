package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// traced gives the harness a recorder and runs fn under a root span, as the MCP span is around a use
// case. It returns the spans ended by the time fn returned.
func traced(h *harness, fn func(ctx context.Context)) []tracetest.Span {
	r := tracetest.New()
	h.d.Tracer = r
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})
	fn(ctx)
	spans := r.Spans()
	root.End()
	return spans
}

func (h *harness) tracedCall(t *testing.T, ref string) []tracetest.Span {
	t.Helper()
	return traced(h, func(ctx context.Context) {
		if _, err := h.call(ctx, ref, `{"title":"secret-argument"}`); err != nil {
			t.Fatal(err)
		}
	})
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

func oneSpan(t *testing.T, spans []tracetest.Span, name string) tracetest.Span {
	t.Helper()
	got := spansNamed(spans, name)
	if len(got) != 1 {
		t.Fatalf("%d spans %q in %+v", len(got), name, spans)
	}
	return got[0]
}

func wantSpan(t *testing.T, s tracetest.Span, errorType string, attrs map[string]any) {
	t.Helper()
	if s.ErrorType != errorType || !maps.Equal(s.Attrs, attrs) || s.Kind != kernel.SpanInternal {
		t.Fatalf("span %+v\nwant error.type %q, attributes %v", s, errorType, attrs)
	}
}

// callAttrs are the attributes of a call that found gitea.create_issue.
func callAttrs(outcome domain.CallOutcome) map[string]any {
	return map[string]any{"mcp_registry.server": "gitea", "mcp_registry.tool": "create_issue", "mcp_registry.outcome": string(outcome)}
}

func TestCallToolSpanAndItsChildren(t *testing.T) {
	for name, limit := range map[string]*int{"no daily limit": nil, "a daily limit": ip(5)} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			h.cat.servers["gitea"].DailyLimit = limit
			var upstreamSpan kernel.TraceContext
			h.up.steps = []upstreamStep{{result: json.RawMessage(`{"content":[]}`), wait: func(ctx context.Context) error {
				upstreamSpan, _ = kernel.TraceContextOf(ctx)
				return nil
			}}}
			spans := h.tracedCall(t, "gitea.create_issue")
			call := oneSpan(t, spans, "call_tool")
			wantSpan(t, call, "", callAttrs(domain.OutcomeOK))

			want := []string{"call_tool.validate", "call_tool.credentials"}
			if limit != nil {
				want = append(want, "call_tool.quota")
			}
			var got []string
			for _, s := range spans {
				if s.ParentID == call.SpanID {
					got = append(got, s.Name)
				}
			}
			if !slices.Equal(got, want) || len(spans) != len(want)+1 {
				t.Fatalf("children %v, want %v", got, want)
			}
			wantSpan(t, spans[0], "", map[string]any{})
			wantSpan(t, spans[1], "", map[string]any{"mcp_registry.forced": false})
			if upstreamSpan.SpanID() != call.SpanID {
				t.Errorf("the upstream call ran under %q, want call_tool", upstreamSpan.SpanID())
			}
			if h.log.span.SpanID() != call.SpanID {
				t.Errorf("the log row was written under %q, want call_tool", h.log.span.SpanID())
			}
		})
	}
}

func TestCallToolSpanNamesNothingTheCatalogDoesNotKnow(t *testing.T) {
	refs := map[string]func(*harness){
		"secret-name.x": func(*harness) {},
		"no ref at all": func(*harness) {},
		// the tool is found, its server is not any more
		"gitea.create_issue": func(h *harness) { delete(h.cat.servers, "gitea") },
	}
	for ref, setup := range refs {
		h := newHarness()
		setup(h)
		spans := h.tracedCall(t, ref)
		if len(spans) != 1 {
			t.Fatalf("%s: spans %+v", ref, spans)
		}
		wantSpan(t, spans[0], "denied:not_found", map[string]any{"mcp_registry.outcome": "denied:not_found"})
	}
}

func TestCallToolSpanFailsWithTheOutcome(t *testing.T) {
	step := func(kind kernel.UpstreamErrorKind) func(*harness) {
		return func(h *harness) { h.up.steps = []upstreamStep{{err: kernel.NewUpstreamError(kind)}} }
	}
	denied := func(f connections.CredentialFailure) func(*harness) {
		return func(h *harness) {
			h.cat.servers["gitea"].Auth = oauthAuth
			h.creds.results = []connections.CredentialResult{{Failure: f}}
		}
	}
	for name, tc := range map[string]struct {
		setup   func(*harness)
		outcome domain.CallOutcome
		fails   bool
		// child is the step that failed, with childError.
		child, childError string
	}{
		"ok":             {func(*harness) {}, domain.OutcomeOK, false, "", ""},
		"isError":        {func(h *harness) { h.up.steps = []upstreamStep{okResult(`{"content":[],"isError":true}`)} }, domain.OutcomeUpstreamError, true, "", ""},
		"timeout":        {step(kernel.UpstreamTimeout), domain.OutcomeTimeout, true, "", ""},
		"transport":      {step(kernel.UpstreamTransport), domain.OutcomeTransportError, true, "", ""},
		"input required": {func(h *harness) { h.up.steps = []upstreamStep{modernStep(elicit)} }, domain.OutcomeInputRequired, false, "", ""},
		"task":           {func(h *harness) { h.up.steps = []upstreamStep{modernStep(created)} }, domain.OutcomeTask, false, "", ""},
		"arguments": {
			func(h *harness) { h.val.bad = &app.ArgsCheck{Path: "/secret-path", Message: "secret-message"} },
			domain.OutcomeDeniedInvalidArgs, true, "call_tool.validate", "invalid_arguments",
		},
		"calls in flight": {func(h *harness) { h.d.Concurrency = &fakeLimiter{limit: 1, refuse: true} }, domain.OutcomeDeniedQuota, true, "", ""},
		"daily limit":     {func(h *harness) { h.cat.servers["gitea"].DailyLimit = ip(0) }, domain.OutcomeDeniedQuota, true, "call_tool.quota", "denied:quota"},
		"not connected":   {denied(connections.FailureNeedsConnection), domain.OutcomeDeniedNeedsConnection, true, "call_tool.credentials", "denied:needs_connection"},
		"expired":         {denied(connections.FailureExpired), domain.OutcomeDeniedExpired, true, "call_tool.credentials", "denied:expired"},
		"unavailable":     {denied(connections.FailureUnavailable), domain.OutcomeTransportError, true, "call_tool.credentials", "transport_error"},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := inputHarness()
			tc.setup(h)
			spans := traced(h, func(ctx context.Context) {
				if _, err := app.CallTool(ctx, h.d, app.CallToolCommand{
					Principal: h.alice, Ref: "gitea.create_issue", ClientCapabilities: taskCaps(),
				}); err != nil {
					t.Fatal(err)
				}
			})
			wantError := ""
			if tc.fails {
				wantError = string(tc.outcome)
			}
			wantSpan(t, oneSpan(t, spans, "call_tool"), wantError, callAttrs(tc.outcome))
			for _, s := range spans {
				want := ""
				if s.Name == tc.child {
					want = tc.childError
				}
				if s.Name != "call_tool" && s.ErrorType != want {
					t.Errorf("%s failed with %q, want %q", s.Name, s.ErrorType, want)
				}
			}
			if tc.child != "" {
				oneSpan(t, spans, tc.child)
			}
			if all := fmt.Sprintf("%+v", spans); strings.Contains(all, "secret-") || strings.Contains(all, h.alice.UserID) || strings.Contains(all, h.alice.TokenID) {
				t.Errorf("a private value in %s", all)
			}
		})
	}
}

func TestUnexpectedErrorsEndTheSpans(t *testing.T) {
	boom := errors.New("secret-text")
	label := kernel.ErrorLabel(boom)
	for name, tc := range map[string]struct {
		setup      func(*harness)
		child      string
		childError string
	}{
		"catalog":             {func(h *harness) { h.cat.serverErr = boom }, "", ""},
		"panicking validator": {func(h *harness) { h.val.panicWith = "secret-text" }, "call_tool.validate", "app.errCallPanicked"},
		"credentials": {func(h *harness) {
			h.cat.servers["gitea"].Auth = oauthAuth
			h.creds.err = boom
		}, "call_tool.credentials", label},
		"quota":    {func(h *harness) { h.quota.err = boom }, "call_tool.quota", label},
		"upstream": {func(h *harness) { h.up.steps = []upstreamStep{{err: boom}} }, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := inputHarness()
			tc.setup(h)
			spans := traced(h, func(ctx context.Context) {
				if _, err := h.call(ctx, "gitea.create_issue", `{}`); err == nil {
					t.Fatal("no error")
				}
			})
			call := oneSpan(t, spans, "call_tool")
			attrs := callAttrs(domain.OutcomeTransportError)
			if name == "catalog" {
				attrs = map[string]any{"mcp_registry.outcome": "transport_error"}
			}
			wantSpan(t, call, "transport_error", attrs)
			if tc.child != "" {
				if s := oneSpan(t, spans, tc.child); s.ErrorType != tc.childError || s.ParentID != call.SpanID {
					t.Errorf("child %+v, want error.type %q", s, tc.childError)
				}
			}
			if strings.Contains(fmt.Sprintf("%+v", spans), "secret-") {
				t.Errorf("an error's text in %+v", spans)
			}
		})
	}
}

func TestARefusedRequestStateHasNoOutcome(t *testing.T) {
	h, _ := inputHarness()
	spans := traced(h, func(ctx context.Context) {
		_, err := app.CallTool(ctx, h.d, app.CallToolCommand{Principal: h.alice, Ref: "gitea.create_issue", RequestState: kernel.NewSecret("env-99")})
		if !errors.Is(err, app.ErrInvalidRequestState) {
			t.Fatalf("error %v", err)
		}
	})
	if len(spans) != 1 {
		t.Fatalf("spans %+v", spans)
	}
	wantSpan(t, oneSpan(t, spans, "call_tool"), "invalid_request_state", map[string]any{})
}

func TestTheForcedRenewalHasACredentialsSpanOfItsOwn(t *testing.T) {
	h := newHarness()
	h.cat.servers["gitea"].Auth = oauthAuth
	h.creds.results = []connections.CredentialResult{{Secret: kernel.NewSecret("tok-1")}, {Secret: kernel.NewSecret("tok-2")}}
	h.up.steps = []upstreamStep{unauthorized(), okResult(`{"content":[]}`)}
	spans := h.tracedCall(t, "gitea.create_issue")
	call := oneSpan(t, spans, "call_tool")
	wantSpan(t, call, "", callAttrs(domain.OutcomeOK))
	creds := spansNamed(spans, "call_tool.credentials")
	if len(creds) != 2 || creds[0].ParentID != call.SpanID || creds[1].ParentID != call.SpanID {
		t.Fatalf("spans %+v", spans)
	}
	wantSpan(t, creds[0], "", map[string]any{"mcp_registry.forced": false})
	wantSpan(t, creds[1], "", map[string]any{"mcp_registry.forced": true})
}

func TestAClientThatLeftAndAShutdownStillEndTheSpan(t *testing.T) {
	t.Run("client left", func(t *testing.T) {
		h := newHarness()
		spans := traced(h, func(ctx context.Context) {
			ctx, leave := context.WithCancel(ctx)
			leave()
			if _, err := h.call(ctx, "gitea.create_issue", `{}`); err != nil {
				t.Fatal(err)
			}
		})
		call := oneSpan(t, spans, "call_tool")
		wantSpan(t, call, "", callAttrs(domain.OutcomeOK))
		if len(h.log.entries) != 1 || h.log.span.SpanID() != call.SpanID || h.log.span.TraceID() != call.TraceID {
			t.Fatalf("the row was written under %+v, want %+v", h.log.span, call)
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		h := newHarness()
		base, shutdown := context.WithCancel(context.Background())
		h.d.BaseContext = base
		h.up.steps = []upstreamStep{{wait: func(ctx context.Context) error {
			shutdown()
			<-ctx.Done()
			return ctx.Err()
		}}}
		spans := h.tracedCall(t, "gitea.create_issue")
		wantSpan(t, oneSpan(t, spans, "call_tool"), "transport_error", callAttrs(domain.OutcomeTransportError))
	})
}

func TestTaskRequestSpan(t *testing.T) {
	found := func(extra map[string]any) map[string]any {
		attrs := map[string]any{"mcp_registry.server": "gitea", "mcp_registry.tool": "create_issue"}
		maps.Copy(attrs, extra)
		return attrs
	}
	outcome := func(o domain.CallOutcome) map[string]any {
		return found(map[string]any{"mcp_registry.outcome": string(o)})
	}
	step := func(s upstreamStep) func(*harness) {
		return func(h *harness) { h.up.taskSteps = []upstreamStep{s} }
	}
	for name, tc := range map[string]struct {
		setup     func(*harness)
		badID     bool
		wantErr   bool
		errorType string
		attrs     map[string]any
		row       bool
	}{
		"working":   {setup: step(taskState("working", "")), attrs: found(nil)},
		"completed": {setup: step(taskState("completed", `,"result":{"content":[]}`)), attrs: outcome(domain.OutcomeOK), row: true},
		"failed": {
			setup:     step(taskState("failed", `,"error":{"code":-32000,"message":"secret-text"}`)),
			errorType: "upstream_error", attrs: outcome(domain.OutcomeUpstreamError), row: true,
		},
		"timeout": {
			setup:     step(upstreamStep{err: kernel.NewUpstreamError(kernel.UpstreamTimeout)}),
			errorType: "timeout", attrs: outcome(domain.OutcomeTimeout),
		},
		"unknown upstream": {
			setup:     step(upstreamStep{err: kernel.RejectedUpstreamError(-32602, "secret-text")}),
			errorType: "not_found", attrs: found(nil),
		},
		"unexpected": {
			setup: step(upstreamStep{err: errors.New("secret-text")}), wantErr: true,
			errorType: "transport_error", attrs: outcome(domain.OutcomeTransportError),
		},
		"foreign id":  {setup: func(*harness) {}, badID: true, errorType: "not_found", attrs: map[string]any{}},
		"hidden tool": {setup: func(h *harness) { delete(h.cat.tools, "gitea.create_issue") }, errorType: "not_found", attrs: map[string]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, id := startTask(t)
			tc.setup(h)
			if tc.badID {
				id = kernel.NewSecret("secret-id")
			}
			h.log.span = kernel.TraceContext{}
			spans := traced(h, func(ctx context.Context) {
				_, err := app.TaskGet(ctx, h.d, app.TaskCommand{Principal: h.alice, ClientCapabilities: taskCaps(), TaskID: id})
				if (err != nil) != tc.wantErr {
					t.Fatalf("error %v", err)
				}
			})
			req := oneSpan(t, spans, "task_request")
			wantSpan(t, req, tc.errorType, tc.attrs)
			if tc.row && h.log.span.SpanID() != req.SpanID {
				t.Errorf("the row was written under %q, want task_request", h.log.span.SpanID())
			}
			if tc.attrs["mcp_registry.server"] != nil && oneSpan(t, spans, "call_tool.credentials").ParentID != req.SpanID {
				t.Errorf("credentials are no child of task_request: %+v", spans)
			}
			if strings.Contains(fmt.Sprintf("%+v", spans), "secret-") {
				t.Errorf("a private value in %+v", spans)
			}
		})
	}
}

// The attributes are the catalog's values, whatever the agent's ref says.
func TestCallToolSpanTakesTheNamesFromTheCatalog(t *testing.T) {
	h := newHarness()
	h.cat.tools["alias.typed"] = catalog.ToolView{Server: "gitea", Name: "create_issue", Ref: "gitea.create_issue", InputSchema: json.RawMessage(`{}`)}
	wantSpan(t, oneSpan(t, h.tracedCall(t, "alias.typed"), "call_tool"), "", callAttrs(domain.OutcomeOK))
}
