package infra_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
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

// Dex sends no auth_time: that is the zero time, which passes as fresh, not Unix 0, which would not.
func TestExchangeIdentityWithoutAuthTimeIsZeroTime(t *testing.T) {
	for name, extra := range map[string]map[string]any{"absent": nil, "null": {"auth_time": nil}} {
		r := newRig(t, nil)
		r.idp.SetClaims(oidctest.Claims{Sub: "alice", Groups: strs("g"), IDTokenExtra: extra})
		got, err := r.identity(t)
		if err != nil {
			t.Fatal(err)
		}
		if !got.AuthTime.IsZero() || !domain.FreshSignIn(got.AuthTime, time.Now()) {
			t.Errorf("%s: auth time %v", name, got.AuthTime)
		}
	}
}

func TestExchangeIdentityRefusesUnreadableAuthTime(t *testing.T) {
	r := newRig(t, nil)
	r.idp.SetClaims(oidctest.Claims{Sub: "alice", Groups: strs("g"), IDTokenExtra: map[string]any{"auth_time": "yesterday"}})
	_, err := r.identity(t)
	wantRejected(t, err)
}
