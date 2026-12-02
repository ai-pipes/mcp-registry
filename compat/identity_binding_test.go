//go:build compat

package compat_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// TestIdentityOIDCBindingKept: a sign-in in progress survives a foreign callback (oidc-binding-kept,
// decided for 2.0.0). Any site can make a browser navigate to /api/auth/callback?state=x&code=y.
// 1.x cleared the mcp_login binding cookie before checking it, so the person's genuine sign-in,
// still at the provider, then failed with invalid_state; the cookie is cleared only for a callback
// whose state matches it. Nobody is signed in by the foreign callback.
func TestIdentityOIDCBindingKept(t *testing.T) {
	idp := fakes.StartIdP(t)
	s := harness.Start(t, harness.Options{OIDC: idp})

	a := beginIDPLogin(t, s, idp, identityLoginPerson(harness.Unique("victim"), "Vera", "mcp-users"), "")
	if a.Binding == "" {
		t.Fatal("the sign-in did not set the mcp_login binding cookie")
	}

	// The foreign callback arrives in the same browser before the person comes back from the provider.
	foreign := a.Client.Do(t, "GET", "/api/auth/callback?state=not-the-state-of-this-attempt&code=x", nil)
	if foreign.Status != 302 || foreign.Header.Get("Location") != "/?loginError=invalid_state" || cookieNamed(foreign, "mcp_session") != nil {
		t.Fatalf("foreign callback: %d Location %q session %v", foreign.Status, foreign.Header.Get("Location"), cookieNamed(foreign, "mcp_session") != nil)
	}

	// The genuine callback, same browser, same jar (a cleared cookie is dropped by the jar as by a browser).
	cb := a.callback(t)
	if cb.Status != 302 || cb.Header.Get("Location") != "/" || cookieNamed(cb, "mcp_session") == nil {
		t.Fatalf("the genuine callback after a foreign one must sign in, got %d Location %q session %v",
			cb.Status, cb.Header.Get("Location"), cookieNamed(cb, "mcp_session") != nil)
	}
	if me := whoami(t, a.Client); me.Name != "Vera" {
		t.Fatalf("me: %+v", me)
	}
}
