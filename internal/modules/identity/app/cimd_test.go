package app_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	cimdURL      = "https://app.example.com:8443/oauth/client.json"
	cimdRedirect = "https://app.example.com:8443/cb"
)

// fakeFetcher serves one document (or fails) and counts the fetches.
type fakeFetcher struct {
	Body         string
	CacheControl string
	Err          error
	URLs         []string
}

func (f *fakeFetcher) Fetch(_ context.Context, u string) (app.FetchedMetadata, error) {
	f.URLs = append(f.URLs, u)
	if f.Err != nil {
		return app.FetchedMetadata{}, f.Err
	}
	return app.FetchedMetadata{Body: []byte(f.Body), CacheControl: f.CacheControl}, nil
}

func cimdBody(name string) string {
	return `{"client_id":"` + cimdURL + `","client_name":"` + name + `","redirect_uris":["` + testRedirect + `","` + cimdRedirect + `"]}`
}

type cimdFixture struct {
	*oauthFixture
	Fetcher *fakeFetcher
	URLs    *fakeLimiter
}

func newCIMDFixture() *cimdFixture {
	o := newOAuthFixture()
	f := &cimdFixture{oauthFixture: o, Fetcher: &fakeFetcher{Body: cimdBody("Example App")}, URLs: &fakeLimiter{}}
	o.Deps.OAuthCIMD = true
	o.Deps.ClientMetadata = f.Fetcher
	o.Deps.CIMDURLLimiter = f.URLs
	return f
}

func (f *cimdFixture) authorize(redirect string) (kernel.Secret, error) {
	in := f.authorizeInput(cimdURL)
	in.RedirectURI = redirect
	in.IP = "192.0.2.7"
	return app.StartAuthorization(ctx, f.Deps, in)
}

func wantInvalidClientPage(t *testing.T, err error) {
	t.Helper()
	var ae *app.AuthorizeError
	if !errors.As(err, &ae) || ae.Code != domain.CodeInvalidClient || ae.RedirectSafe {
		t.Fatalf("err = %v, want the invalid_client error page", err)
	}
}

func (f *cimdFixture) metadataClient() *app.OAuthClient {
	for _, c := range f.OAuth.clients {
		if c.MetadataURL == cimdURL {
			return c
		}
	}
	return nil
}

func TestAURLClientIsFetchedStoredAndAuthorized(t *testing.T) {
	f := newCIMDFixture()
	id, err := f.authorize(cimdRedirect)
	if err != nil {
		t.Fatal(err)
	}
	c := f.metadataClient()
	if c == nil || c.Name != "Example App" || !c.MetadataFetchedAt.Equal(f.Clock.Now()) || c.MetadataMaxAge != time.Hour {
		t.Fatalf("stored %+v", c)
	}
	if strings.Join(f.Fetcher.URLs, ",") != cimdURL || strings.Join(f.Register.Hits, ",") != "192.0.2.7" || strings.Join(f.URLs.Hits, ",") != cimdURL {
		t.Fatalf("fetches %v, address hits %v, URL hits %v", f.Fetcher.URLs, f.Register.Hits, f.URLs.Hits)
	}
	req := f.OAuth.requests[f.Deps.Hasher.Hex(id.Reveal())]
	if req.ClientID != c.ID || req.RedirectURI != cimdRedirect {
		t.Fatalf("request %+v", req)
	}
}

func TestAFreshDocumentIsNotFetchedAgain(t *testing.T) {
	f := newCIMDFixture()
	f.Fetcher.CacheControl = "max-age=600"
	if _, err := f.authorize(cimdRedirect); err != nil {
		t.Fatal(err)
	}
	f.Clock.Advance(10*time.Minute - time.Second)
	if _, err := f.authorize(testRedirect); err != nil {
		t.Fatal(err)
	}
	if len(f.Fetcher.URLs) != 1 {
		t.Fatalf("fetched %d times", len(f.Fetcher.URLs))
	}
}

func TestAStaleDocumentIsRefetched(t *testing.T) {
	f := newCIMDFixture()
	if _, err := f.authorize(cimdRedirect); err != nil {
		t.Fatal(err)
	}
	id := f.metadataClient().ID
	f.Clock.Advance(time.Hour)
	f.Fetcher.Body = cimdBody("Renamed App")
	if _, err := f.authorize(cimdRedirect); err != nil {
		t.Fatal(err)
	}
	c := f.metadataClient()
	if len(f.Fetcher.URLs) != 2 || c.ID != id || c.Name != "Renamed App" || !c.MetadataFetchedAt.Equal(f.Clock.Now()) {
		t.Fatalf("fetches %d, client %+v", len(f.Fetcher.URLs), c)
	}
}

func TestAStaleDocumentServesUntilItsValidityEnds(t *testing.T) {
	f := newCIMDFixture()
	if _, err := f.authorize(cimdRedirect); err != nil {
		t.Fatal(err)
	}
	f.Fetcher.Err = app.FetchError{Reason: "status"}
	f.Clock.Advance(2 * time.Hour)
	if _, err := f.authorize(cimdRedirect); err != nil {
		t.Fatalf("a failed re-fetch within 24 h keeps the stored document: %v", err)
	}
	f.Clock.Advance(22 * time.Hour)
	_, err := f.authorize(cimdRedirect)
	wantInvalidClientPage(t, err)
}

func TestAFailedFirstFetchIsInvalidClient(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*fakeFetcher)
	}{
		{"fetch error", func(x *fakeFetcher) { x.Err = app.FetchError{Reason: "denied_address"} }},
		{"another client_id", func(x *fakeFetcher) { x.Body = strings.Replace(cimdBody("X"), cimdURL, cimdURL+"x", 1) }},
		{"not JSON", func(x *fakeFetcher) { x.Body = "<html>" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newCIMDFixture()
			c.set(f.Fetcher)
			_, err := f.authorize(cimdRedirect)
			wantInvalidClientPage(t, err)
			if len(f.OAuth.clients) != 0 || len(f.OAuth.requests) != 0 {
				t.Fatal("a refused client stored something")
			}
		})
	}
}

func TestARedirectTheDocumentDoesNotListIsRefused(t *testing.T) {
	f := newCIMDFixture()
	_, err := f.authorize("https://app.example.com:8443/elsewhere")
	var ae *app.AuthorizeError
	if !errors.As(err, &ae) || ae.Code != domain.CodeInvalidRedirectURI || ae.RedirectSafe {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchBudgets(t *testing.T) {
	f := newCIMDFixture()
	m := withLimiterMetrics(f.fixture)
	f.Register.Deny = true
	_, err := f.authorize(cimdRedirect)
	wantInvalidClientPage(t, err)
	if len(f.Fetcher.URLs) != 0 {
		t.Fatal("fetched past the address budget")
	}
	wantHits(t, m, kernel.LimiterOAuthRegister)

	f = newCIMDFixture()
	f.URLs.Deny = true
	_, err = f.authorize(cimdRedirect)
	wantInvalidClientPage(t, err)
	if len(f.Fetcher.URLs) != 0 {
		t.Fatal("fetched past the URL budget")
	}

	// A stored document still usable serves while the budget refuses a re-fetch.
	f = newCIMDFixture()
	if _, err := f.authorize(cimdRedirect); err != nil {
		t.Fatal(err)
	}
	f.Clock.Advance(2 * time.Hour)
	f.URLs.Deny = true
	if _, err := f.authorize(cimdRedirect); err != nil || len(f.Fetcher.URLs) != 1 {
		t.Fatalf("err %v, fetches %d", err, len(f.Fetcher.URLs))
	}
}

func TestALimiterFailureIsTheAnswer(t *testing.T) {
	f := newCIMDFixture()
	f.Register.Err = errBoom
	if _, err := f.authorize(cimdRedirect); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	f = newCIMDFixture()
	f.URLs.Err = errBoom
	if _, err := f.authorize(cimdRedirect); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	f = newCIMDFixture()
	f.OAuth.fail = errBoom
	if _, err := f.authorize(cimdRedirect); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

// cimdTokens runs the whole flow for the URL client: consent, code, the first pair.
func (f *cimdFixture) cimdTokens(t *testing.T) (domain.Principal, app.TokenResponse) {
	t.Helper()
	p, _ := signIn(t, f.fixture, "alice", []string{"mcp-users"})
	id, err := f.authorize(testRedirect)
	if err != nil {
		t.Fatal(err)
	}
	to, err := app.DecideAuthorization(ctx, f.Deps, p, id, true)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	tr, err := f.exchange(cimdURL, u.Query().Get("code"))
	if err != nil {
		t.Fatal(err)
	}
	return p, tr
}

func TestTokenEndpointNeverFetches(t *testing.T) {
	f := newCIMDFixture()
	_, tr := f.cimdTokens(t)
	f.Fetcher.Err = app.FetchError{Reason: "transport"}
	f.Clock.Advance(23 * time.Hour)
	if _, err := f.refresh(cimdURL, tr.Refresh); err != nil {
		t.Fatalf("refresh of a URL client: %v", err)
	}
	if len(f.Fetcher.URLs) != 1 {
		t.Fatalf("the token endpoint fetched: %v", f.Fetcher.URLs)
	}
}

func TestCIMDOffMakesURLClientsUnknown(t *testing.T) {
	f := newCIMDFixture()
	_, tr := f.cimdTokens(t)
	f.Deps.OAuthCIMD = false
	_, err := f.authorize(cimdRedirect)
	wantInvalidClientPage(t, err)
	_, err = f.refresh(cimdURL, tr.Refresh)
	_ = wantCode(t, err, domain.CodeInvalidClient)
	if err := app.RevokeOAuthToken(ctx, f.Deps, tr.Refresh.Reveal(), cimdURL); err != nil {
		t.Fatal(err)
	}
	if len(f.Audit.Actions("oauth.revoke")) != 0 {
		t.Fatal("revoke with CIMD off revoked the chain")
	}
}

func TestAUUIDNeverReachesAMetadataClient(t *testing.T) {
	f := newCIMDFixture()
	_, tr := f.cimdTokens(t)
	internal := f.metadataClient().ID
	_, err := app.StartAuthorization(ctx, f.Deps, f.authorizeInput(internal))
	wantInvalidClientPage(t, err)
	_, err = f.refresh(internal, tr.Refresh)
	_ = wantCode(t, err, domain.CodeInvalidClient)
	if err := app.RevokeOAuthToken(ctx, f.Deps, tr.Refresh.Reveal(), internal); err != nil {
		t.Fatal(err)
	}
	if len(f.Audit.Actions("oauth.revoke")) != 0 {
		t.Fatal("the internal id revoked the chain")
	}
}

func TestConsentViewOfAMetadataClient(t *testing.T) {
	f := newCIMDFixture()
	p, _ := signIn(t, f.fixture, "alice", []string{"mcp-users"})
	for redirect, loopback := range map[string]bool{testRedirect: true, cimdRedirect: false} {
		id, err := f.authorize(redirect)
		if err != nil {
			t.Fatal(err)
		}
		v, err := app.ReadAuthorization(ctx, f.Deps, p, id)
		if err != nil {
			t.Fatal(err)
		}
		if v.ClientHost != "app.example.com:8443" || v.LoopbackRedirect != loopback || v.ClientName != "Example App" {
			t.Errorf("%s: view %+v", redirect, v)
		}
	}
	c := f.register(t)
	id := f.start(t, f.authorizeInput(c.ClientID))
	v, err := app.ReadAuthorization(ctx, f.Deps, p, id)
	if err != nil || v.ClientHost != "" || v.LoopbackRedirect {
		t.Fatalf("registered client view %+v %v", v, err)
	}
}

func TestAuditNamesTheMetadataURL(t *testing.T) {
	f := newCIMDFixture()
	p, tr := f.cimdTokens(t)
	id, err := f.authorize(testRedirect)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.DecideAuthorization(ctx, f.Deps, p, id, false); err != nil {
		t.Fatal(err)
	}
	second, err := f.refresh(cimdURL, tr.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.refresh(cimdURL, tr.Refresh); err == nil { // reuse
		t.Fatal("a spent refresh token was accepted")
	}
	_ = second
	_, tr2 := f.cimdTokens(t)
	if err := app.RevokeOAuthToken(ctx, f.Deps, tr2.Access.Reveal(), cimdURL); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"oauth.grant", "oauth.deny", "oauth.refresh_reuse", "oauth.revoke"} {
		es := f.Audit.Actions(action)
		if len(es) == 0 {
			t.Errorf("no %s record", action)
		}
		for _, e := range es {
			if e.Meta["clientId"] != cimdURL {
				t.Errorf("%s meta %v", action, e.Meta)
			}
		}
	}
}

// fakeWarnLog records the warn records.
type fakeWarnLog struct{ records [][]any }

func (*fakeWarnLog) Debug(string, ...any) {}

func (l *fakeWarnLog) Warn(msg string, args ...any) {
	l.records = append(l.records, append([]any{msg}, args...))
}

// An unusable document is logged once per fetch the URL budget allowed (so at most once per URL per
// minute), with the client_id's host and the reason label only: never the body, the address or the
// whole URL.
func TestAnUnusableDocumentIsLoggedOncePerAllowedFetch(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		set          func(*fakeFetcher)
	}{
		{"fetch error", "timeout", func(x *fakeFetcher) { x.Err = app.FetchError{Reason: "timeout"} }},
		{"refused document", "invalid_document", func(x *fakeFetcher) { x.Body = `{"secret-body":1}` }},
		{"another error", "error", func(x *fakeFetcher) { x.Err = errors.New("dial [::1]:443 refused") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newCIMDFixture()
			log := &fakeWarnLog{}
			f.Deps.Logger = log
			c.set(f.Fetcher)
			_, err := f.authorize(cimdRedirect)
			wantInvalidClientPage(t, err)
			want := []any{"oauth: client metadata document unusable", "clientHost", "app.example.com:8443", "reason", c.reason}
			if len(log.records) != 1 || len(log.records[0]) != len(want) {
				t.Fatalf("records %v", log.records)
			}
			for i := range want {
				if log.records[0][i] != want[i] {
					t.Fatalf("record %v, want %v", log.records[0], want)
				}
			}
			// The URL budget refuses the next fetch within the minute: nothing fetched, nothing logged.
			f.URLs.Deny = true
			_, err = f.authorize(cimdRedirect)
			wantInvalidClientPage(t, err)
			if len(log.records) != 1 || len(f.Fetcher.URLs) != 1 {
				t.Fatalf("records %v, fetches %d", log.records, len(f.Fetcher.URLs))
			}
		})
	}
	// A usable document logs nothing; no logger is fine too.
	f := newCIMDFixture()
	log := &fakeWarnLog{}
	f.Deps.Logger = log
	if _, err := f.authorize(cimdRedirect); err != nil || len(log.records) != 0 {
		t.Fatalf("err %v, records %v", err, log.records)
	}
	f = newCIMDFixture()
	f.Fetcher.Err = app.FetchError{Reason: "status"}
	_, err := f.authorize(cimdRedirect)
	wantInvalidClientPage(t, err)
}
