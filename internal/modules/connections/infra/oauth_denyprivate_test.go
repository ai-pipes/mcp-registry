package infra

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
)

// The provider listens on 127.0.0.1: with denyPrivate every request is a network failure ("no
// answer", which a refresh reports as unavailable) and the provider receives nothing; by name
// (localhost) too, since the dialer judges the resolved address. Without it the same provider answers.
func TestDenyPrivateRefusesAPrivateProvider(t *testing.T) {
	t.Run("plain", func(t *testing.T) { testDenyPrivate(t, nil) })
	t.Run("wrapped", func(t *testing.T) {
		spy := &wrapSpy{}
		testDenyPrivate(t, spy.wrap)
		if n := spy.seen.Load(); n != 7 { // six refused, one allowed
			t.Errorf("%d requests through Wrap, want 7", n)
		}
	})
}

func testDenyPrivate(t *testing.T, wrap func(http.RoundTripper) http.RoundTripper) {
	t.Helper()
	p := newProvider(t, okJSON(`{"access_token":"a","token_type":"bearer","expires_in":3600}`))
	deny := NewOAuthClient(kernel.FixedClock{T: clientNow}, 10*time.Second, true, wrap)
	u, err := url.Parse(p.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{p.URL, "http://localhost:" + u.Port()} {
		_, err := deny.Refresh(context.Background(), cfgFor(base), app.NewClientSecret("s"), kernel.NewSecret("r"))
		if !errors.Is(err, errNoAnswer) {
			t.Fatalf("%s: refresh: %v", base, err)
		}
		_, err = deny.ExchangeCode(context.Background(), cfgFor(base), app.NewClientSecret("s"),
			app.ExchangeInput{Code: kernel.NewSecret("c"), CodeVerifier: kernel.NewSecret("v"), RedirectURI: "http://gw.test/cb"})
		if !errors.Is(err, errNoAnswer) {
			t.Fatalf("%s: exchange: %v", base, err)
		}
		if err := deny.Revoke(context.Background(), cfgFor(base), app.NewClientSecret("s"), kernel.NewSecret("t")); !errors.Is(err, errNoAnswer) {
			t.Fatalf("%s: revoke: %v", base, err)
		}
	}
	if n := len(p.requests()); n != 0 {
		t.Fatalf("the provider received %d requests", n)
	}
	allow := NewOAuthClient(kernel.FixedClock{T: clientNow}, 10*time.Second, false, wrap)
	if _, err := allow.Refresh(context.Background(), cfgFor(p.URL), app.NewClientSecret("s"), kernel.NewSecret("r")); err != nil {
		t.Fatalf("without denyPrivate: %v", err)
	}
}
