package app_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	idpIssuer    = "https://idp.example"
	stsIssuer    = "https://registry.example"
	janeSub      = "f:3c:jane"
	delegationID = "9d8c7b6a-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	txnHex       = "0123456789abcdef0123456789abcdef"
)

// debugLog keeps the module's operator-facing records.
type debugLog struct{ lines []string }

func (l *debugLog) Warn(msg string, args ...any) { l.lines = append(l.lines, fmt.Sprint(msg, args)) }

func (l *debugLog) Debug(msg string, args ...any) { l.lines = append(l.lines, fmt.Sprint(msg, args)) }

// onBehalfFixture is callFixture with calls on behalf of a person on, the person jane, and claims
// of agentID acting for her.
func onBehalfFixture() (*fixture, *fakeCallTokens, *domain.User) {
	f, v := callFixture()
	f.Deps.OnBehalf, f.Deps.PersonIssuer = true, idpIssuer
	f.Deps.MaxLoginAge = 24 * time.Hour
	now := f.Clock.Now()
	jane := &domain.User{
		ID: "jane-1", OIDCSub: janeSub, Name: "Jane", Role: domain.RoleAdmin,
		Kind: domain.KindPerson, Groups: []string{"eng"}, LastLoginAt: &now,
	}
	f.Store.users = append(f.Store.users, jane)
	v.Claims = domain.CallTokenClaims{
		Issuer: stsIssuer, Subject: otherAgentID, ClientID: agentID, JTI: "jti-1", KeyThumbprint: jkt,
		IssuedAt: now, ExpiresAt: now.Add(5 * time.Minute),
		Scope: "mcp:git", Groups: []string{"ops"}, Txn: txnHex,
		SubjectProfile: domain.SubjectProfileUser,
		Act:            []domain.CallTokenActor{{Issuer: stsIssuer, Subject: agentID, SubjectProfile: domain.SubjectProfileAgent}},
		IDP:            &domain.CallTokenIdentity{Issuer: idpIssuer, Subject: janeSub},
		Delegation:     delegationID,
	}
	trustOf(f).Snap.ResourceName = "mcp"
	return f, v, jane
}

func accountBySub(f *fixture, sub string) *domain.User {
	for _, u := range f.Store.users {
		if u.OIDCSub == sub {
			return u
		}
	}
	return nil
}

func TestCallTokenV2AutonomousIsTheSameAccount(t *testing.T) {
	run := func(edit func(*domain.CallTokenClaims)) (domain.Principal, []string) {
		f, v := scopedCall()
		f.Deps.OnBehalf, f.Deps.PersonIssuer = true, idpIssuer
		v.Claims.Issuer = stsIssuer
		edit(&v.Claims)
		p, err := authenticateCall(f)
		if err != nil {
			t.Fatal(err)
		}
		return p, writeOps(f)
	}
	v1, v1Writes := run(func(*domain.CallTokenClaims) {})
	v2, v2Writes := run(func(c *domain.CallTokenClaims) { c.SubjectProfile = domain.SubjectProfileAgent })
	if !reflect.DeepEqual(v1, v2) || !reflect.DeepEqual(v1Writes, v2Writes) {
		t.Fatalf("v1 = %+v %v, v2 = %+v %v", v1, v1Writes, v2, v2Writes)
	}
	if v2.OnBehalf != nil || v2.Txn != "" {
		t.Fatalf("principal = %+v", v2)
	}
	withTxn, _ := run(func(c *domain.CallTokenClaims) { c.Txn = txnHex })
	if withTxn.Txn != txnHex {
		t.Fatalf("Txn = %q", withTxn.Txn)
	}
}

func TestOnBehalfIsThePerson(t *testing.T) {
	f, _, jane := onBehalfFixture()

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	agent := accountBySub(f, "svc-agent-"+agentID)
	if agent == nil {
		t.Fatal("no account of the agent")
	}
	if p.UserID != jane.ID || p.Role != domain.RoleMember || p.Via != domain.ViaCallToken || p.TokenID != jkt || p.Txn != txnHex {
		t.Fatalf("principal = %+v", p)
	}
	if !reflect.DeepEqual(p.Groups, []string{"eng"}) || !reflect.DeepEqual(p.Sections, []string{"git"}) {
		t.Fatalf("groups = %v, sections = %v", p.Groups, p.Sections)
	}
	want := &domain.OnBehalf{AgentAccountID: agent.ID, AgentID: agentID, Delegation: delegationID}
	if !reflect.DeepEqual(p.OnBehalf, want) {
		t.Fatalf("on behalf = %+v, want %+v", p.OnBehalf, want)
	}
	wantAddressHits(t, f, 0)
}

// Two agents in the act chain: the presenter is the actor, the earlier one is the chain.
func TestOnBehalfKeepsTheEarlierAgentAsTheChain(t *testing.T) {
	f, v, _ := onBehalfFixture()
	v.Claims.Act = append(v.Claims.Act, domain.CallTokenActor{Issuer: stsIssuer, Subject: otherAgentID, SubjectProfile: domain.SubjectProfileAgent})

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if p.OnBehalf == nil || p.OnBehalf.AgentID != agentID || !reflect.DeepEqual(p.OnBehalf.Chain, []string{otherAgentID}) {
		t.Fatalf("on behalf = %+v", p.OnBehalf)
	}
}

func TestOnBehalfCreatesOnlyTheAgentAccount(t *testing.T) {
	f, _, _ := onBehalfFixture()

	if _, err := authenticateCall(f); err != nil {
		t.Fatal(err)
	}
	if got := writeOps(f); !reflect.DeepEqual(got, []string{"users.createManagedAgent"}) {
		t.Fatalf("writes = %v", got)
	}
	if len(f.Store.users) != 2 || accountBySub(f, "svc-agent-"+agentID) == nil {
		t.Fatalf("accounts = %d", len(f.Store.users))
	}
}

func TestOnBehalfSubNotUsed(t *testing.T) {
	f, v, jane := onBehalfFixture()
	other := agentAccount(otherAgentID)
	other.ID = "account-other"
	f.Store.users = append(f.Store.users, other)
	v.Claims.Subject = otherAgentID

	p, err := authenticateCall(f)
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != jane.ID || p.OnBehalf.AgentAccountID == other.ID {
		t.Fatalf("principal = %+v %+v", p, p.OnBehalf)
	}
}

// refusedOnBehalf authenticates and wants a refusal that is not counted; it returns it.
func refusedOnBehalf(t *testing.T, f *fixture) *domain.Error {
	t.Helper()
	_, err := authenticateCall(f)
	e := wantCode(t, err, domain.CodeInvalidToken)
	wantAddressHits(t, f, 0)
	return e
}

func TestOnBehalfOffIsTheGenericRefusalNotCounted(t *testing.T) {
	f, _, _ := onBehalfFixture()
	f.Deps.OnBehalf = false

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
	if got := writeOps(f); len(got) != 0 {
		t.Fatalf("writes = %v, want none", got)
	}
}

func TestOnBehalfUnknownPerson(t *testing.T) {
	f, v, _ := onBehalfFixture()
	v.Claims.IDP.Subject = "f:3c:john"

	e := refusedOnBehalf(t, f)
	if want := domain.RejectText(domain.RejectUnknownPerson, f.Deps.TokensURL); e.Challenge != want || want == "" {
		t.Fatalf("challenge = %q, want %q", e.Challenge, want)
	}
	if accountBySub(f, "f:3c:john") != nil || len(f.Store.users) != 2 {
		t.Fatalf("a person was created: %d accounts", len(f.Store.users))
	}
}

func TestOnBehalfOtherIssuerIsRefused(t *testing.T) {
	for _, c := range []struct{ name, configured, claimed string }{
		{"a trailing slash", idpIssuer, idpIssuer + "/"},
		{"no OIDC", "", idpIssuer},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, v, _ := onBehalfFixture()
			log := &debugLog{}
			f.Deps.Logger, f.Deps.PersonIssuer = log, c.configured
			v.Claims.IDP.Issuer = c.claimed

			_, err := authenticateCall(f)
			wantGenericInvalid(t, err)
			wantAddressHits(t, f, 0)
			if len(log.lines) != 1 || !strings.Contains(log.lines[0], "person_issuer_mismatch") {
				t.Fatalf("log = %v", log.lines)
			}
			if strings.Contains(log.lines[0], "idp.example") || strings.Contains(log.lines[0], janeSub) {
				t.Fatalf("a claim value in the log: %v", log.lines)
			}
		})
	}
}

func TestOnBehalfDisabledSuspendedTooOld(t *testing.T) {
	for _, c := range []struct {
		name      string
		set       func(f *fixture, u *domain.User)
		challenge domain.RejectReason
	}{
		{"disabled", func(_ *fixture, u *domain.User) { u.Disabled = true }, ""},
		{"suspended", func(f *fixture, u *domain.User) { now := f.Clock.Now(); u.AccessSuspendedAt = &now }, domain.RejectSuspended},
		{"login too old", func(f *fixture, u *domain.User) {
			at := f.Clock.Now().Add(-25 * time.Hour)
			u.LastLoginAt = &at
		}, domain.RejectLoginTooOld},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, _, jane := onBehalfFixture()
			c.set(f, jane)

			e := refusedOnBehalf(t, f)
			if want := domain.RejectText(c.challenge, f.Deps.TokensURL); e.Challenge != want {
				t.Fatalf("challenge = %q, want %q", e.Challenge, want)
			}
		})
	}
}

func TestOnBehalfPersonIsAServiceAccount(t *testing.T) {
	f, v, _ := onBehalfFixture()
	bot := agentAccount(otherAgentID)
	bot.ID = "account-bot"
	f.Store.users = append(f.Store.users, bot)
	v.Claims.IDP.Subject = bot.OIDCSub

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
}

func TestOnBehalfDisabledAgentAccountWins(t *testing.T) {
	f, _, _ := onBehalfFixture()
	agent := agentAccount(agentID)
	agent.Disabled = true
	f.Store.users = append(f.Store.users, agent)

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
}

func TestOnBehalfRefusedWhenTheAgentIsSuspended(t *testing.T) {
	t.Run("suspended", func(t *testing.T) {
		f, _, _ := onBehalfFixture()
		agentsOf(f).byID[agentID] = &domain.EcosystemAgent{AgentID: agentID, State: domain.AgentSuspended}

		_, err := authenticateCall(f)
		wantGenericInvalid(t, err)
		wantAddressHits(t, f, 0)
		if got := writeOps(f); len(got) != 0 {
			t.Fatalf("writes = %v, want none", got)
		}
	})
	t.Run("an agent earlier in the chain", func(t *testing.T) {
		f, v, _ := onBehalfFixture()
		v.Claims.Act = append(v.Claims.Act, domain.CallTokenActor{
			Issuer: stsIssuer, Subject: otherAgentID, SubjectProfile: domain.SubjectProfileAgent,
		})
		agentsOf(f).byID[otherAgentID] = &domain.EcosystemAgent{AgentID: otherAgentID, State: domain.AgentRetired}

		_, err := authenticateCall(f)
		wantGenericInvalid(t, err)
	})
	t.Run("threshold after iat", func(t *testing.T) {
		f, v, _ := onBehalfFixture()
		agentsOf(f).byID[agentID] = &domain.EcosystemAgent{
			AgentID: agentID, State: domain.AgentActive, NotBefore: v.Claims.IssuedAt.Add(time.Second),
		}

		if e := refusedOnBehalf(t, f); e.Challenge != domain.RejectText(domain.RejectExpired, f.Deps.TokensURL) {
			t.Fatalf("challenge = %q", e.Challenge)
		}
	})
}

func TestUnknownSubProfileIsNotCounted(t *testing.T) {
	f, v, _ := onBehalfFixture()
	v.Claims.SubjectProfile = "robot"

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
}

func TestAutonomousChainIsNotCounted(t *testing.T) {
	f, v := callFixture()
	v.Claims.Act = []domain.CallTokenActor{{Subject: agentID, SubjectProfile: domain.SubjectProfileAgent}}

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 0)
}

func TestDeepActIsCounted(t *testing.T) {
	f, v, _ := onBehalfFixture()
	for len(v.Claims.Act) <= domain.CallTokenMaxActorDepth {
		v.Claims.Act = append(v.Claims.Act, v.Claims.Act[0])
	}

	_, err := authenticateCall(f)
	wantGenericInvalid(t, err)
	wantAddressHits(t, f, 1)
}
