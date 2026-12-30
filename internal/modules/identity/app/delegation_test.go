package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	dlgConsentURI = ecoIssuer + "/consent/cr-1"
	dlgIDToken    = "header.payload-of-alice.signature" //nolint:gosec // G101: not a token
	dlgID         = "3d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f04"
)

// answer is one scripted answer of the fake token service.
type answer struct {
	a   app.ExchangeAnswer
	err error
}

// stsRegistry is the fake registry with a scripted token service. Every call is kept as a line.
type stsRegistry struct {
	*fakeBridgeRegistry
	idToken, poll, delegation []answer
	calls                     []string
	sawIDToken                string
}

func next(q *[]answer) (app.ExchangeAnswer, error) {
	if len(*q) == 0 {
		return app.ExchangeAnswer{}, errors.New("no answer scripted")
	}
	a := (*q)[0]
	*q = (*q)[1:]
	return a.a, a.err
}

func (r *stsRegistry) ExchangeIDToken(_ context.Context, _ app.BridgeCredentials, tok kernel.Secret, agentID string, skills []string) (app.ExchangeAnswer, error) {
	r.sawIDToken = tok.Reveal()
	r.calls = append(r.calls, "id_token "+agentID+" "+strings.Join(skills, ","))
	return next(&r.idToken)
}

func (r *stsRegistry) PollConsent(_ context.Context, _ app.BridgeCredentials, id, agentID, scope, txn, tp string) (app.ExchangeAnswer, error) {
	r.calls = append(r.calls, strings.Join([]string{"poll", id, agentID, scope, txn, tp}, " "))
	return next(&r.poll)
}

func (r *stsRegistry) ExchangeDelegation(_ context.Context, _ app.BridgeCredentials, id, agentID, skill, txn, tp string) (app.ExchangeAnswer, error) {
	r.calls = append(r.calls, strings.Join([]string{"delegation", id, agentID, skill, txn, tp}, " "))
	return next(&r.delegation)
}

func issued(token, delegationID string) answer {
	return answer{a: app.ExchangeAnswer{
		Token: kernel.NewSecret(token), JTI: "jti-" + token, ExpiresAt: time.Unix(60, 0), DelegationID: delegationID,
	}}
}

func refusedSTS(code, reason string) answer {
	return answer{a: app.ExchangeAnswer{Refusal: &app.STSRefusal{Code: code, Reason: reason}}}
}

func consentAsked(uri string) answer {
	return answer{a: app.ExchangeAnswer{Refusal: &app.STSRefusal{
		Code: "consent_required", Reason: "consent_pending", ConsentRequestID: "cr-1", ConsentURI: uri, Interval: 5, ExpiresIn: 600,
	}}}
}

func unreachable() answer {
	return answer{err: &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: "timeout"}}
}

type fakeDelegations struct {
	s    *store
	byID map[string]string
}

func (f *fakeDelegations) Get(_ context.Context, userID string) (string, bool, error) {
	id, ok := f.byID[userID]
	return id, ok, nil
}

func (f *fakeDelegations) Put(_ context.Context, userID, id string, audit []kernel.AuditEntry) error {
	f.byID[userID] = id
	return f.s.commit("delegation.put", audit)
}

func (f *fakeDelegations) Forget(_ context.Context, userID, id string, audit []kernel.AuditEntry) error {
	if f.byID[userID] != id {
		return nil
	}
	delete(f.byID, userID)
	return f.s.commit("delegation.forget", audit)
}

// fakeConsents keeps one consent per person; a stored delegation removes it, as the repository does.
type fakeConsents struct {
	byUser map[string]app.BridgeConsent
}

func (f *fakeConsents) Put(_ context.Context, c app.BridgeConsent) error {
	f.byUser[c.UserID] = c
	return nil
}

func (f *fakeConsents) Get(_ context.Context, userID string) (*app.BridgeConsent, error) {
	c, ok := f.byUser[userID]
	if !ok {
		return nil, nil
	}
	return &c, nil
}

func (f *fakeConsents) Due(_ context.Context, now time.Time, limit int) ([]app.BridgeConsent, error) {
	var out []app.BridgeConsent
	for id, c := range f.byUser {
		switch {
		case !now.Before(c.ExpiresAt):
			delete(f.byUser, id)
		case !c.Denied && !now.Before(c.NextPollAt) && len(out) < limit:
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeConsents) change(userID, consentID string, change func(*app.BridgeConsent)) error {
	if c, ok := f.byUser[userID]; ok && c.ConsentRequestID == consentID {
		change(&c)
		f.byUser[userID] = c
	}
	return nil
}

func (f *fakeConsents) Reschedule(_ context.Context, userID, id string, next time.Time, interval time.Duration) error {
	return f.change(userID, id, func(c *app.BridgeConsent) { c.NextPollAt, c.Interval = next, interval })
}

func (f *fakeConsents) Deny(_ context.Context, userID, id string) error {
	return f.change(userID, id, func(c *app.BridgeConsent) { c.Denied = true })
}

func (f *fakeConsents) Delete(_ context.Context, userID, id string) error {
	if f.byUser[userID].ConsentRequestID == id {
		delete(f.byUser, userID)
	}
	return nil
}

// delegatingDelegations is Put that also drops the person's waited-for consent.
type delegatingDelegations struct {
	*fakeDelegations
	consents *fakeConsents
}

func (d delegatingDelegations) Put(ctx context.Context, userID, id string, audit []kernel.AuditEntry) error {
	delete(d.consents.byUser, userID)
	return d.fakeDelegations.Put(ctx, userID, id, audit)
}

type fakeBridgeLogins struct{ byState map[string]app.BridgeLogin }

func (f *fakeBridgeLogins) Insert(_ context.Context, l app.BridgeLogin) error {
	f.byState[l.State.Reveal()] = l
	return nil
}

func (f *fakeBridgeLogins) Consume(_ context.Context, state string) (*app.BridgeLogin, error) {
	l, ok := f.byState[state]
	if !ok {
		return nil, nil
	}
	delete(f.byState, state)
	return &l, nil
}

type fakeTargets struct {
	target app.DelegationTarget
	closed bool
	asked  []domain.Principal
}

func (f *fakeTargets) TargetFor(_ context.Context, p domain.Principal, server string) (app.DelegationTarget, bool, error) {
	f.asked = append(f.asked, p)
	if f.closed || server != f.target.Server {
		return app.DelegationTarget{}, false, nil
	}
	return f.target, true, nil
}

type dlgEnv struct {
	*bridgeEnv
	sts         *stsRegistry
	delegations *fakeDelegations
	consents    *fakeConsents
	logins      *fakeBridgeLogins
	targets     *fakeTargets
	alice       domain.Principal
}

// newDlgEnv is an approved bridge and a signed-in person who may use the server "ext".
func newDlgEnv(t *testing.T) *dlgEnv {
	t.Helper()
	e := &dlgEnv{
		bridgeEnv: newBridgeEnv().active(t),
		consents:  &fakeConsents{byUser: map[string]app.BridgeConsent{}},
		logins:    &fakeBridgeLogins{byState: map[string]app.BridgeLogin{}},
		targets: &fakeTargets{target: app.DelegationTarget{
			Server: "ext", ServerName: "Extractor", AgentID: brTargetID, Skills: []string{"extract", "summarize"},
		}},
	}
	e.sts = &stsRegistry{fakeBridgeRegistry: e.br}
	e.delegations = &fakeDelegations{s: e.f.Store, byID: map[string]string{}}
	d := &e.f.Deps
	d.BridgeRegistry, d.BridgeDelegations = e.sts, delegatingDelegations{e.delegations, e.consents}
	d.BridgeConsents, d.BridgeLogins, d.BridgeTargets = e.consents, e.logins, e.targets
	e.alice, _ = signIn(t, e.f, "alice", []string{"mcp-users"})
	e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Name: "alice", Groups: []string{"mcp-users"}}
	e.f.OIDC.IDToken, e.f.OIDC.AuthTime = dlgIDToken, e.f.Clock.Now()
	return e
}

// complete starts a delegation of alice and comes back from the provider.
func (e *dlgEnv) complete(t *testing.T) (app.DelegationOutcome, error) {
	t.Helper()
	_, state, err := app.StartDelegation(ctx, e.f.Deps, e.alice, "ext")
	if err != nil {
		t.Fatal(err)
	}
	return app.CompleteDelegation(ctx, e.f.Deps, state, kernel.NewSecret("code"), nil)
}

func (e *dlgEnv) token(t *testing.T) app.AgentTokenResult {
	t.Helper()
	res, err := app.AgentToken(ctx, e.f.Deps, app.AgentTokenRequest{
		UserID: e.alice.UserID, Server: "ext", AgentID: brTargetID, Skill: "extract", Txn: "txn-1", Traceparent: "tp-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// waiting stores a consent of alice that is due now.
func (e *dlgEnv) waiting(scope string) {
	now := e.f.Clock.Now()
	e.consents.byUser[e.alice.UserID] = app.BridgeConsent{
		UserID: e.alice.UserID, ConsentRequestID: "cr-1", Server: "ext", AgentID: brTargetID, Scope: scope,
		Interval: 5 * time.Second, NextPollAt: now, ExpiresAt: now.Add(10 * time.Minute),
	}
}

func (e *dlgEnv) poll(t *testing.T) {
	t.Helper()
	if err := app.PollBridgeConsents(ctx, e.f.Deps); err != nil {
		t.Fatal(err)
	}
}

func TestStartDelegationAsksFreshLogin(t *testing.T) {
	e := newDlgEnv(t)
	u, state, err := app.StartDelegation(ctx, e.f.Deps, e.alice, "ext")
	if err != nil {
		t.Fatal(err)
	}
	if u == nil || !domain.IsDelegationState(state.Reveal()) {
		t.Fatalf("url %v", u)
	}
	in := e.f.OIDC.LastAuthorization
	if !in.FreshLogin || in.State.Reveal() != state.Reveal() || in.CodeChallenge == "" || !in.Nonce.IsSet() {
		t.Fatalf("authorization %+v", in)
	}
	l, ok := e.logins.byState[state.Reveal()]
	if !ok || l.UserID != e.alice.UserID || l.Server != "ext" || !l.StartedAt.Equal(e.f.Clock.Now()) ||
		!l.ExpiresAt.Equal(domain.LoginStateExpiry(e.f.Clock.Now())) || !l.CodeVerifier.IsSet() || !l.Nonce.IsSet() {
		t.Fatalf("login %+v", l)
	}
}

func TestStartDelegationHidesClosedServer(t *testing.T) {
	e := newDlgEnv(t)
	for _, server := range []string{"other", "ext"} {
		e.targets.closed = server == "ext"
		_, _, err := app.StartDelegation(ctx, e.f.Deps, e.alice, server)
		wantRefusal(t, err, domain.CodeNotFound, "server not found")
	}
	if len(e.logins.byState) != 0 {
		t.Fatal("a sign-in was started")
	}
}

func TestStartDelegationRefusesServiceAccountAndAgent(t *testing.T) {
	e := newDlgEnv(t)
	agent := e.alice
	agent.OnBehalf = &domain.OnBehalf{}
	call := e.alice
	call.Via = domain.ViaCallToken
	bot := e.f.seed(domain.User{ID: "bot", OIDCSub: "svc-bot", Kind: domain.KindService})
	account := e.alice
	account.UserID, account.Via = bot.ID, domain.ViaToken
	for name, p := range map[string]domain.Principal{"on behalf": agent, "call token": call, "service account": account} {
		_, _, err := app.StartDelegation(ctx, e.f.Deps, p, "ext")
		if de, ok := domain.AsError(err); !ok || de.Code != domain.CodeNotAllowed {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(e.logins.byState) != 0 || len(e.targets.asked) != 0 {
		t.Fatal("something was started")
	}
}

func TestStartDelegationNeedsUsableBridge(t *testing.T) {
	e := newDlgEnv(t)
	e.repo.row.State = domain.BridgePending
	_, _, err := app.StartDelegation(ctx, e.f.Deps, e.alice, "ext")
	wantRefusal(t, err, domain.CodeBridgeNotReady, "the bridge is not ready; ask your administrator")
}

func TestCompleteDelegationRefusesUnknownAndExpiredState(t *testing.T) {
	e := newDlgEnv(t)
	_, err := app.CompleteDelegation(ctx, e.f.Deps, kernel.NewSecret("dlg.never"), kernel.NewSecret("code"), nil)
	_ = wantCode(t, err, domain.CodeInvalidState)
	_, state, err := app.StartDelegation(ctx, e.f.Deps, e.alice, "ext")
	if err != nil {
		t.Fatal(err)
	}
	e.f.Clock.Advance(domain.LoginStateTTL)
	_, err = app.CompleteDelegation(ctx, e.f.Deps, state, kernel.NewSecret("code"), nil)
	_ = wantCode(t, err, domain.CodeInvalidState)
	if len(e.sts.calls) != 0 {
		t.Fatal(e.sts.calls)
	}
}

func TestCompleteDelegationRefusesAnotherPerson(t *testing.T) {
	e := newDlgEnv(t)
	_, _ = signIn(t, e.f, "bob", []string{"mcp-users"})
	for _, sub := range []string{"bob", "nobody"} {
		e.f.OIDC.Next = &domain.OIDCClaims{Sub: sub, Groups: []string{"mcp-users"}}
		_, err := e.complete(t)
		wantRefusal(t, err, domain.CodeNotAllowed, "you signed in as another person")
	}
	if len(e.sts.calls) != 0 {
		t.Fatal(e.sts.calls)
	}
}

func TestCompleteDelegationRefusesStaleAuthTime(t *testing.T) {
	e := newDlgEnv(t)
	for _, authTime := range []time.Time{e.f.Clock.Now().Add(-61 * time.Second), time.Unix(0, 0)} {
		e.f.OIDC.AuthTime = authTime
		_, err := e.complete(t)
		wantRefusal(t, err, domain.CodeNotAllowed, "the identity provider did not ask you to sign in again")
	}
	if len(e.sts.calls) != 0 {
		t.Fatal(e.sts.calls)
	}
}

// A sign-in without auth_time (Dex sends none) proves no presence: refused unless the operator lets
// the token's iat stand in for it.
func TestCompleteDelegationMissingAuthTime(t *testing.T) {
	e := newDlgEnv(t)
	now := e.f.Clock.Now()
	e.f.OIDC.AuthTime, e.f.OIDC.IssuedAt = time.Time{}, now
	_, err := e.complete(t)
	wantRefusal(t, err, domain.CodeNotAllowed, "the identity provider did not ask you to sign in again")
	if len(e.sts.calls) != 0 || !strings.Contains(e.log.String(), "auth_time_missing") {
		t.Fatalf("calls %v log %q", e.sts.calls, e.log.String())
	}

	e.f.Deps.BridgePresenceFromIAT = true
	e.sts.idToken = []answer{issued("t1", dlgID)}
	if out, err := e.complete(t); err != nil || !out.Done {
		t.Fatalf("%+v %v", out, err)
	}
	for name, iat := range map[string]time.Time{"no iat": {}, "old iat": now.Add(-61 * time.Second)} {
		e.f.OIDC.IssuedAt = iat
		_, err := e.complete(t)
		if de, ok := domain.AsError(err); !ok || de.Code != domain.CodeNotAllowed {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The setting stands in for a missing auth_time only: an old one is old.
func TestCompleteDelegationIATDoesNotReplaceAStaleAuthTime(t *testing.T) {
	e := newDlgEnv(t)
	e.f.Deps.BridgePresenceFromIAT = true
	e.f.OIDC.AuthTime, e.f.OIDC.IssuedAt = e.f.Clock.Now().Add(-time.Hour), e.f.Clock.Now()
	_, err := e.complete(t)
	wantRefusal(t, err, domain.CodeNotAllowed, "the identity provider did not ask you to sign in again")
}

func TestCompleteDelegationStoresCoveringDelegation(t *testing.T) {
	e := newDlgEnv(t)
	e.sts.idToken = []answer{issued("t1", dlgID)}
	out, err := e.complete(t)
	if err != nil {
		t.Fatal(err)
	}
	if out != (app.DelegationOutcome{Done: true, ServerName: "Extractor"}) {
		t.Fatalf("outcome %+v", out)
	}
	if e.delegations.byID[e.alice.UserID] != dlgID {
		t.Fatal(e.delegations.byID)
	}
	if want := "id_token " + brTargetID + " extract,summarize"; !slices.Equal(e.sts.calls, []string{want}) {
		t.Fatal(e.sts.calls)
	}
	entry := e.f.lastWrite(t).Audit[0]
	if entry.Action != "ecosystem.bridge_delegated" || *entry.ActorID != e.alice.UserID || entry.Meta["delegationId"] != dlgID {
		t.Fatalf("audit %+v", entry)
	}
}

func TestCompleteDelegationKeepsConsentAndRedirects(t *testing.T) {
	e := newDlgEnv(t)
	e.sts.idToken = []answer{consentAsked(dlgConsentURI)}
	out, err := e.complete(t)
	if err != nil {
		t.Fatal(err)
	}
	if out.RedirectTo != dlgConsentURI || out.Done || out.Text != "" {
		t.Fatalf("outcome %+v", out)
	}
	now := e.f.Clock.Now()
	want := app.BridgeConsent{
		UserID: e.alice.UserID, ConsentRequestID: "cr-1", Server: "ext", AgentID: brTargetID, Scope: "extract summarize",
		Interval: 5 * time.Second, NextPollAt: now.Add(5 * time.Second), ExpiresAt: now.Add(10 * time.Minute),
	}
	if got := e.consents.byUser[e.alice.UserID]; got != want {
		t.Fatalf("consent %+v", got)
	}
}

func TestCompleteDelegationRefusesForeignConsentURI(t *testing.T) {
	e := newDlgEnv(t)
	e.sts.idToken = []answer{consentAsked("https://evil.example/consent/cr-1")}
	out, err := e.complete(t)
	if err != nil {
		t.Fatal(err)
	}
	if out.RedirectTo != "" || out.Done || out.Text != "the agents registry answered with an unexpected address" {
		t.Fatalf("outcome %+v", out)
	}
	if len(e.consents.byUser) != 0 || !strings.Contains(e.log.String(), "consent_uri_foreign") {
		t.Fatalf("consents %v log %q", e.consents.byUser, e.log.String())
	}
}

func TestCompleteDelegationTellsRefusals(t *testing.T) {
	for _, c := range []struct {
		answer answer
		text   string
	}{
		{refusedSTS("access_denied", "not_in_manifest"), "Extractor is waiting for the agents registry to approve mcp-registry's agent card."},
		{refusedSTS("access_denied", "user_lost_rights"), "You have no access to the agents registry, which Extractor needs. Ask your administrator."},
		{refusedSTS("access_denied", "no_common_group"), "Extractor is unavailable."},
		{refusedSTS("temporarily_unavailable", "idp_unreachable"), "Extractor is temporarily unavailable. Try again later."},
		{unreachable(), "Extractor is temporarily unavailable. Try again later."},
	} {
		e := newDlgEnv(t)
		e.sts.idToken = []answer{c.answer}
		out, err := e.complete(t)
		if err != nil || out != (app.DelegationOutcome{ServerName: "Extractor", Text: c.text}) {
			t.Errorf("%q: %+v %v", c.text, out, err)
		}
	}
}

func TestCompleteDelegationRejudgesAccess(t *testing.T) {
	e := newDlgEnv(t)
	_, state, err := app.StartDelegation(ctx, e.f.Deps, e.alice, "ext")
	if err != nil {
		t.Fatal(err)
	}
	e.targets.closed = true
	_, err = app.CompleteDelegation(ctx, e.f.Deps, state, kernel.NewSecret("code"), nil)
	_ = wantCode(t, err, domain.CodeNotFound)
	if len(e.sts.calls) != 0 {
		t.Fatal(e.sts.calls)
	}
}

func TestCompleteDelegationDropsIDToken(t *testing.T) {
	e := newDlgEnv(t)
	e.sts.idToken = []answer{consentAsked(dlgConsentURI)}
	if _, err := e.complete(t); err != nil {
		t.Fatal(err)
	}
	if e.sts.sawIDToken != dlgIDToken {
		t.Fatal("the registry did not get the ID token")
	}
	stored := fmt.Sprintf("%+v %+v %+v %+v %s", e.consents.byUser, e.delegations.byID, e.logins.byState, e.f.Store.writes, e.log.String())
	if strings.Contains(stored, "payload-of-alice") {
		t.Fatalf("the ID token was kept: %s", stored)
	}
}

func TestPollBridgeConsentsStoresDelegation(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract summarize")
	e.sts.poll = []answer{issued("t1", dlgID)}
	e.poll(t)
	if e.delegations.byID[e.alice.UserID] != dlgID || len(e.consents.byUser) != 0 {
		t.Fatal(e.delegations.byID, e.consents.byUser)
	}
}

func TestPollBridgeConsentsSendsResourceAndScope(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract summarize")
	e.sts.poll = []answer{refusedSTS("authorization_pending", "consent_pending")}
	e.poll(t)
	if want := []string{"poll cr-1 " + brTargetID + " extract summarize  "}; !slices.Equal(e.sts.calls, want) {
		t.Fatalf("calls %q", e.sts.calls)
	}
	c := e.consents.byUser[e.alice.UserID]
	if !c.NextPollAt.Equal(e.f.Clock.Now().Add(5 * time.Second)) {
		t.Fatalf("next poll %v", c.NextPollAt)
	}
	e.poll(t) // not due yet
	if len(e.sts.calls) != 1 {
		t.Fatal("polled before the interval")
	}
}

func TestPollBridgeConsentsSlowDown(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract")
	e.sts.poll = []answer{refusedSTS("slow_down", "polling_too_fast")}
	e.poll(t)
	c := e.consents.byUser[e.alice.UserID]
	if c.Interval != 10*time.Second || !c.NextPollAt.Equal(e.f.Clock.Now().Add(10*time.Second)) {
		t.Fatalf("consent %+v", c)
	}
}

func TestPollBridgeConsentsKeepsOnTransientFailure(t *testing.T) {
	for _, a := range []answer{unreachable(), refusedSTS("temporarily_unavailable", "idp_unreachable")} {
		e := newDlgEnv(t)
		e.waiting("extract")
		e.sts.poll = []answer{a}
		e.poll(t)
		c, ok := e.consents.byUser[e.alice.UserID]
		if !ok || !c.NextPollAt.Equal(e.f.Clock.Now().Add(5*time.Second)) {
			t.Errorf("consent %+v %v", c, ok)
		}
	}
}

func TestPollBridgeConsentsDenied(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract")
	e.sts.poll = []answer{refusedSTS("access_denied", "consent_denied")}
	e.poll(t)
	if !e.consents.byUser[e.alice.UserID].Denied {
		t.Fatal("not denied")
	}
}

func TestPollBridgeConsentsDropsSpentRequests(t *testing.T) {
	for reason, code := range map[string]string{
		"consent_expired": "expired_token", "consent_redeemed": "invalid_grant", "delegation_unknown": "invalid_grant",
	} {
		e := newDlgEnv(t)
		e.waiting("extract")
		e.sts.poll = []answer{refusedSTS(code, reason)}
		e.poll(t)
		if len(e.consents.byUser) != 0 || len(e.delegations.byID) != 0 {
			t.Errorf("%s: %v", reason, e.consents.byUser)
		}
	}
}

func presenceRequired() answer {
	return answer{a: app.ExchangeAnswer{Refusal: &app.STSRefusal{Code: "consent_required", Reason: "presence_required", DelegationID: dlgID}}}
}

func TestPollBridgeConsentsPresenceRequiredStoresDelegation(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract")
	e.sts.poll = []answer{presenceRequired()}
	e.poll(t)
	if e.delegations.byID[e.alice.UserID] != dlgID || len(e.consents.byUser) != 0 {
		t.Fatal(e.delegations.byID, e.consents.byUser)
	}
}

func TestPollBridgeConsentsWithoutBridge(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract")
	e.repo.row = nil
	e.poll(t)
	if len(e.sts.calls) != 0 {
		t.Fatal(e.sts.calls)
	}
}

func TestAgentTokenNeedsDelegationWithoutRow(t *testing.T) {
	e := newDlgEnv(t)
	res := e.token(t)
	if res.Refusal != domain.RefusalNeedsDelegation || res.Token.IsSet() || len(e.sts.calls) != 0 {
		t.Fatalf("%+v %v", res, e.sts.calls)
	}
}

func TestAgentTokenPassesTxnAndTraceparent(t *testing.T) {
	e := newDlgEnv(t)
	e.delegations.byID[e.alice.UserID] = dlgID
	e.sts.delegation = []answer{issued("t1", dlgID)}
	res := e.token(t)
	if res.Refusal != "" || res.Token.Reveal() != "t1" || res.JTI != "jti-t1" || res.DelegationID != dlgID || res.ExpiresAt.IsZero() {
		t.Fatalf("%+v", res)
	}
	if want := []string{"delegation " + dlgID + " " + brTargetID + " extract txn-1 tp-1"}; !slices.Equal(e.sts.calls, want) {
		t.Fatalf("calls %q", e.sts.calls)
	}
}

func TestAgentTokenPollsPendingConsentOnce(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract")
	e.sts.poll = []answer{refusedSTS("authorization_pending", "consent_pending")}
	for range 2 { // the second call comes within the interval
		if res := e.token(t); res.Refusal != domain.RefusalNeedsDelegation {
			t.Fatalf("%+v", res)
		}
	}
	if len(e.sts.calls) != 1 {
		t.Fatal(e.sts.calls)
	}
}

func TestAgentTokenSyncPollSendsCallTxn(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract")
	e.sts.poll = []answer{issued("t1", dlgID)}
	res := e.token(t)
	if res.Refusal != "" || res.Token.Reveal() != "t1" || res.DelegationID != dlgID {
		t.Fatalf("%+v", res)
	}
	if want := []string{"poll cr-1 " + brTargetID + " extract txn-1 tp-1"}; !slices.Equal(e.sts.calls, want) {
		t.Fatalf("calls %q", e.sts.calls)
	}
	if e.delegations.byID[e.alice.UserID] != dlgID {
		t.Fatal("not stored")
	}
}

// A token for one call carries one skill: a consent token for more is not used.
func TestAgentTokenNarrowsAWiderConsentToken(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract summarize")
	e.sts.poll = []answer{issued("wide", dlgID)}
	e.sts.delegation = []answer{issued("t1", dlgID)}
	res := e.token(t)
	if res.Token.Reveal() != "t1" {
		t.Fatalf("%+v", res)
	}
	if want := "delegation " + dlgID + " " + brTargetID + " extract txn-1 tp-1"; len(e.sts.calls) != 2 || e.sts.calls[1] != want {
		t.Fatalf("calls %q", e.sts.calls)
	}
}

// After a widened or renewed consent the person retries before the job ran.
func TestAgentTokenPollsPendingConsentAfterRenewalRefusal(t *testing.T) {
	const newID = "4d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f05"
	e := newDlgEnv(t)
	e.delegations.byID[e.alice.UserID] = dlgID
	e.waiting("extract")
	e.sts.delegation = []answer{refusedSTS("consent_required", "consent_pending")}
	e.sts.poll = []answer{issued("t1", newID)}
	res := e.token(t)
	if res.Refusal != "" || res.Token.Reveal() != "t1" || e.delegations.byID[e.alice.UserID] != newID {
		t.Fatalf("%+v %v", res, e.sts.calls)
	}
}

func TestAgentTokenConsentDenied(t *testing.T) {
	e := newDlgEnv(t)
	e.waiting("extract")
	c := e.consents.byUser[e.alice.UserID]
	c.Denied = true
	e.consents.byUser[e.alice.UserID] = c
	if res := e.token(t); res.Refusal != domain.RefusalConsentDenied || len(e.sts.calls) != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestAgentTokenForgetsRevokedDelegation(t *testing.T) {
	e := newDlgEnv(t)
	e.delegations.byID[e.alice.UserID] = dlgID
	e.sts.delegation = []answer{refusedSTS("invalid_grant", "delegation_revoked")}
	if res := e.token(t); res.Refusal != domain.RefusalNeedsDelegation {
		t.Fatalf("%+v", res)
	}
	if len(e.delegations.byID) != 0 {
		t.Fatal("kept")
	}
}

func TestAgentTokenKeepsDelegationOnRenewalConsent(t *testing.T) {
	e := newDlgEnv(t)
	e.delegations.byID[e.alice.UserID] = dlgID
	e.sts.delegation = []answer{consentAsked(dlgConsentURI)}
	if res := e.token(t); res.Refusal != domain.RefusalNeedsDelegation {
		t.Fatalf("%+v", res)
	}
	if e.delegations.byID[e.alice.UserID] != dlgID {
		t.Fatal("forgotten")
	}
}

func TestAgentTokenConfirmationURIMustBeRegistryOrigin(t *testing.T) {
	for uri, want := range map[string]domain.BridgeRefusalKind{
		ecoIssuer + "/confirm/1":         domain.RefusalNeedsConfirmation,
		"https://evil.example/confirm/1": domain.RefusalAgentUnavailable,
		"":                               domain.RefusalAgentUnavailable,
	} {
		e := newDlgEnv(t)
		e.delegations.byID[e.alice.UserID] = dlgID
		e.sts.delegation = []answer{{a: app.ExchangeAnswer{Refusal: &app.STSRefusal{
			Code: "authorization_pending", Reason: "confirmation_required", ConfirmationURI: uri,
		}}}}
		res := e.token(t)
		wantURI := ""
		if want == domain.RefusalNeedsConfirmation {
			wantURI = uri
		}
		if res.Refusal != want || res.ConfirmationURI != wantURI {
			t.Errorf("%q: %+v", uri, res)
		}
	}
}

func TestAgentTokenRegistryDownIsTemporary(t *testing.T) {
	e := newDlgEnv(t)
	e.delegations.byID[e.alice.UserID] = dlgID
	e.sts.delegation = []answer{unreachable()}
	if res := e.token(t); res.Refusal != domain.RefusalTemporary {
		t.Fatalf("%+v", res)
	}
	e = newDlgEnv(t)
	e.waiting("extract")
	e.sts.poll = []answer{unreachable()}
	if res := e.token(t); res.Refusal != domain.RefusalTemporary {
		t.Fatalf("%+v", res)
	}
}

func TestAgentTokenWithoutBridge(t *testing.T) {
	e := newDlgEnv(t)
	e.repo.row = nil
	if res := e.token(t); res.Refusal != domain.RefusalAgentUnavailable {
		t.Fatalf("%+v", res)
	}
}

// The fresh sign-in is judged by the group policy as any sign-in: a person removed from the group
// at the provider gets no delegation, and their access is suspended as after a refused login.
func TestCompleteDelegationRefusesPersonDroppedFromGroup(t *testing.T) {
	e := newDlgEnv(t)
	for _, groups := range [][]string{nil, {"other"}, {"local:mcp-users"}} {
		u := e.f.Store.userByID(e.alice.UserID)
		u.AccessSuspendedAt = nil
		e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Groups: groups}
		_, err := e.complete(t)
		wantRefusal(t, err, domain.CodeNotAllowed, "your account is not in an allowed group")
		if e.f.Store.userByID(e.alice.UserID).AccessSuspendedAt == nil {
			t.Fatal("access not suspended")
		}
	}
	if len(e.sts.calls) != 0 || len(e.delegations.byID) != 0 {
		t.Fatal(e.sts.calls)
	}
}

func TestCompleteDelegationJudgesTargetByFreshGroups(t *testing.T) {
	e := newDlgEnv(t)
	e.f.Store.userByID(e.alice.UserID).Groups = []string{"mcp-users", "old-team"}
	e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Groups: []string{"mcp-users", "new-team"}}
	e.sts.idToken = []answer{issued("t1", dlgID)}
	if _, err := e.complete(t); err != nil {
		t.Fatal(err)
	}
	got := e.targets.asked[len(e.targets.asked)-1]
	if !slices.Equal(got.Groups, []string{"mcp-users", "new-team"}) || got.Role != domain.RoleMember {
		t.Fatalf("principal %+v", got)
	}
}

// The groups of a person the directory owns follow the directory, not the claim.
func TestCompleteDelegationKeepsDirectoryOwnedGroups(t *testing.T) {
	e := newDlgEnv(t)
	e.f.directoryModeOn()
	u := e.f.Store.userByID(e.alice.UserID)
	u.DirectoryManaged, u.DirectoryGroupsSet, u.Groups = true, true, []string{"mcp-users", "directory-team"}
	e.f.OIDC.Next = &domain.OIDCClaims{Sub: "alice", Groups: []string{"claimed-team"}}
	e.sts.idToken = []answer{issued("t1", dlgID)}
	out, err := e.complete(t)
	if err != nil || !out.Done {
		t.Fatalf("%+v %v", out, err)
	}
	if got := e.targets.asked[len(e.targets.asked)-1]; !slices.Equal(got.Groups, []string{"mcp-users", "directory-team"}) {
		t.Fatalf("principal %+v", got)
	}
}

// An auth_time that cannot be read is not a missing one: iat never stands in for it.
func TestCompleteDelegationRefusesUnreadableAuthTime(t *testing.T) {
	e := newDlgEnv(t)
	e.f.Deps.BridgePresenceFromIAT = true
	e.f.OIDC.AuthTime, e.f.OIDC.AuthTimeUnreadable, e.f.OIDC.IssuedAt = time.Time{}, true, e.f.Clock.Now()
	_, err := e.complete(t)
	wantRefusal(t, err, domain.CodeNotAllowed, "the identity provider did not ask you to sign in again")
	if len(e.sts.calls) != 0 {
		t.Fatalf("calls %v", e.sts.calls)
	}
}
