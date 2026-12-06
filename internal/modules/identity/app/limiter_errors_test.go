package app_test

import (
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

// A limiter that cannot count (its store failed) fails the attempt: the error is the use case's,
// never a silent pass and never an unlimited refusal.
var errLimiterDown = errors.New("limiter store down")

func TestRejectBearerReturnsTheLimiterError(t *testing.T) {
	f := newFixture()
	f.TokenLimiter.Err = errLimiterDown
	_, err := app.AuthenticateToken(ctx, f.Deps, "sk_nope", "[IPV4_REDACTED]")
	if !errors.Is(err, errLimiterDown) {
		t.Fatalf("err = %v, want the limiter's", err)
	}
	if n := len(f.Audit.Actions("auth.token_ip_locked")); n != 0 {
		t.Fatalf("%d lock records written", n)
	}
}

func TestLinkLoginReturnsTheLimiterError(t *testing.T) {
	f := newFixture()
	f.LinkLimiter.Err = errLimiterDown
	if _, err := redeem(f, "ll_nope", "[IPV4_REDACTED]"); !errors.Is(err, errLimiterDown) {
		t.Fatalf("err = %v, want the limiter's", err)
	}
}

func TestTokenEndpointReturnsTheLimiterError(t *testing.T) {
	o := newOAuthFixture()
	o.TokenEP.Err = errLimiterDown
	if _, err := o.exchange("client-404", "oac_x"); !errors.Is(err, errLimiterDown) {
		t.Fatalf("err = %v, want the limiter's", err)
	}
}

func TestRegisterReturnsTheLimiterError(t *testing.T) {
	o := newOAuthFixture()
	o.Register.Err = errLimiterDown
	_, err := app.RegisterClient(ctx, o.Deps, "[IPV4_REDACTED]", app.RegisterClientInput{RedirectURIs: []string{testRedirect}})
	if !errors.Is(err, errLimiterDown) {
		t.Fatalf("err = %v, want the limiter's", err)
	}
	if len(o.OAuth.clients) != 0 {
		t.Fatal("a client was stored although the limiter failed")
	}
}

func TestCallbackLimiterErrorIsReturned(t *testing.T) {
	f := newFixture()
	f.OIDC.Next = nil
	f.CallbackLimit.Err = errLimiterDown
	state := start(t, f, "/").Query().Get("state")
	if _, err := callback(f, state, "[IPV4_REDACTED]"); !errors.Is(err, errLimiterDown) {
		t.Fatalf("err = %v, want the limiter's", err)
	}
	if n := len(f.Audit.Actions("auth.login_failed")); n != 0 {
		t.Fatalf("%d login_failed records written", n)
	}
}
