package app_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	agentID      = "0b6f2c1e-8d3a-4f7b-9c2d-1a2b3c4d5e6f"
	otherAgentID = "7a1d9e42-5b0c-4c8e-a3f1-6e5d4c3b2a19"
	callToken    = "header.payload.signature"
	callIP       = "203.0.113.9"
)

var jkt = strings.Repeat("k", 43)

// callFixture has a verifier that answers with good claims of agentID and that agent's service
// account.
func callFixture() (*fixture, *fakeCallTokens) {
	f := newFixture()
	now := f.Clock.Now()
	v := &fakeCallTokens{Claims: domain.CallTokenClaims{
		Subject: agentID, ClientID: agentID, JTI: "jti-1", KeyThumbprint: jkt,
		IssuedAt: now, ExpiresAt: now.Add(5 * time.Minute),
	}}
	f.Deps.CallTokens = v
	return f, v
}

func agentAccount(id string) *domain.User {
	return &domain.User{
		ID: "account-1", OIDCSub: "svc-agent-" + id, Name: "agent-" + id, Role: domain.RoleMember,
		Kind: domain.KindService, Groups: []string{"ops"}, LocalGroups: []string{"local:bots"},
	}
}

func authenticateCall(f *fixture) (domain.Principal, error) {
	return app.AuthenticateCallToken(context.Background(), f.Deps, callToken, callIP)
}

func wantAddressHits(t *testing.T, f *fixture, n int) {
	t.Helper()
	if len(f.TokenLimiter.Hits) != n {
		t.Fatalf("limiter hits = %v, want %d", f.TokenLimiter.Hits, n)
	}
	for _, key := range f.TokenLimiter.Hits {
		if key != callIP {
			t.Fatalf("limiter key = %q, want the client address", key)
		}
	}
}

func wantGenericInvalid(t *testing.T, err error) string {
	t.Helper()
	e := wantCode(t, err, domain.CodeInvalidToken)
	if e.Challenge != "" {
		t.Fatalf("challenge = %q, want none", e.Challenge)
	}
	return e.Error()
}

func TestCallTokenBecomesTheServiceAccountPrincipal(t *testing.T) {
	f, v := callFixture()
	f.Store.users = append(f.Store.users, agentAccount(agentID))

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != "account-1" || p.Via != domain.ViaCallToken || p.TokenID != jkt {
		t.Fatalf("principal = %+v", p)
	}
	if want := []string{"ops", "local:bots"}; !reflect.DeepEqual(p.Groups, want) {
		t.Fatalf("groups = %v, want %v", p.Groups, want)
	}
	if !reflect.DeepEqual(v.Got, []string{callToken}) {
		t.Fatal("the verifier did not get the presented value once")
	}
	wantAddressHits(t, f, 0)
}

func TestCallTokenWithoutCnfIsIdentifiedByItsJTI(t *testing.T) {
	f, v := callFixture()
	v.Claims.KeyThumbprint = ""
	f.Store.users = append(f.Store.users, agentAccount(agentID))

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if p.TokenID != "jti-1" {
		t.Fatalf("TokenID = %q, want the jti", p.TokenID)
	}
}

func TestCallTokenOffIsTheGenericRefusal(t *testing.T) {
	f := newFixture()
	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 1)
}

func TestCallTokenInvalidIsCounted(t *testing.T) {
	f, v := callFixture()
	v.Err = app.ErrCallTokenInvalid

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 1)

	f.TokenLimiter.Deny, f.TokenLimiter.RetryAfter = true, 17
	_, err = authenticateCall(f)
	if e := wantCode(t, err, domain.CodeRateLimited); e.RetryAfterSec != 17 {
		t.Fatalf("RetryAfterSec = %d, want 17", e.RetryAfterSec)
	}
}

func TestCallTokenIssuerUnavailableIsNotCounted(t *testing.T) {
	f, v := callFixture()
	v.Err = app.ErrCallTokenUnavailable

	_, err := authenticateCall(f)
	_ = wantCode(t, err, domain.CodeCallTokenIssuerUnavailable)
	wantAddressHits(t, f, 0)
}

func TestCallTokenExpiredIsNotCounted(t *testing.T) {
	f, _ := callFixture()
	f.Store.users = append(f.Store.users, agentAccount(agentID))
	f.Clock.Advance(5*time.Minute + domain.CallTokenLeeway + time.Second)

	_, err := authenticateCall(f)
	if e := wantCode(t, err, domain.CodeInvalidToken); e.Challenge != "token expired" {
		t.Fatalf("challenge = %q, want %q", e.Challenge, "token expired")
	}
	wantAddressHits(t, f, 0)
}

func TestCallTokenBadClaimsAreCounted(t *testing.T) {
	f, v := callFixture()
	f.Store.users = append(f.Store.users, agentAccount(agentID))
	v.Claims.ClientID = otherAgentID

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 1)
}

func TestCallTokenWithoutAccountIsInvalid(t *testing.T) {
	person := agentAccount(agentID)
	person.Kind = domain.KindPerson
	disabled := agentAccount(agentID)
	disabled.Disabled = true

	messages := map[string]bool{}
	for _, c := range []struct {
		name string
		user *domain.User
	}{
		{"no user", nil},
		{"a person", person},
		{"a disabled service account", disabled},
		{"another agent's account", agentAccount(otherAgentID)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, _ := callFixture()
			if c.user != nil {
				f.Store.users = append(f.Store.users, c.user)
			}
			_, err := authenticateCall(f)
			messages[wantGenericInvalid(t, err)] = true
			wantAddressHits(t, f, 0)
		})
	}
	if len(messages) != 1 {
		t.Fatalf("messages differ: %v", messages)
	}
}

func TestCallTokenPrincipalIsStableAcrossTokens(t *testing.T) {
	f, v := callFixture()
	f.Store.users = append(f.Store.users, agentAccount(agentID))

	first, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	f.Clock.Advance(10 * time.Minute)
	v.Claims.JTI = "jti-2"
	v.Claims.IssuedAt = f.Clock.Now()
	v.Claims.ExpiresAt = f.Clock.Now().Add(15 * time.Minute)
	second, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("principals differ: %+v, %+v", first, second)
	}
}

// brokenSubLookup is a user store whose FindBySub fails.
type brokenSubLookup struct{ app.UserRepository }

func (brokenSubLookup) FindBySub(context.Context, string) (*domain.User, error) {
	return nil, errBoom
}

func TestCallTokenStoreErrorPropagates(t *testing.T) {
	f, _ := callFixture()
	f.Deps.Users = brokenSubLookup{f.Deps.Users}

	_, err := authenticateCall(f)
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want the store's", err)
	}
	if _, ok := domain.AsError(err); ok {
		t.Fatal("a store error must not become a domain refusal")
	}
	wantAddressHits(t, f, 0)
}
