package app_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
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
	f.Deps.Trust = &fakeTrust{Snap: app.EcosystemSnapshot{
		Configured: true, Verifier: v, Link: domain.LinkView{State: domain.LinkLinked},
	}}
	f.Deps.EcosystemAgents = &fakeAgents{byID: map[string]*domain.EcosystemAgent{}}
	return f, v
}

func trustOf(f *fixture) *fakeTrust { return f.Deps.Trust.(*fakeTrust) } //nolint:forcetypeassert // set by callFixture

func agentsOf(f *fixture) *fakeAgents { return f.Deps.EcosystemAgents.(*fakeAgents) } //nolint:forcetypeassert // set by callFixture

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

func TestCallTokenTokenIDIsTheJTIWithoutCnf(t *testing.T) {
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

func TestCallTokenOnBehalfNeverActsAsTheAgent(t *testing.T) {
	f, v := callFixture()
	f.Store.users = append(f.Store.users, agentAccount(agentID))
	v.Claims.Subject, v.Claims.SubjectProfile = otherAgentID, domain.SubjectProfileUser
	v.Claims.Act = []domain.CallTokenActor{{Subject: agentID, SubjectProfile: domain.SubjectProfileAgent}}
	v.Claims.IDP = &domain.CallTokenIdentity{Issuer: "https://idp.example", Subject: "jane"}
	v.Claims.Delegation = otherAgentID

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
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

// scopedCall is callFixture with a token that names a section and the group ops.
func scopedCall() (*fixture, *fakeCallTokens) {
	f, v := callFixture()
	v.Claims.Scope, v.Claims.Groups = "mcp:git", []string{"ops"}
	trustOf(f).Snap.ResourceName = "mcp"
	return f, v
}

func writeOps(f *fixture) []string {
	out := []string{}
	for _, w := range f.Store.writes {
		out = append(out, w.Op)
	}
	return out
}

// wantAgentRecord checks the one record of action: no actor, the account as target.
func wantAgentRecord(t *testing.T, f *fixture, action, target string, meta map[string]any) {
	t.Helper()
	records := f.Audit.Actions(action)
	if len(records) != 1 {
		t.Fatalf("%s records = %d, want 1", action, len(records))
	}
	r := records[0]
	if r.ActorID != nil || r.Target == nil || *r.Target != target {
		t.Fatalf("record = %+v, want no actor and target %q", r, target)
	}
	if !reflect.DeepEqual(r.Meta, meta) {
		t.Fatalf("meta = %#v, want %#v", r.Meta, meta)
	}
}

func TestCallTokenCreatesTheManagedAccount(t *testing.T) {
	f, _ := scopedCall()

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Store.users) != 1 {
		t.Fatalf("accounts = %d, want 1", len(f.Store.users))
	}
	u := f.Store.users[0]
	if u.OIDCSub != "svc-agent-"+agentID || u.Name != "agent-"+agentID || !u.EcosystemManaged || u.Kind != domain.KindService {
		t.Fatalf("account = %+v", u)
	}
	if p.UserID != u.ID || p.Via != domain.ViaCallToken || p.TokenID != jkt {
		t.Fatalf("principal = %+v", p)
	}
	if !reflect.DeepEqual(p.Groups, []string{"ar:ops"}) || !reflect.DeepEqual(p.Sections, []string{"git"}) {
		t.Fatalf("groups = %v, sections = %v", p.Groups, p.Sections)
	}
	wantAgentRecord(t, f, "user.agent_provisioned", u.ID,
		map[string]any{"sub": "svc-agent-" + agentID, "agentId": agentID, "groups": []string{"ar:ops"}})
	if len(f.Audit.Recorded) != 0 {
		t.Fatalf("records outside a repository write: %v", f.Audit.recordedActions())
	}
	wantAddressHits(t, f, 0)
}

func TestCallTokenAdoptsAManualAccount(t *testing.T) {
	f, _ := scopedCall()
	manual, err := app.CreateServiceAccount(context.Background(), f.Deps,
		app.CreateServiceAccountInput{Name: "agent-" + agentID, Groups: []string{"ct-ops"}})
	if err != nil {
		t.Fatal(err)
	}

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	u := f.Store.users[0]
	if len(f.Store.users) != 1 || !u.EcosystemManaged || !reflect.DeepEqual(u.Groups, []string{"ct-ops"}) {
		t.Fatalf("account = %+v of %d", u, len(f.Store.users))
	}
	if p.UserID != manual.ID || !reflect.DeepEqual(p.Groups, []string{"ct-ops", "ar:ops"}) {
		t.Fatalf("principal = %+v", p)
	}
	wantAgentRecord(t, f, "user.agent_adopted", manual.ID,
		map[string]any{"sub": "svc-agent-" + agentID, "agentId": agentID, "groups": []string{"ar:ops"}})
}

func TestCallTokenRegroupsOnlyWhenGroupsChange(t *testing.T) {
	for _, c := range []struct {
		name    string
		account *domain.User
		first   string
	}{
		{"a new agent", nil, "users.createManagedAgent"},
		{"a manual account", agentAccount(agentID), "users.setEcosystemGroups"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, v := scopedCall()
			if c.account != nil {
				f.Store.users = append(f.Store.users, c.account)
			}
			for range 2 {
				if _, err := authenticateCall(f); err != nil {
					t.Fatal(err)
				}
			}
			if got := writeOps(f); !reflect.DeepEqual(got, []string{c.first}) {
				t.Fatalf("writes = %v, want one %s", got, c.first)
			}

			v.Claims.Groups = nil
			p, err := authenticateCall(f)
			if err != nil {
				t.Fatal(err)
			}
			if got := writeOps(f); !reflect.DeepEqual(got, []string{c.first, "users.setEcosystemGroups"}) {
				t.Fatalf("writes = %v", got)
			}
			if slices.Contains(p.Groups, "ar:ops") {
				t.Fatalf("groups = %v, want no ar:ops", p.Groups)
			}
			wantAgentRecord(t, f, "user.agent_groups_changed", f.Store.users[0].ID,
				map[string]any{"sub": "svc-agent-" + agentID, "added": []string{}, "removed": []string{"ar:ops"}})
		})
	}
}

// Every account refusal is the same generic invalid token, writes nothing and is not counted.
func TestCallTokenDisabledAccountWins(t *testing.T) {
	disabled := agentAccount(agentID)
	disabled.Disabled = true
	managed := agentAccount(agentID)
	managed.Disabled, managed.EcosystemManaged = true, true
	person := agentAccount(agentID)
	person.Kind = domain.KindPerson

	messages := map[string]bool{}
	for _, c := range []struct {
		name string
		user *domain.User
	}{
		{"a disabled manual account", disabled},
		{"a disabled managed account", managed},
		{"a person holds the sub", person},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, _ := scopedCall()
			f.Store.users = append(f.Store.users, c.user)
			_, err := authenticateCall(f)
			messages[wantGenericInvalid(t, err)] = true
			if got := writeOps(f); len(got) != 0 {
				t.Fatalf("writes = %v, want none", got)
			}
			wantAddressHits(t, f, 0)
		})
	}
	if !reflect.DeepEqual(messages, map[string]bool{"invalid token": true}) {
		t.Fatalf("messages = %v", messages)
	}
}

// lostRace is a user store where another request inserts winner (nil: nobody) between the lookup
// and CreateManagedAgent.
type lostRace struct {
	app.UserRepository
	s      *store
	winner *domain.User
}

func (r lostRace) CreateManagedAgent(context.Context, app.NewManagedAgent, app.AuditFor[domain.User]) (domain.User, bool, error) {
	if r.winner != nil {
		r.s.users = append(r.s.users, r.winner)
	}
	return domain.User{}, false, nil
}

func TestCallTokenCreateRaceUsesTheWinner(t *testing.T) {
	f, _ := scopedCall()
	winner := agentAccount(agentID)
	winner.EcosystemManaged, winner.EcosystemGroups = true, []string{"ar:ops"}
	f.Deps.Users = lostRace{UserRepository: f.Deps.Users, s: f.Store, winner: winner}

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != winner.ID || !slices.Contains(p.Groups, "ar:ops") {
		t.Fatalf("principal = %+v", p)
	}
	if got := writeOps(f); len(got) != 0 {
		t.Fatalf("writes = %v, want none", got)
	}
}

// An account that is taken at the insert and gone at the second lookup is refused, not retried.
func TestCallTokenCreateRaceWithoutAWinnerIsInvalid(t *testing.T) {
	f, _ := scopedCall()
	f.Deps.Users = lostRace{UserRepository: f.Deps.Users, s: f.Store}

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
}

// disabledMeanwhile is a user store where the account is disabled before the write of its groups.
type disabledMeanwhile struct {
	app.UserRepository
	s *store
}

func (r disabledMeanwhile) SetEcosystemGroups(_ context.Context, id string, _ []string, _ []kernel.AuditEntry) (*domain.User, error) {
	r.s.userByID(id).Disabled = true
	return nil, nil
}

func TestCallTokenAccountDisabledBeforeTheWriteIsInvalid(t *testing.T) {
	f, _ := scopedCall()
	f.Store.users = append(f.Store.users, agentAccount(agentID))
	f.Deps.Users = disabledMeanwhile{UserRepository: f.Deps.Users, s: f.Store}

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
}

func TestCallTokenWriteErrorPropagates(t *testing.T) {
	for _, c := range []struct {
		name    string
		account *domain.User
	}{
		{"create", nil},
		{"adopt", agentAccount(agentID)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, _ := scopedCall()
			if c.account != nil {
				f.Store.users = append(f.Store.users, c.account)
			}
			f.Audit.Fail = errBoom
			if _, err := authenticateCall(f); !errors.Is(err, errBoom) {
				t.Fatalf("err = %v, want the store's", err)
			}
			wantAddressHits(t, f, 0)
		})
	}
}

// secondLookupFails is lostRace whose lookup after the lost insert fails.
type secondLookupFails struct {
	app.UserRepository
	lookups *int
}

func (r secondLookupFails) FindBySub(context.Context, string) (*domain.User, error) {
	if *r.lookups++; *r.lookups > 1 {
		return nil, errBoom
	}
	return nil, nil
}

func (secondLookupFails) CreateManagedAgent(context.Context, app.NewManagedAgent, app.AuditFor[domain.User]) (domain.User, bool, error) {
	return domain.User{}, false, nil
}

func TestCallTokenSecondLookupErrorPropagates(t *testing.T) {
	f, _ := scopedCall()
	f.Deps.Users = secondLookupFails{UserRepository: f.Deps.Users, lookups: new(int)}

	if _, err := authenticateCall(f); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want the store's", err)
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

// writtenMeanwhile is a user store where another request writes the same groups before this one:
// the account agrees and this write changes nothing. disable also disables it then.
type writtenMeanwhile struct {
	app.UserRepository
	s       *store
	disable bool
}

func (r writtenMeanwhile) SetEcosystemGroups(_ context.Context, id string, groups []string, _ []kernel.AuditEntry) (*domain.User, error) {
	u := r.s.userByID(id)
	u.EcosystemManaged, u.EcosystemGroups, u.Disabled = true, groups, r.disable
	return nil, nil
}

func TestCallTokenUnchangedWriteStillBuildsThePrincipal(t *testing.T) {
	f, _ := scopedCall()
	manual := agentAccount(agentID)
	f.Store.users = append(f.Store.users, manual)
	f.Deps.Users = writtenMeanwhile{UserRepository: f.Deps.Users, s: f.Store}

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != manual.ID || !slices.Contains(p.Groups, "ar:ops") {
		t.Fatalf("principal = %+v", p)
	}
	if got := writeOps(f); len(got) != 0 {
		t.Fatalf("writes = %v, want none", got)
	}
}

func TestCallTokenRefusedByFeedState(t *testing.T) {
	for _, state := range []domain.AgentState{domain.AgentSuspended, domain.AgentRetired} {
		t.Run(string(state), func(t *testing.T) {
			f, _ := scopedCall()
			agentsOf(f).byID[agentID] = &domain.EcosystemAgent{AgentID: agentID, State: state}
			if len(f.Store.users) != 0 {
				t.Fatal("an account before the call")
			}

			_, err := authenticateCall(f)
			if got := wantGenericInvalid(t, err); got != "invalid token" {
				t.Fatalf("message = %q", got)
			}
			if len(f.Store.users) != 0 || len(writeOps(f)) != 0 {
				t.Fatalf("accounts = %d, writes = %v, want none", len(f.Store.users), writeOps(f))
			}
			wantAddressHits(t, f, 0)
		})
	}
}

func TestCallTokenRenewedAfterNotBefore(t *testing.T) {
	// The answer to an expired token, which a renewed one must be answered like.
	expired := func() (*domain.Error, string) {
		f, _ := scopedCall()
		f.Clock.Advance(5*time.Minute + domain.CallTokenLeeway + time.Second)
		_, err := authenticateCall(f)
		e := wantCode(t, err, domain.CodeInvalidToken)
		return e, e.Challenge
	}
	want, challenge := expired()
	for _, c := range []struct {
		name string
		set  func(f *fixture, notBefore time.Time)
	}{
		{"the agent's", func(f *fixture, nb time.Time) {
			agentsOf(f).byID[agentID] = &domain.EcosystemAgent{AgentID: agentID, State: domain.AgentActive, NotBefore: nb}
		}},
		{"the link's", func(f *fixture, nb time.Time) { trustOf(f).Snap.Link.NotBefore = nb }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, v := scopedCall()
			c.set(f, v.Claims.IssuedAt.Add(time.Second))
			_, err := authenticateCall(f)
			e := wantCode(t, err, domain.CodeInvalidToken)
			if e.Challenge != challenge || e.Error() != want.Error() || challenge == "" {
				t.Fatalf("answer = %q %q, want as expired %q %q", e.Error(), e.Challenge, want.Error(), challenge)
			}
			if len(f.Store.users) != 0 {
				t.Fatal("an account for a refused token")
			}
			wantAddressHits(t, f, 0)

			c.set(f, v.Claims.IssuedAt)
			if _, err := authenticateCall(f); err != nil {
				t.Fatalf("a token issued at not_before: %v", err)
			}
		})
	}
}

func TestCallTokenLinkNotUsable(t *testing.T) {
	for _, c := range []struct {
		state    domain.LinkState
		verifier bool
	}{
		{domain.LinkRefused, true},
		{domain.LinkRefused, false},
		{domain.LinkUnlinked, false},
		{domain.LinkLinking, false},
	} {
		t.Run(fmt.Sprintf("%s verifier=%v", c.state, c.verifier), func(t *testing.T) {
			f, v := scopedCall()
			trustOf(f).Snap.Link.State = c.state
			if !c.verifier {
				trustOf(f).Snap.Verifier = nil
			}
			v.Err = app.ErrCallTokenInvalid

			_, err := authenticateCall(f)
			if got := wantGenericInvalid(t, err); got != "invalid token" {
				t.Fatalf("message = %q", got)
			}
			wantAddressHits(t, f, 0)
			if len(f.Store.users) != 0 {
				t.Fatal("an account for a refused token")
			}
		})
	}
}

func TestCallTokenOffIsCounted(t *testing.T) {
	f, _ := scopedCall()
	trustOf(f).Snap = app.EcosystemSnapshot{}

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 1)
}

func TestCallTokenNoTrustIs503(t *testing.T) {
	f, _ := scopedCall()
	trustOf(f).Err = errBoom

	_, err := authenticateCall(f)
	_ = wantCode(t, err, domain.CodeCallTokenIssuerUnavailable)
	wantAddressHits(t, f, 0)
}

func TestCallTokenAgentReadFails(t *testing.T) {
	f, _ := scopedCall()
	agentsOf(f).err = errBoom

	if _, err := authenticateCall(f); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want the store's", err)
	}
	if len(f.Store.users) != 0 {
		t.Fatal("an account without the agent's state")
	}
}
