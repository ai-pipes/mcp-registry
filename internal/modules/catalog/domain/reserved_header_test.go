package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func TestReservedHeaderNamesAreRefused(t *testing.T) {
	refused := []string{
		"Host", "COOKIE", "Content-Length", "transfer-encoding", "Connection", "Upgrade", "TE", "Trailer",
		"Keep-Alive", "x-request-id", "X-Forwarded-For", "x-forwarded-host", "Proxy-Authorization", "proxy-connection",
		// the MCP transport's own headers
		"Content-Type", "content-type", "Accept", "ACCEPT", "Mcp-Session-Id", "mcp-session-id",
		"Mcp-Protocol-Version", "MCP-PROTOCOL-VERSION", "Last-Event-ID", "last-event-id",
	}
	for _, h := range refused {
		for _, auth := range []domain.AuthMode{sharedMode(h, "{secret}"), patMode(h, "{secret}"), withHeader(oauthMode(baseOAuth()), h)} {
			_, err := domain.NewServer(withAuth(auth))
			wantMsg(t, err, "invalid_auth", "header name "+h+" is reserved")
		}
	}
	accepted := []string{
		"Authorization", "X-Api-Key", "Private-Token", "Proxy", "Forwarded", "X-Forwarded", "Hosts", "Tea",
		"Accept-Language", "Content-Types", "Mcp-Session", "Mcp-Session-Ids", "Last-Event",
	}
	for _, h := range accepted {
		if _, err := domain.NewServer(withAuth(sharedMode(h, "{secret}"))); err != nil {
			t.Fatalf("%s: %v", h, err)
		}
	}
	// the format is checked first
	_, err := domain.NewServer(withAuth(sharedMode("Proxy Authorization", "{secret}")))
	wantMsg(t, err, "invalid_auth", "header name may contain letters, digits and dashes")
	// none has no header
	if _, err := domain.NewServer(withAuth(domain.AuthMode{Kind: domain.AuthNone, Header: "Host", Template: "{secret}"})); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRefusesANewReservedHeaderName(t *testing.T) {
	s := make1(t, func(p *domain.NewServerParams) { p.Auth = sharedMode("X-Key", "{secret}") })
	_, err := s.Update(domain.Changes{Auth: domain.Some(sharedMode("X-Forwarded-For", "{secret}"))}, t1)
	wantMsg(t, err, "invalid_auth", "header name X-Forwarded-For is reserved")
	if s.Auth().Header != "X-Key" {
		t.Fatalf("changed: %+v", s.Auth())
	}
	// from none to a reserved header
	n := make1(t)
	_, err = n.Update(domain.Changes{Auth: domain.Some(patMode("Cookie", "{secret}"))}, t1)
	wantMsg(t, err, "invalid_auth", "header name Cookie is reserved")
}

func storedWithHeader(header string) *domain.Server {
	return domain.RehydrateServer(domain.ServerState{
		Slug: "gitea", Version: 3, Name: "G", URL: "https://x.example",
		Auth: sharedMode(header, "{secret}"), SealedSecret: domain.SealedSecretOf([]byte{1}), Access: domain.Access{Kind: domain.AccessAll},
		TimeoutMs: 1000, Status: domain.StatusActive, CreatedAt: t0, UpdatedAt: t0,
	})
}

func TestStoredReservedHeaderStillLoads(t *testing.T) {
	s := storedWithHeader("X-Forwarded-For")
	if s.Auth().Header != "X-Forwarded-For" {
		t.Fatalf("%+v", s.Auth())
	}
	h := domain.HeaderFor(s.Auth(), kernel.NewSecret("k"))
	if v, ok := h["X-Forwarded-For"]; !ok || v.Reveal() != "k" {
		t.Fatalf("header not built: %v", h)
	}
	// an edit that keeps the stored header (the form sends the whole auth mode) is accepted
	if _, err := s.Update(domain.Changes{Name: domain.Some("Renamed"), Auth: domain.Some(sharedMode("X-Forwarded-For", "Bearer {secret}"))}, t1); err != nil {
		t.Fatal(err)
	}
	if !s.SecretSet() {
		t.Fatal("secret dropped")
	}
	// the same name in another case is the same header
	if _, err := s.Update(domain.Changes{Auth: domain.Some(patMode("x-forwarded-for", "{secret}"))}, t1); err != nil {
		t.Fatal(err)
	}
	// moving to another reserved name is refused
	_, err := s.Update(domain.Changes{Auth: domain.Some(patMode("Host", "{secret}"))}, t1)
	wantMsg(t, err, "invalid_auth", "header name Host is reserved")
}

func TestStoredTransportHeaderStillLoads(t *testing.T) {
	s := storedWithHeader("Mcp-Session-Id")
	if h := domain.HeaderFor(s.Auth(), kernel.NewSecret("k")); h["Mcp-Session-Id"].Reveal() != "k" {
		t.Fatalf("header not built: %v", h)
	}
	if _, err := s.Update(domain.Changes{Auth: domain.Some(sharedMode("mcp-session-id", "Bearer {secret}"))}, t1); err != nil {
		t.Fatal(err)
	}
	_, err := s.Update(domain.Changes{Auth: domain.Some(sharedMode("Accept", "{secret}"))}, t1)
	wantMsg(t, err, "invalid_auth", "header name Accept is reserved")
}

func withHeader(m domain.AuthMode, h string) domain.AuthMode {
	m.Header = h
	return m
}

func withAuth(auth domain.AuthMode) domain.NewServerParams {
	p := baseParams()
	p.Auth = auth
	return p
}

func TestReservedProtocolHeaderNames(t *testing.T) {
	for _, h := range []string{"Mcp-Method", "MCP-NAME", "mcp-method", "Mcp-Param-Region", "MCP-PARAM-x", "Mcp-Param-"} {
		_, err := domain.NewServer(withAuth(sharedMode(h, "{secret}")))
		wantMsg(t, err, "invalid_auth", "header name "+h+" is reserved")
		s := make1(t, func(p *domain.NewServerParams) { p.Auth = sharedMode("X-Key", "{secret}") })
		_, err = s.Update(domain.Changes{Auth: domain.Some(sharedMode(h, "{secret}"))}, t1)
		wantMsg(t, err, "invalid_auth", "header name "+h+" is reserved")
		// a server stored with it keeps loading and building its header
		st := storedWithHeader(h)
		if got := domain.HeaderFor(st.Auth(), kernel.NewSecret("k")); got[h].Reveal() != "k" {
			t.Fatalf("%s: %v", h, got)
		}
	}
	for _, h := range []string{"Mcp-Methods", "Mcp-Names", "Mcp-Para", "Mcp-Parameter"} {
		if _, err := domain.NewServer(withAuth(sharedMode(h, "{secret}"))); err != nil {
			t.Fatalf("%s: %v", h, err)
		}
	}
}

func TestReservedTraceHeaders(t *testing.T) {
	for _, h := range []string{"traceparent", "Traceparent", "TRACESTATE", "tracestate", "baggage", "Baggage"} {
		_, err := domain.NewServer(withAuth(sharedMode(h, "{secret}")))
		wantMsg(t, err, "invalid_auth", "header name "+h+" is reserved")
		s := make1(t, func(p *domain.NewServerParams) { p.Auth = sharedMode("X-Key", "{secret}") })
		_, err = s.Update(domain.Changes{Auth: domain.Some(sharedMode(h, "{secret}"))}, t1)
		wantMsg(t, err, "invalid_auth", "header name "+h+" is reserved")
	}
	for _, h := range []string{"Traceparents", "Trace", "Baggages", "X-Traceparent"} {
		if _, err := domain.NewServer(withAuth(sharedMode(h, "{secret}"))); err != nil {
			t.Fatalf("%s: %v", h, err)
		}
	}
}

func TestReservedTraceHeadersAreKeptOnRehydrate(t *testing.T) {
	for _, h := range []string{"traceparent", "Tracestate", "baggage"} {
		st := storedWithHeader(h)
		if got := domain.HeaderFor(st.Auth(), kernel.NewSecret("k")); got[h].Reveal() != "k" {
			t.Fatalf("%s: %v", h, got)
		}
		// the same name (any case) saves unchanged
		if _, err := st.Update(domain.Changes{Auth: domain.Some(sharedMode(h, "Bearer {secret}"))}, t1); err != nil {
			t.Fatalf("%s: %v", h, err)
		}
	}
}
