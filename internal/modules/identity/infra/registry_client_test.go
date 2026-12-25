package infra_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/secrettest"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
)

type reply struct {
	status int
	body   string
}

// fakeRegistry answers each "METHOD /path" with its replies in turn, the last one forever.
type fakeRegistry struct {
	*httptest.Server
	mu      sync.Mutex
	replies map[string][]reply
	seen    []seenRequest
	tokens  int
}

type seenRequest struct{ route, query, bearer, contentType, body string }

const (
	routeDiscovery = "GET /.well-known/oauth-authorization-server"
	routeToken     = "POST /oauth/token" //nolint:gosec // G101: a route, not a credential
	routeLink      = "POST /api/v1/resource-links"
	routeEvents    = "GET /api/v1/resource/events"
	routeSelf      = "DELETE /api/v1/resource/link"
	routeSections  = "PUT /api/v1/resource/sections"
)

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{replies: map[string][]reply{
		routeEvents:   {{200, `{"events":[],"cursor":"v1.1.1","more":false}`}},
		routeSelf:     {{204, ""}},
		routeSections: {{200, `{"name":"mcp"}`}},
	}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		route := r.Method + " " + r.URL.Path
		f.mu.Lock()
		defer f.mu.Unlock()
		f.seen = append(f.seen, seenRequest{route, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(b)})
		q := f.replies[route]
		if len(q) == 0 && route == routeToken {
			f.tokens++
			_, _ = fmt.Fprintf(w, `{"access_token":"SECRET-TOKEN-%d","token_type":"Bearer","expires_in":60}`, f.tokens)
			return
		}
		if len(q) == 0 {
			t.Errorf("unexpected request %s", route)
			w.WriteHeader(http.StatusTeapot)
			return
		}
		a := q[0]
		if len(q) > 1 {
			f.replies[route] = q[1:]
		}
		if a.status >= 300 && a.status < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeRegistry) set(route string, r ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[route] = r
}

func (f *fakeRegistry) requests(route string) []seenRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.seen), func(s seenRequest) bool { return s.route != route })
}

func (f *fakeRegistry) endpoints() domain.RegistryEndpoints {
	return domain.RegistryEndpoints{
		Issuer: rcIssuer, Token: f.URL + "/oauth/token", JWKS: f.URL + "/jwks",
		Link: f.URL + "/api/v1/resource-links", Sections: f.URL + "/api/v1/resource/sections",
		Events: f.URL + "/api/v1/resource/events", Self: f.URL + "/api/v1/resource/link",
	}
}

func (f *fakeRegistry) credentials(t *testing.T) app.ResourceCredentials {
	t.Helper()
	return app.ResourceCredentials{ID: rcResource, Name: "mcp", Issuer: rcIssuer, Endpoints: f.endpoints(), Key: infra.NewResourceKey(rcEdKey(t))}
}

func registryUnderTest(log *rcLog, clock kernel.Clock) *infra.RegistryClient {
	return infra.NewRegistryClient(infra.RegistryClientConfig{
		Logger: slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), Clock: clock,
	})
}

func wantFailure(t *testing.T, err, want error, reason string) {
	t.Helper()
	var re *app.RegistryError
	if !errors.Is(err, want) || !errors.As(err, &re) || re.Reason != reason {
		t.Fatalf("err = %v, want %v with reason %s", err, want, reason)
	}
}

const discoveryDocument = `{"issuer":"https://registry.test","token_endpoint":"https://registry.test/oauth/token",
"jwks_uri":"https://registry.test/jwks","unknown":1,"ecosystem":{"contract_version":"1",
"resource_link_endpoint":"https://registry.test/l","resource_sections_endpoint":"https://registry.test/s",
"resource_events_endpoint":"https://registry.test/e","resource_link_self_endpoint":"https://registry.test/u",
"agent_assertion_profiles":["private_key_jwt"],"call_token_ttl_seconds":60}}`

func TestDiscover(t *testing.T) {
	reg, log := newFakeRegistry(t), &rcLog{}
	reg.set(routeDiscovery, reply{200, discoveryDocument})
	c := registryUnderTest(log, nil)
	url := reg.URL + "/.well-known/oauth-authorization-server"
	m, err := c.Discover(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	e, derr := domain.EcosystemEndpointsOf(m, "https://base.test")
	if derr != nil {
		t.Fatal(derr)
	}
	want := domain.RegistryEndpoints{ //nolint:gosec // G101: test addresses, not credentials
		Issuer: rcIssuer, Token: "https://base.test/oauth/token", JWKS: "https://base.test/jwks",
		Link: "https://base.test/l", Sections: "https://base.test/s", Events: "https://base.test/e", Self: "https://base.test/u",
	}
	if e != want {
		t.Fatalf("endpoints = %+v", e)
	}
	for _, tc := range []struct {
		name, reason string
		reply        reply
	}{
		{"over 1 MiB", "malformed_answer", reply{200, discoveryDocument + strings.Repeat(" ", 1<<20)}},
		{"not JSON", "malformed_answer", reply{200, "<html>"}},
		{"redirect", "redirect", reply{302, ""}},
		{"5xx", "status_5xx", reply{503, ""}},
		{"4xx", "status_4xx", reply{404, ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg.set(routeDiscovery, tc.reply)
			_, err := c.Discover(context.Background(), url)
			wantFailure(t, err, app.ErrRegistryUnreachable, tc.reason)
		})
	}
}

func TestDiscoverTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	c := infra.NewRegistryClient(infra.RegistryClientConfig{HTTPClient: &http.Client{Timeout: 50 * time.Millisecond}})
	_, err := c.Discover(context.Background(), srv.URL)
	wantFailure(t, err, app.ErrRegistryUnreachable, "timeout")
}

const linkCode = "rlc_SECRETCODE0123456789012345678901234567890"

var linkJWK = []byte(`{"crv":"Ed25519","kty":"OKP","x":"SECRETPUBLICKEY"}`)

func TestConsume(t *testing.T) {
	reg, log := newFakeRegistry(t), &rcLog{}
	reg.set(routeLink, reply{201, `{"resource_id":"r1","name":"mcp","audience":"urn:uuid:r1","issuer":"https://registry.test","credential_thumbprint":"x"}`})
	c := registryUnderTest(log, nil)
	got, err := c.Consume(context.Background(), reg.endpoints(), kernel.NewSecret(linkCode), linkJWK)
	if err != nil {
		t.Fatal(err)
	}
	if got != (app.LinkedResource{ResourceID: "r1", Name: "mcp", Audience: "urn:uuid:r1", Issuer: rcIssuer, CredentialThumbprint: "x"}) {
		t.Fatalf("linked = %+v", got)
	}
	sent := reg.requests(routeLink)
	if len(sent) != 1 || sent[0].query != "" || sent[0].bearer != "" || sent[0].contentType != "application/json" ||
		sent[0].body != `{"code":"`+linkCode+`","public_jwk":`+string(linkJWK)+`}` {
		t.Fatalf("sent %+v", sent)
	}
	problem := func(status int, kind string) reply {
		return reply{status, `{"type":"/problems/` + kind + `","detail":"` + linkCode + `"}`}
	}
	for _, tc := range []struct {
		name, reason string
		want         error
		reply        reply
	}{
		{"refused", "status_4xx", app.ErrLinkCodeRefused, problem(400, "invalid-link-code")},
		{"validation", "status_4xx", app.ErrRegistryUnreachable, problem(400, "validation-error")},
		{"conflict", "status_4xx", app.ErrRegistryUnreachable, problem(409, "resource-exists")},
		{"limited", "status_4xx", app.ErrRegistryUnreachable, problem(429, "too-many-requests")},
		{"server", "status_5xx", app.ErrRegistryUnreachable, reply{500, linkCode}},
		{"redirect", "redirect", app.ErrRegistryUnreachable, reply{307, ""}},
		{"200", "status_other", app.ErrRegistryUnreachable, reply{200, `{}`}},
		{"no resource", "malformed_answer", app.ErrRegistryUnreachable, reply{201, `{}`}},
		{"long thumbprint", "malformed_answer", app.ErrRegistryUnreachable, reply{201, `{"resource_id":"r1","name":"m","audience":"a","issuer":"i","credential_thumbprint":"` + strings.Repeat("a", 129) + `"}`}},
		{"long name", "malformed_answer", app.ErrRegistryUnreachable, reply{201, `{"resource_id":"r1","name":"` + strings.Repeat("a", 129) + `","audience":"a","issuer":"i"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg.set(routeLink, tc.reply)
			_, err := c.Consume(context.Background(), reg.endpoints(), kernel.NewSecret(linkCode), linkJWK)
			wantFailure(t, err, tc.want, tc.reason)
			if strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("leak: %v", err)
			}
		})
	}
	reg.Close()
	_, err = c.Consume(context.Background(), reg.endpoints(), kernel.NewSecret(linkCode), linkJWK)
	wantFailure(t, err, app.ErrRegistryUnreachable, "network")
	if !strings.Contains(log.String(), "reason=network") || strings.Contains(log.String(), "SECRET") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestEventsUsesCachedToken(t *testing.T) {
	reg, log := newFakeRegistry(t), &rcLog{}
	reg.set(routeEvents, reply{200, `{"events":[{"id":"v1.2.3","type":"agent.suspended","agent_id":"a1","occurred_at":"x","not_before":7,"more_fields":1},
{"id":"v1.2.4","type":"agent.resumed","agent_id":"a1"}],"cursor":"v1.2.4","more":true,"extra":1}`})
	clock := &ctClock{t: ctStart}
	c := registryUnderTest(log, clock)
	creds := reg.credentials(t)
	page, err := c.Events(context.Background(), creds, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := app.FeedPage{Cursor: "v1.2.4", More: true, Events: []domain.FeedEvent{
		{ID: "v1.2.3", Type: "agent.suspended", AgentID: "a1", NotBefore: 7},
		{ID: "v1.2.4", Type: "agent.resumed", AgentID: "a1"},
	}}
	if !reflect.DeepEqual(page, want) {
		t.Fatalf("page = %+v", page)
	}
	after := "v1.2.4"
	clock.Advance(49 * time.Second)
	if _, err := c.Events(context.Background(), creds, &after); err != nil {
		t.Fatal(err)
	}
	sent := reg.requests(routeEvents)
	if len(reg.requests(routeToken)) != 1 || sent[0].query != "limit=200" || sent[1].query != "after=v1.2.4&limit=200" ||
		sent[1].bearer != "Bearer SECRET-TOKEN-1" {
		t.Fatalf("tokens=%d events=%+v", len(reg.requests(routeToken)), sent)
	}
	clock.Advance(time.Second) // 10 s before exp
	if _, err := c.Events(context.Background(), creds, &after); err != nil {
		t.Fatal(err)
	}
	other := creds
	other.Key = infra.NewResourceKey(rcEdKey(t))
	if _, err := c.Events(context.Background(), other, &after); err != nil {
		t.Fatal(err)
	}
	if n := len(reg.requests(routeToken)); n != 3 {
		t.Fatalf("tokens = %d, want 3: one after expiry and one for another key", n)
	}
}

// One unusable not_before must not hide the rest of the page: it is read as absent, and the
// domain's fallback applies.
func TestEventsUnusableNotBefore(t *testing.T) {
	reg, log := newFakeRegistry(t), &rcLog{}
	var events []string
	for _, v := range []string{`"7"`, `7.5`, `1e30`, `99999999999999999999`, `{}`, `true`, `null`, `9`} {
		events = append(events, `{"id":"v1","type":"agent.suspended","agent_id":"a1","not_before":`+v+`}`)
	}
	reg.set(routeEvents, reply{200, `{"events":[` + strings.Join(events, ",") + `],"cursor":"v1.2.4","more":false}`})
	page, err := registryUnderTest(log, &ctClock{t: ctStart}).Events(context.Background(), reg.credentials(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, e := range page.Events {
		got = append(got, e.NotBefore)
	}
	if want := []int64{0, 0, 0, 0, 0, 0, 0, 9}; !reflect.DeepEqual(got, want) {
		t.Fatalf("not_before = %v", got)
	}
}

func TestEventsRefusals(t *testing.T) {
	problem := func(status int, kind string) reply {
		return reply{status, `{"type":"/problems/` + kind + `"}`}
	}
	unauthorized := problem(401, "invalid-resource-token")
	ok := reply{200, `{"events":[],"cursor":"v1.1.1","more":false}`}
	for _, tc := range []struct {
		name, reason  string
		want          error
		events, token []reply
		tokens, reads int
	}{
		{"401 once", "", nil, []reply{unauthorized, ok}, nil, 2, 2},
		{"401 twice", "status_4xx", app.ErrFeedRefused, []reply{unauthorized}, nil, 2, 2},
		{"invalid_client", "status_4xx", app.ErrFeedRefused, nil, []reply{{401, `{"error":"invalid_client"}`}}, 1, 0},
		{"another 401 of the token endpoint", "status_4xx", app.ErrRegistryUnreachable, nil, []reply{{401, `denied`}}, 1, 0},
		{"token 5xx", "status_5xx", app.ErrRegistryUnreachable, nil, []reply{{502, ""}}, 1, 0},
		{"no access token", "malformed_answer", app.ErrRegistryUnreachable, nil, []reply{{200, `{}`}}, 1, 0},
		{"invalid cursor", "status_4xx", app.ErrFeedCursor, []reply{problem(400, "invalid-cursor")}, nil, 1, 1},
		{"cursor resync", "status_4xx", app.ErrFeedCursor, []reply{problem(400, "cursor-resync")}, nil, 1, 1},
		{"resync required", "status_4xx", app.ErrFeedCursor, []reply{problem(400, "resync-required")}, nil, 1, 1},
		{"gone", "status_4xx", app.ErrFeedCursor, []reply{{410, ""}}, nil, 1, 1},
		{"other 400", "status_4xx", app.ErrRegistryUnreachable, []reply{problem(400, "validation-error")}, nil, 1, 1},
		{"403", "status_4xx", app.ErrRegistryUnreachable, []reply{{403, ""}}, nil, 1, 1},
		{"5xx", "status_5xx", app.ErrFeedUnavailable, []reply{{503, ""}}, nil, 1, 1},
		{"redirect", "redirect", app.ErrRegistryUnreachable, []reply{{302, ""}}, nil, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, log := newFakeRegistry(t), &rcLog{}
			reg.set(routeEvents, tc.events...)
			reg.set(routeToken, tc.token...)
			_, err := registryUnderTest(log, nil).Events(context.Background(), reg.credentials(t), nil)
			if tc.want == nil {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				wantFailure(t, err, tc.want, tc.reason)
			}
			if n, m := len(reg.requests(routeToken)), len(reg.requests(routeEvents)); n != tc.tokens || m != tc.reads {
				t.Fatalf("tokens=%d reads=%d, want %d %d", n, m, tc.tokens, tc.reads)
			}
			if strings.Contains(log.String(), "SECRET") {
				t.Fatalf("log: %s", log.String())
			}
			for _, s := range reg.requests(routeToken) {
				if strings.Contains(log.String(), s.body) {
					t.Fatalf("the assertion reached the log: %s", log.String())
				}
			}
		})
	}
}

func TestEventsBoundsTheAnswer(t *testing.T) {
	event := `{"id":"v1.1.1","type":"t"}`
	many := func(n int) string {
		return `{"events":[` + strings.TrimSuffix(strings.Repeat(event+",", n), ",") + `],"cursor":"c","more":false}`
	}
	long := strings.Repeat("a", 129)
	for _, tc := range []struct{ name, body string }{
		{"501 events", many(501)},
		{"no cursor", `{"events":[]}`},
		{"cursor shape", `{"events":[],"cursor":"a b"}`},
		{"long cursor", `{"events":[],"cursor":"` + strings.Repeat("1", 65) + `"}`},
		{"long id", `{"events":[{"id":"` + long + `"}],"cursor":"c"}`},
		{"long type", `{"events":[{"type":"` + long + `"}],"cursor":"c"}`},
		{"long agent id", `{"events":[{"agent_id":"` + long + `"}],"cursor":"c"}`},
		{"over 1 MiB", `{"events":[],"cursor":"c"}` + strings.Repeat(" ", 1<<20)},
		{"not JSON", `<html>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newFakeRegistry(t)
			reg.set(routeEvents, reply{200, tc.body})
			_, err := registryUnderTest(&rcLog{}, nil).Events(context.Background(), reg.credentials(t), nil)
			wantFailure(t, err, app.ErrRegistryUnreachable, "malformed_answer")
		})
	}
	reg := newFakeRegistry(t)
	reg.set(routeEvents, reply{200, many(500)})
	page, err := registryUnderTest(&rcLog{}, nil).Events(context.Background(), reg.credentials(t), nil)
	if err != nil || len(page.Events) != 500 {
		t.Fatalf("500 events: %d, %v", len(page.Events), err)
	}
}

type deadlines struct {
	mu   sync.Mutex
	left []time.Duration
}

func (d *deadlines) RoundTrip(r *http.Request) (*http.Response, error) {
	if at, ok := r.Context().Deadline(); ok {
		d.mu.Lock()
		d.left = append(d.left, time.Until(at))
		d.mu.Unlock()
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestUnlinkSelf(t *testing.T) {
	reg, d := newFakeRegistry(t), &deadlines{}
	c := infra.NewRegistryClient(infra.RegistryClientConfig{HTTPClient: &http.Client{Transport: d}})
	if err := c.UnlinkSelf(context.Background(), reg.credentials(t)); err != nil {
		t.Fatal(err)
	}
	sent := reg.requests(routeSelf)
	if len(sent) != 1 || sent[0].bearer != "Bearer SECRET-TOKEN-1" {
		t.Fatalf("sent %+v", sent)
	}
	if len(d.left) != 2 || d.left[0] > 5*time.Second || d.left[1] > 5*time.Second {
		t.Fatalf("deadlines = %v, want both requests within 5 s", d.left)
	}
	reg.set(routeSelf, reply{500, ""})
	wantFailure(t, c.UnlinkSelf(context.Background(), reg.credentials(t)), app.ErrRegistryUnreachable, "status_5xx")
}

// Publication shares the token cache with the feed and goes to Endpoints.Sections.
func TestSectionsUseTheSharedToken(t *testing.T) {
	reg := newFakeRegistry(t)
	tokens := infra.NewResourceTokens()
	key := rcEdKey(t)
	creds := reg.credentials(t)
	creds.Key = infra.NewResourceKey(key)
	clock := &ctClock{t: ctStart}
	feed := infra.NewRegistryClient(infra.RegistryClientConfig{Tokens: tokens, Clock: clock})
	publisher := infra.NewResourceClient(infra.ResourceClientConfig{
		Issuer: rcIssuer, ResourceID: rcResource, ResourceName: "mcp", Key: infra.NewResourceKey(key),
		Endpoints: creds.Endpoints, Tokens: tokens, Clock: clock,
	})
	if _, err := feed.Events(context.Background(), creds, nil); err != nil {
		t.Fatal(err)
	}
	if err := publisher.PublishSections(context.Background(), gitSection); err != nil {
		t.Fatal(err)
	}
	if n, put := len(reg.requests(routeToken)), reg.requests(routeSections); n != 1 || len(put) != 1 || put[0].bearer != "Bearer SECRET-TOKEN-1" {
		t.Fatalf("tokens=%d puts=%+v", n, put)
	}
	reg.set(routeSections, reply{401, ""}, reply{200, `{"name":"mcp"}`})
	if err := publisher.PublishSections(context.Background(), gitSection); err != nil {
		t.Fatal(err)
	}
	if n := len(reg.requests(routeToken)); n != 2 {
		t.Fatalf("tokens = %d after a 401", n)
	}
}

func TestResourceCredentialsNeverPrintTheKey(t *testing.T) {
	key := rcEdKey(t)
	forbidden := secrettest.Forbidden(t, key.Seed(), []byte(key))
	c := app.ResourceCredentials{ID: rcResource, Key: infra.NewResourceKey(key)}
	secrettest.AssertUnprintable(t, "ResourceCredentials", c, forbidden)
}

func TestEventsWithoutAKeyMakesNoRequest(t *testing.T) {
	for _, key := range []app.ResourceKey{nil, infra.ResourceKey{}} {
		reg := newFakeRegistry(t)
		creds := reg.credentials(t)
		creds.Key = key
		_, err := registryUnderTest(&rcLog{}, nil).Events(context.Background(), creds, nil)
		wantFailure(t, err, app.ErrRegistryUnreachable, "signing_failed")
		if len(reg.seen) != 0 {
			t.Fatalf("requests: %+v", reg.seen)
		}
	}
}
