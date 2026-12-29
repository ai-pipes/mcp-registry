package domain_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const agentID = "6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a4b"

var callTokenNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

const (
	personUUID     = "1a2b3c4d-5e6f-4071-8293-a4b5c6d7e8f9"
	delegationUUID = "9f8e7d6c-5b4a-4392-8170-0f1e2d3c4b5a"
	innerAgentID   = "7a1d9e42-5b0c-4c8e-a3f1-6e5d4c3b2a19"
	registryIssuer = "https://registry.example"
	personIssuer   = "https://idp.example/realms/corp"
)

func validCallToken() domain.CallTokenClaims {
	return domain.CallTokenClaims{
		Issuer:        registryIssuer,
		Subject:       agentID,
		ClientID:      agentID,
		JTI:           "j1",
		KeyThumbprint: "abcdefghijklmnopqrstuvwxyzABCDEFGH0123456-_",
		IssuedAt:      callTokenNow.Add(-time.Minute),
		ExpiresAt:     callTokenNow.Add(4 * time.Minute),
	}
}

func validV2Autonomous() domain.CallTokenClaims {
	c := validCallToken()
	c.SubjectProfile = "ai_agent"
	return c
}

func agentActor(id string) domain.CallTokenActor {
	return domain.CallTokenActor{Issuer: registryIssuer, Subject: id, SubjectProfile: "ai_agent"}
}

func validOnBehalf() domain.CallTokenClaims {
	c := validCallToken()
	c.Subject = personUUID
	c.SubjectProfile = "user"
	c.Act = []domain.CallTokenActor{agentActor(agentID)}
	c.IDP = &domain.CallTokenIdentity{Issuer: personIssuer, Subject: "f:3c:jane"}
	c.Delegation = delegationUUID
	return c
}

// accepted judges c and reports whether it is read without a fault.
func accepted(c domain.CallTokenClaims) bool {
	_, fault := domain.JudgeCallTokenClaims(c, callTokenNow)
	return fault == domain.FaultNone
}

func judge(t *testing.T, c domain.CallTokenClaims) domain.CallTokenReading {
	t.Helper()
	r, fault := domain.JudgeCallTokenClaims(c, callTokenNow)
	if fault != domain.FaultNone {
		t.Fatalf("fault = %v, want none", fault)
	}
	return r
}

func TestJudgeV1IsAutonomous(t *testing.T) {
	want := domain.CallTokenReading{
		Mode: domain.CallAutonomous, AgentID: agentID, AccountSub: "svc-agent-" + agentID,
		Agents: []string{agentID},
	}
	if got := judge(t, validCallToken()); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	byName, err := domain.ServiceSub("agent-" + agentID)
	if err != nil || byName != want.AccountSub {
		t.Fatalf("ServiceSub = %q, %v, want %q", byName, err, want.AccountSub)
	}
}

func TestJudgeV2AutonomousIsTheSameReading(t *testing.T) {
	if got := judge(t, validV2Autonomous()); !reflect.DeepEqual(got, judge(t, validCallToken())) {
		t.Fatalf("got %+v", got)
	}
}

func TestJudgeOnBehalf(t *testing.T) {
	want := domain.CallTokenReading{
		Mode: domain.CallOnBehalf, AgentID: agentID, AccountSub: "svc-agent-" + agentID,
		Agents: []string{agentID}, PersonIssuer: personIssuer, PersonSub: "f:3c:jane",
		Delegation: delegationUUID,
	}
	if got := judge(t, validOnBehalf()); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestJudgeOnBehalfChain(t *testing.T) {
	c := validOnBehalf()
	c.Act = append(c.Act, agentActor(innerAgentID))
	r := judge(t, c)
	if got := r.Agents; !reflect.DeepEqual(got, []string{agentID, innerAgentID}) {
		t.Fatalf("got %+v", got)
	}
	if got := r.Chain; !reflect.DeepEqual(got, []string{innerAgentID}) {
		t.Fatalf("got %+v", got)
	}
	// An agent that appears twice is judged once; the chain keeps the path as issued.
	c.Act = append(c.Act, agentActor(agentID))
	r = judge(t, c)
	if got := r.Agents; !reflect.DeepEqual(got, []string{agentID, innerAgentID}) {
		t.Fatalf("got %+v", got)
	}
	if got := r.Chain; !reflect.DeepEqual(got, []string{innerAgentID, agentID}) {
		t.Fatalf("got %+v", got)
	}
}

func actChain(depth int) []domain.CallTokenActor {
	act := []domain.CallTokenActor{agentActor(agentID)}
	for len(act) < depth {
		act = append(act, agentActor(innerAgentID))
	}
	return act
}

func TestJudgeAcceptsTheActDepthLimit(t *testing.T) {
	c := validOnBehalf()
	c.Act = actChain(domain.CallTokenMaxActorDepth)
	judge(t, c)
}

func TestJudgeCopiesTxnAndAcceptsParentJTI(t *testing.T) {
	c := validOnBehalf()
	c.Txn, c.ParentJTI = "0123456789abcdef0123456789abcdef", "parent-1"
	if got := judge(t, c).Txn; got != c.Txn {
		t.Fatalf("Txn = %q", got)
	}
	a := validV2Autonomous()
	a.Txn = c.Txn
	if got := judge(t, a).Txn; got != c.Txn {
		t.Fatalf("autonomous Txn = %q", got)
	}
}

func TestJudgeRefuses(t *testing.T) {
	type change = func(*domain.CallTokenClaims)
	actor := func(set func(*domain.CallTokenActor)) change {
		return func(c *domain.CallTokenClaims) { set(&c.Act[0]) }
	}
	txn := func(s string) change { return func(c *domain.CallTokenClaims) { c.Txn = s } }
	idp := func(iss, sub string) change {
		return func(c *domain.CallTokenClaims) { c.IDP = &domain.CallTokenIdentity{Issuer: iss, Subject: sub} }
	}
	cases := []struct {
		name   string
		claims func() domain.CallTokenClaims
		change change
		want   domain.CallTokenFault
	}{
		{"unknown sub_profile", validCallToken, func(c *domain.CallTokenClaims) { c.SubjectProfile = "robot" }, domain.FaultUnsupported},
		{"autonomous with act", validV2Autonomous, func(c *domain.CallTokenClaims) { c.Act = actChain(1) }, domain.FaultUnsupported},
		{"v1 with act", validCallToken, func(c *domain.CallTokenClaims) { c.Act = actChain(1) }, domain.FaultUnsupported},
		{"autonomous other client_id", validV2Autonomous, func(c *domain.CallTokenClaims) { c.ClientID = innerAgentID }, domain.FaultClaims},
		{"autonomous with idp", validV2Autonomous, idp(personIssuer, "x"), domain.FaultClaims},
		{"autonomous with delegation", validV2Autonomous, func(c *domain.CallTokenClaims) { c.Delegation = delegationUUID }, domain.FaultClaims},
		{"no act", validOnBehalf, func(c *domain.CallTokenClaims) { c.Act = nil }, domain.FaultClaims},
		{"act too deep", validOnBehalf, func(c *domain.CallTokenClaims) { c.Act = actChain(6) }, domain.FaultClaims},
		{"outermost actor is not the client", validOnBehalf, actor(func(a *domain.CallTokenActor) { a.Subject = innerAgentID }), domain.FaultClaims},
		{"actor of another issuer", validOnBehalf, actor(func(a *domain.CallTokenActor) { a.Issuer = "https://other.example" }), domain.FaultClaims},
		{"actor not a uuid", validOnBehalf, func(c *domain.CallTokenClaims) { c.Act = append(c.Act, agentActor("bob")) }, domain.FaultClaims},
		{"actor not an agent", validOnBehalf, actor(func(a *domain.CallTokenActor) { a.SubjectProfile = "user" }), domain.FaultClaims},
		{"client_id not a uuid", validOnBehalf, func(c *domain.CallTokenClaims) { c.ClientID, c.Act = "bob", []domain.CallTokenActor{agentActor("bob")} }, domain.FaultClaims},
		{"sub not a uuid", validOnBehalf, func(c *domain.CallTokenClaims) { c.Subject = "jane" }, domain.FaultClaims},
		{"no idp", validOnBehalf, func(c *domain.CallTokenClaims) { c.IDP = nil }, domain.FaultClaims},
		{"empty idp.iss", validOnBehalf, idp("", "x"), domain.FaultClaims},
		{"empty idp.sub", validOnBehalf, idp(personIssuer, ""), domain.FaultClaims},
		{"idp.sub too long", validOnBehalf, idp(personIssuer, strings.Repeat("a", 256)), domain.FaultClaims},
		{"idp.sub with a space", validOnBehalf, idp(personIssuer, "a b"), domain.FaultClaims},
		{"idp.sub with a newline", validOnBehalf, idp(personIssuer, "a\n"), domain.FaultClaims},
		{"no delegation", validOnBehalf, func(c *domain.CallTokenClaims) { c.Delegation = "" }, domain.FaultClaims},
		{"delegation not canonical", validOnBehalf, func(c *domain.CallTokenClaims) { c.Delegation = strings.ToUpper(delegationUUID) }, domain.FaultClaims},
		{"txn too short", validOnBehalf, txn(strings.Repeat("a", 31)), domain.FaultClaims},
		{"txn upper case", validOnBehalf, txn(strings.Repeat("A", 32)), domain.FaultClaims},
		{"txn not hex", validV2Autonomous, txn(strings.Repeat("g", 32)), domain.FaultClaims},
		{"bad parent_jti", validOnBehalf, func(c *domain.CallTokenClaims) { c.ParentJTI = "a b" }, domain.FaultClaims},
		{"on behalf expired before iat", validOnBehalf, func(c *domain.CallTokenClaims) { c.ExpiresAt = c.IssuedAt }, domain.FaultClaims},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.claims()
			tc.change(&c)
			r, fault := domain.JudgeCallTokenClaims(c, callTokenNow)
			if fault != tc.want {
				t.Fatalf("fault = %v, want %v", fault, tc.want)
			}
			if got := r; !reflect.DeepEqual(got, domain.CallTokenReading{}) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestJudgeAcceptsTheLongestPersonSub(t *testing.T) {
	c := validOnBehalf()
	c.IDP.Subject = strings.Repeat("a", 255)
	judge(t, c)
}

func TestCallTokenSubRefuses(t *testing.T) {
	subject := func(s string) func(*domain.CallTokenClaims) {
		return func(c *domain.CallTokenClaims) { c.Subject, c.ClientID = s, s }
	}
	jkt := func(s string) func(*domain.CallTokenClaims) {
		return func(c *domain.CallTokenClaims) { c.KeyThumbprint = s }
	}
	base := validCallToken().KeyThumbprint
	cases := map[string]func(*domain.CallTokenClaims){
		"uppercase UUID":          subject("6F1C2A3B-4D5E-4F60-8A7B-9C0D1E2F3A4B"),
		"urn prefix":              subject("urn:uuid:" + agentID),
		"braces":                  subject("{" + agentID + "}"),
		"no hyphens":              subject("6f1c2a3b4d5e4f608a7b9c0d1e2f3a4b"),
		"hex in a hyphen's place": subject("6f1c2a3b04d5e-4f60-8a7b-9c0d1e2f3a4b"),
		"hyphen in a hex place":   subject("6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a-b"),
		"not hex":                 subject("6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a4g"),
		"empty sub":               subject(""),
		"client_id differs": func(c *domain.CallTokenClaims) {
			c.ClientID = "00000000-0000-0000-0000-000000000000"
		},
		"empty jti":       func(c *domain.CallTokenClaims) { c.JTI = "" },
		"jkt of 42":       jkt(base[:42]),
		"jkt of 44":       jkt(base + "a"),
		"jkt with plus":   jkt(base[:42] + "+"),
		"jkt with equals": jkt(base[:42] + "="),
		"iat too far ahead": func(c *domain.CallTokenClaims) {
			c.IssuedAt = callTokenNow.Add(31 * time.Second)
		},
		"lifetime too long": func(c *domain.CallTokenClaims) {
			c.ExpiresAt = c.IssuedAt.Add(60*time.Minute + time.Second)
		},
		"exp equals iat": func(c *domain.CallTokenClaims) { c.ExpiresAt = c.IssuedAt },
		"exp before iat": func(c *domain.CallTokenClaims) { c.ExpiresAt = c.IssuedAt.Add(-time.Second) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			c := validCallToken()
			change(&c)
			if _, fault := domain.JudgeCallTokenClaims(c, callTokenNow); fault != domain.FaultClaims {
				t.Fatalf("fault = %v, want FaultClaims", fault)
			}
		})
	}
}

func TestCallTokenSubAcceptsTheBounds(t *testing.T) {
	cases := map[string]func(*domain.CallTokenClaims){
		"iat at the leeway": func(c *domain.CallTokenClaims) {
			c.IssuedAt = callTokenNow.Add(30 * time.Second)
		},
		"longest lifetime": func(c *domain.CallTokenClaims) {
			c.ExpiresAt = c.IssuedAt.Add(60 * time.Minute)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			c := validCallToken()
			change(&c)
			if ok := accepted(c); !ok {
				t.Fatal("refused")
			}
		})
	}
}

func TestCallTokenSubWithoutCnfNeedsAJTI(t *testing.T) {
	c := validCallToken()
	c.KeyThumbprint = ""
	if ok := accepted(c); !ok {
		t.Fatal("a token without cnf is refused")
	}
	if got := domain.CallTokenID(c); got != c.JTI {
		t.Fatalf("CallTokenID = %q, want the jti", got)
	}
	for _, jti := range []string{"", strings.Repeat("a", 129), "a b", "é"} {
		c.JTI = jti
		if ok := accepted(c); ok {
			t.Errorf("jti %q accepted", jti)
		}
	}
	c = validCallToken()
	c.KeyThumbprint = "short"
	if ok := accepted(c); ok {
		t.Fatal("a malformed cnf.jkt is accepted")
	}
}

// The jti is judged whether or not the token has a cnf, up to its bounds.
func TestCallTokenSubJTIBounds(t *testing.T) {
	c := validCallToken()
	for _, jti := range []string{"!", "~", strings.Repeat("a", domain.CallTokenJTIMax)} {
		c.JTI = jti
		if ok := accepted(c); !ok {
			t.Errorf("jti %q refused", jti)
		}
	}
	for _, jti := range []string{"a\x7f", "a\n"} {
		c.JTI = jti
		if ok := accepted(c); ok {
			t.Errorf("jti %q accepted", jti)
		}
	}
}

func TestCallTokenIDPrefersTheKey(t *testing.T) {
	c := validCallToken()
	if got := domain.CallTokenID(c); got != c.KeyThumbprint {
		t.Fatalf("CallTokenID = %q, want the cnf.jkt", got)
	}
}

func TestCallTokenExpired(t *testing.T) {
	cases := map[time.Duration]bool{
		-31 * time.Second: true,
		-30 * time.Second: false,
		time.Second:       false,
	}
	for offset, want := range cases {
		c := validCallToken()
		c.ExpiresAt = callTokenNow.Add(offset)
		if got := domain.CallTokenExpired(c, callTokenNow); got != want {
			t.Errorf("CallTokenExpired(exp = now%+v) = %v, want %v", offset, got, want)
		}
	}
}

func TestViaCallTokenValue(t *testing.T) {
	if got := string(domain.ViaCallToken); got != "call_token" {
		t.Fatalf("ViaCallToken = %q", got)
	}
}
