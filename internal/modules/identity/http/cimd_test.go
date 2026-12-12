package http_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

const cimdClient = "https://app.example.com/oauth/client.json"

// docFetcher serves one client ID metadata document for cimdClient.
type docFetcher struct{ urls []string }

func (f *docFetcher) Fetch(_ context.Context, u string) (app.FetchedMetadata, error) {
	f.urls = append(f.urls, u)
	return app.FetchedMetadata{Body: []byte(`{"client_id":"` + cimdClient + `","client_name":"Example","redirect_uris":["http://localhost:7000/cb","https://app.example.com/cb"]}`)}, nil
}

func newCIMDEnv(t *testing.T) (*oauthEnv, *docFetcher) {
	t.Helper()
	e := newOAuthEnv(t, "https://mcp.example.com")
	f := &docFetcher{}
	d := &e.f.Deps
	d.OAuthCIMD, d.ClientMetadata, d.CIMDURLLimiter = true, f, &countingLimiter{limit: 1}
	e.rebuild(false, true)
	return e, f
}

func TestMetadataAdvertisesCIMD(t *testing.T) {
	e, _ := newCIMDEnv(t)
	if got := jsonOf(t, e.do("GET", "/.well-known/oauth-authorization-server", "")); got["client_id_metadata_document_supported"] != true {
		t.Fatalf("on: %v", got)
	}
	off := newOAuthEnv(t, "https://mcp.example.com")
	if got := jsonOf(t, off.do("GET", "/.well-known/oauth-authorization-server", "")); got["client_id_metadata_document_supported"] != nil {
		t.Fatalf("off: %v", got)
	}
}

// The fetch is counted against the caller's address, the one the access log names.
func TestAuthorizeHandsTheClientAddress(t *testing.T) {
	e, f := newCIMDEnv(t)
	q := url.Values{
		"response_type": {"code"}, "client_id": {cimdClient}, "redirect_uri": {"https://app.example.com/cb"}, "state": {"st"},
		"code_challenge": {"b-" + verifier}, "code_challenge_method": {"S256"},
	}
	r := e.do("GET", "/oauth/authorize?"+q.Encode(), "", fromAddr("198.51.100.4:1000"))
	if r.StatusCode != http.StatusFound || !strings.HasPrefix(r.Header.Get("Location"), "/consent?request=") {
		t.Fatalf("authorize: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	if len(f.urls) != 1 || e.register.hits["198.51.100.4"] != 1 {
		t.Fatalf("fetches %v, address hits %v", f.urls, e.register.hits)
	}
}

func TestAuthorizationViewCarriesClientHost(t *testing.T) {
	e, _ := newCIMDEnv(t)
	ann, _ := e.signIn("ann", false)
	for redirect, want := range map[string]string{
		"http://localhost:7000/cb":   `{"clientName":"Example","clientUri":null,"redirectHost":"localhost:7000","scope":"mcp","clientHost":"app.example.com","loopbackRedirect":true}`,
		"https://app.example.com/cb": `{"clientName":"Example","clientUri":null,"redirectHost":"app.example.com","scope":"mcp","clientHost":"app.example.com","loopbackRedirect":false}`,
	} {
		id := e.authorize(cimdClient, redirect)
		r := e.do("POST", "/api/oauth/authorization", `{"request":"`+id+`"}`, withCookie(ann))
		if b := bodyOf(t, r); r.StatusCode != http.StatusOK || b != want {
			t.Errorf("%s: %d %s", redirect, r.StatusCode, b)
		}
	}
}
