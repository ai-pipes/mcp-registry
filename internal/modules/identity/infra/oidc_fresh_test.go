package infra_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra/oidctest"
)

func TestAuthorizationURLFreshLoginAddsMaxAgeZero(t *testing.T) {
	r := newRig(t, nil)
	in := app.OIDCAuthorizationInput{State: kernel.NewSecret("s"), Nonce: kernel.NewSecret("n"), CodeChallenge: "c"}
	for _, fresh := range []bool{false, true} {
		in.FreshLogin = fresh
		u, err := r.prov.AuthorizationURL(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if want := map[bool][2]string{true: {"0", "login"}}[fresh]; q.Get("max_age") != want[0] || q.Get("prompt") != want[1] {
			t.Errorf("fresh %v: max_age %q prompt %q", fresh, q.Get("max_age"), q.Get("prompt"))
		}
	}
}

func (r *rig) identity(t *testing.T) (app.OIDCIdentity, error) {
	t.Helper()
	iss := r.idp.Issuer
	return r.prov.ExchangeIdentity(context.Background(), app.OIDCExchangeInput{
		Code: kernel.NewSecret(r.code()), CodeVerifier: kernel.NewSecret(verifier), Nonce: kernel.NewSecret(nonce), Iss: &iss,
	})
}

func TestExchangeIdentityReturnsIDTokenAndAuthTime(t *testing.T) {
	r := newRig(t, nil)
	claims := oidctest.Claims{Sub: "alice", Groups: strs("g"), IDTokenExtra: map[string]any{"auth_time": 1_700_000_000}}
	r.idp.SetClaims(claims)
	got, err := r.identity(t)
	if err != nil {
		t.Fatal(err)
	}
	if got.Claims.Sub != "alice" || !got.AuthTime.Equal(time.Unix(1_700_000_000, 0)) {
		t.Fatalf("identity %+v", got)
	}
	if strings.Count(got.IDToken.Reveal(), ".") != 2 {
		t.Fatal("no ID token")
	}
}

// Dex sends no auth_time: that is the zero time, not Unix 0, and the token's iat is told beside it.
func TestExchangeIdentityWithoutAuthTimeIsZeroTime(t *testing.T) {
	for name, extra := range map[string]map[string]any{"absent": nil, "null": {"auth_time": nil}} {
		r := newRig(t, nil)
		r.idp.SetClaims(oidctest.Claims{Sub: "alice", Groups: strs("g"), IDTokenExtra: extra})
		got, err := r.identity(t)
		if err != nil {
			t.Fatal(err)
		}
		if !got.AuthTime.IsZero() || time.Since(got.IssuedAt).Abs() > time.Minute {
			t.Errorf("%s: auth time %v", name, got.AuthTime)
		}
	}
}

// An auth_time that is not a number breaks no sign-in: only the delegation flow, which needs it,
// is told that it cannot be read.
func TestUnreadableAuthTimeDoesNotBreakSignIn(t *testing.T) {
	r := newRig(t, nil)
	r.idp.SetClaims(oidctest.Claims{Sub: "alice", Groups: strs("g"), IDTokenExtra: map[string]any{"auth_time": "yesterday"}})
	got, err := r.identity(t)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AuthTimeUnreadable || !got.AuthTime.IsZero() || got.Claims.Sub != "alice" {
		t.Errorf("identity: unreadable %v, auth time %v", got.AuthTimeUnreadable, got.AuthTime)
	}
	iss := r.idp.Issuer
	claims, err := r.prov.Exchange(context.Background(), app.OIDCExchangeInput{
		Code: kernel.NewSecret(r.code()), CodeVerifier: kernel.NewSecret(verifier), Nonce: kernel.NewSecret(nonce), Iss: &iss,
	})
	if err != nil || claims.Sub != "alice" {
		t.Fatalf("Exchange: %v %v", claims, err)
	}
}
