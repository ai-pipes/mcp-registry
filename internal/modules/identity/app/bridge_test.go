package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	brAgentID  = "1d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f02"
	brTargetID = "2d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f03"
	brActor    = "admin-1"
)

// fakeBridgeRepo is the one row of the bridge.
type fakeBridgeRepo struct {
	app.BridgeRepository
	row   *app.Bridge
	audit []kernel.AuditEntry
	// getErr fails the next Get, once.
	getErr error
}

func (r *fakeBridgeRepo) Get(context.Context) (*app.Bridge, error) {
	if err := r.getErr; err != nil {
		r.getErr = nil
		return nil, err
	}
	if r.row == nil {
		return nil, nil
	}
	b := *r.row
	return &b, nil
}

func (r *fakeBridgeRepo) Create(_ context.Context, b app.Bridge, audit []kernel.AuditEntry) (bool, error) {
	if r.row != nil {
		return false, nil
	}
	r.row, r.audit = &b, append(r.audit, audit...)
	return true, nil
}

func (r *fakeBridgeRepo) SetNeeds(_ context.Context, needs []domain.BridgeNeed) (int64, bool, error) {
	if r.row == nil {
		return 0, false, nil
	}
	if reflect.DeepEqual(r.row.Needs, needs) {
		return r.row.NeedsVersion, false, nil
	}
	r.row.Needs, r.row.NeedsVersion = needs, r.row.NeedsVersion+1
	return r.row.NeedsVersion, true, nil
}

func (r *fakeBridgeRepo) RecordRegistration(ctx context.Context, thumbprint string, version int64, status domain.CardStatus, active bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.row == nil || r.row.Thumbprint != thumbprint {
		return nil
	}
	now := time.Unix(1, 0)
	r.row.RegisteredVersion, r.row.CardStatus, r.row.RegisteredAt = &version, status, &now
	if active {
		r.row.State = domain.BridgeActive
	}
	return nil
}

func (r *fakeBridgeRepo) Delete(_ context.Context, thumbprint string, audit []kernel.AuditEntry) error {
	if r.row != nil && r.row.Thumbprint == thumbprint {
		r.row, r.audit = nil, append(r.audit, audit...)
	}
	return nil
}

// fakeBridgeRegistry answers the bridge's registrations with answer and err.
type fakeBridgeRegistry struct {
	app.BridgeRegistry
	answer      app.Registration
	err         error
	registered  []bool // firstTime of every registration
	credentials app.BridgeCredentials
	publicURL   string
	agent       app.AgentRead
	readErr     error
	reads       []string
	during      func() // runs while a registration is on its way
}

func (r *fakeBridgeRegistry) Register(_ context.Context, c app.BridgeCredentials, firstTime bool, publicURL string) (app.Registration, error) {
	r.registered = append(r.registered, firstTime)
	r.credentials, r.publicURL = c, publicURL
	if r.during != nil {
		r.during()
	}
	return r.answer, r.err
}

func (r *fakeBridgeRegistry) ReadAgent(_ context.Context, _ app.BridgeCredentials, id string) (app.AgentRead, error) {
	r.reads = append(r.reads, "agent "+id)
	return r.agent, r.readErr
}

func (r *fakeBridgeRegistry) ReadCard(_ context.Context, _ app.BridgeCredentials, id string) ([]byte, error) {
	r.reads = append(r.reads, "card "+id)
	return []byte(`{"name":"x"}`), r.readErr
}

func (r *fakeBridgeRegistry) ListAgents(context.Context, app.BridgeCredentials) ([]app.AgentRead, error) {
	r.reads = append(r.reads, "list")
	return []app.AgentRead{r.agent}, r.readErr
}

type openedKey struct{ pem string }

func (openedKey) IsResourceKey() {}

func (openedKey) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, kernel.SecretRedacted) }

type bridgeEnv struct {
	*ecoEnv
	repo *fakeBridgeRepo
	br   *fakeBridgeRegistry
}

// newBridgeEnv is a linked gateway with OIDC and no bridge yet.
func newBridgeEnv() *bridgeEnv {
	e := &bridgeEnv{ecoEnv: newEcoEnv(), repo: &fakeBridgeRepo{}, br: &fakeBridgeRegistry{
		answer: app.Registration{CardStatus: domain.CardPending, Lifecycle: "pending_review"},
	}}
	e.links.row = &app.EcosystemLink{
		Source: app.EcosystemSourceLink, State: domain.LinkLinked, Issuer: ecoIssuer, RegistryURL: "https://reg.internal",
		Endpoints: domain.RegistryEndpoints{Token: "https://reg.internal/oauth/token"}, Generation: 3, //nolint:gosec // G101: an address of a fake registry
	}
	d := &e.f.Deps
	d.Bridge, d.BridgeRegistry = e.repo, e.br
	d.PersonIssuer, d.PublicURL = "https://id.example", "https://mcp.example"
	d.OpenKey = func(sealed kernel.SecretBytes) (app.ResourceKey, error) {
		pem, err := (ecoBox{}).Open(sealed.Reveal())
		return openedKey{pem}, err
	}
	return e
}

func (e *bridgeEnv) register(t *testing.T) app.BridgeStatus {
	t.Helper()
	actor := brActor
	s, err := app.RegisterBridge(context.Background(), e.f.Deps, brAgentID, &actor)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// active is a registered and approved bridge.
func (e *bridgeEnv) active(t *testing.T) *bridgeEnv {
	t.Helper()
	e.br.answer = app.Registration{CardStatus: domain.CardPublished, Lifecycle: "active"}
	e.register(t)
	e.br.registered = nil
	return e
}

func (e *bridgeEnv) status(t *testing.T) app.BridgeStatus {
	t.Helper()
	s, err := app.GetBridgeStatus(context.Background(), e.f.Deps)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *bridgeEnv) sync(t *testing.T) {
	t.Helper()
	if err := app.SyncBridgeCard(context.Background(), e.f.Deps); err != nil {
		t.Fatal(err)
	}
}

func (e *bridgeEnv) setNeeds(t *testing.T, skills ...string) {
	t.Helper()
	err := app.SetBridgeNeeds(context.Background(), e.f.Deps, []domain.BridgeNeed{
		{Server: "ext", ServerName: "Extractor", AgentID: brTargetID, Skills: skills},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRegisterBridgeNeedsLinkAndOIDC(t *testing.T) {
	const noOIDC, noLink = "calling agents needs sign-in through an identity provider (OIDC)",
		"link the gateway to the agents registry with a link string first"
	for _, c := range []struct {
		name    string
		setup   func(*bridgeEnv)
		agent   string
		message string
	}{
		{"no OIDC", func(e *bridgeEnv) { e.f.Deps.PersonIssuer = "" }, brAgentID, noOIDC},
		{"no link", func(e *bridgeEnv) { e.links.row = nil }, brAgentID, noLink},
		{"unlinked", func(e *bridgeEnv) { e.links.row.State = domain.LinkUnlinked }, brAgentID, noLink},
		{"refused link", func(e *bridgeEnv) { e.links.row.State = domain.LinkRefused }, brAgentID, noLink},
		{"variables", func(e *bridgeEnv) { e.links.row.Source = app.EcosystemSourceEnv }, brAgentID, noLink},
		{"not a UUID", func(*bridgeEnv) {}, "bridge", "agentId must be a UUID"},
	} {
		e := newBridgeEnv()
		c.setup(e)
		_, err := app.RegisterBridge(context.Background(), e.f.Deps, c.agent, nil)
		wantRefusal(t, err, domain.CodeInvalidInput, c.message)
		if e.repo.row != nil || len(e.br.registered) != 0 {
			t.Errorf("%s: something happened", c.name)
		}
	}
}

func TestRegisterBridgeSealsKeyAndRegistersWithJWK(t *testing.T) {
	e := newBridgeEnv()
	got := e.register(t)
	want := app.BridgeStatus{
		Configured: true, AgentID: brAgentID, Thumbprint: "tp", State: domain.BridgePending, CardStatus: domain.CardPending,
		Needs: []app.BridgeNeedStatus{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("status %+v", got)
	}
	if !slices.Equal(e.br.registered, []bool{true}) || e.br.publicURL != "https://mcp.example" {
		t.Errorf("registrations %v %q", e.br.registered, e.br.publicURL)
	}
	wantCred := app.BridgeCredentials{ //nolint:gosec // G101: addresses of a fake registry
		AgentID: brAgentID, Issuer: ecoIssuer, RegistryURL: "https://reg.internal",
		TokenEndpoint: "https://reg.internal/oauth/token", Key: openedKey{ecoPEM},
	}
	if !reflect.DeepEqual(e.br.credentials, wantCred) {
		t.Errorf("credentials of %q at %q", e.br.credentials.AgentID, e.br.credentials.RegistryURL)
	}
	row := e.repo.row
	if row.LinkGeneration != 3 || strings.Contains(string(row.KeySealed.Reveal()), "PLAIN-KEY") || len(row.Needs) != 0 {
		t.Errorf("row %+v", row)
	}
	if slices.ContainsFunc(e.pem, func(b byte) bool { return b != 0 }) {
		t.Error("the PEM buffer is not wiped")
	}
	actor := brActor
	if !reflect.DeepEqual(e.repo.audit, []kernel.AuditEntry{{
		Action: "ecosystem.bridge_created", ActorID: &actor, Meta: map[string]any{"agentId": brAgentID},
	}}) {
		t.Errorf("audit %+v", e.repo.audit)
	}
}

func TestRegisterBridgeKeepsPendingWhileKeyUnconfirmed(t *testing.T) {
	e := newBridgeEnv()
	e.br.err = &app.RegistryError{Err: app.ErrCredentialPending, Reason: "status_4xx"}
	got := e.register(t)
	if got.State != domain.BridgePending || got.CardStatus != "" || e.repo.row.RegisteredAt == nil {
		t.Fatalf("status %+v", got)
	}
	// The registry has the key now: the next registrations send none.
	e.br.err = nil
	e.sync(t)
	if !slices.Equal(e.br.registered, []bool{true, false}) {
		t.Errorf("registrations %v", e.br.registered)
	}
}

func TestRegisterBridgeSendsJWKUntilTheRegistryAnswered(t *testing.T) {
	e := newBridgeEnv()
	e.br.err = &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: "network"}
	got := e.register(t)
	if !got.Configured || got.State != domain.BridgePending || got.CardStatus != "" {
		t.Fatalf("status %+v", got)
	}
	e.sync(t)
	e.br.err = nil
	e.sync(t)
	if !slices.Equal(e.br.registered, []bool{true, true, true}) || e.repo.row.RegisteredAt == nil {
		t.Errorf("registrations %v", e.br.registered)
	}
}

func TestRegisterBridgeDropsRowWhenHostRefused(t *testing.T) {
	for _, c := range []struct {
		err     error
		reason  string
		message string
	}{
		{app.ErrRegistrationRefused, app.RegistrationHostNotAllowed, "the agents registry does not allow this gateway's host for the agent; add it to the agent's allowed hosts"},
		{app.ErrRegistrationRefused, app.RegistrationInvalidCard, "the agents registry refused the bridge card"},
		{app.ErrBridgeRefused, "status_4xx", "the agents registry refused the bridge's key for this agent; check the agent id and that the agent has no other key"},
	} {
		e := newBridgeEnv()
		e.br.err = &app.RegistryError{Err: c.err, Reason: c.reason}
		_, err := app.RegisterBridge(context.Background(), e.f.Deps, brAgentID, nil)
		wantRefusal(t, err, domain.CodeInvalidInput, c.message)
		if e.repo.row != nil || len(e.repo.audit) != 2 || e.repo.audit[1].Action != "ecosystem.bridge_removed" {
			t.Errorf("%s: row %v, audit %+v", c.reason, e.repo.row, e.repo.audit)
		}
	}
}

func TestRegisterBridgeRefusesSecond(t *testing.T) {
	e := newBridgeEnv()
	e.register(t)
	_, err := app.RegisterBridge(context.Background(), e.f.Deps, brTargetID, nil)
	wantRefusal(t, err, domain.CodeInvalidInput, "the bridge is registered already; remove it first")
	if len(e.br.registered) != 1 || e.repo.row.AgentID != brAgentID {
		t.Error("the second registration reached the registry or the row")
	}
}

func TestSyncBridgeCardActivatesWhenRegistryAnswers(t *testing.T) {
	e := newBridgeEnv()
	e.register(t)
	e.sync(t)
	if e.repo.row.State != domain.BridgePending {
		t.Fatal("pending_review activates")
	}
	e.br.answer = app.Registration{CardStatus: domain.CardPublished, Lifecycle: "active"}
	e.sync(t)
	if s := e.status(t); s.State != domain.BridgeActive || !s.Usable {
		t.Fatalf("status %+v", s)
	}
	n := len(e.br.registered)
	e.sync(t)
	if len(e.br.registered) != n || len(e.br.reads) != 0 {
		t.Errorf("an approved bridge asks nothing: %v %v", e.br.registered, e.br.reads)
	}
}

func TestSyncBridgeCardRegistersChangedNeeds(t *testing.T) {
	e := newBridgeEnv().active(t)
	// The registration at once fails; the job repeats it.
	e.br.err = &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: "timeout"}
	e.setNeeds(t, "extract")
	e.sync(t)
	e.br.err = nil
	e.sync(t)
	e.sync(t)
	if !slices.Equal(e.br.registered, []bool{false, false, false}) || *e.repo.row.RegisteredVersion != 1 {
		t.Errorf("registrations %v, version %d", e.br.registered, *e.repo.row.RegisteredVersion)
	}
	if !strings.Contains(e.log.String(), "timeout") {
		t.Errorf("the failure is not logged: %s", e.log)
	}
}

func TestSyncBridgeCardRechecksPendingCard(t *testing.T) {
	e := newBridgeEnv().active(t)
	e.br.answer = app.Registration{CardStatus: domain.CardPending, Lifecycle: "active"}
	e.setNeeds(t, "extract")
	e.sync(t)
	e.br.answer.CardStatus = domain.CardPublished
	e.sync(t)
	e.sync(t)
	if len(e.br.registered) != 3 || e.repo.row.CardStatus != domain.CardPublished {
		t.Errorf("registrations %v, card %s", e.br.registered, e.repo.row.CardStatus)
	}
}

func TestSyncBridgeCardWithoutBridgeOrLinkDoesNothing(t *testing.T) {
	e := newBridgeEnv()
	e.sync(t)
	e.register(t)
	e.links.row.Generation++
	e.sync(t)
	if len(e.br.registered) != 1 {
		t.Errorf("registrations %v", e.br.registered)
	}
}

func TestSetBridgeNeedsRegistersOnlyOnChange(t *testing.T) {
	e := newBridgeEnv().active(t)
	e.setNeeds(t, "b", "a")
	e.setNeeds(t, "a", "b")
	if len(e.br.registered) != 1 || !slices.Equal(e.repo.row.Needs[0].Skills, []string{"a", "b"}) {
		t.Errorf("registrations %v, needs %+v", e.br.registered, e.repo.row.Needs)
	}
	err := app.SetBridgeNeeds(context.Background(), e.f.Deps, []domain.BridgeNeed{{Server: "x", AgentID: "nope"}})
	_ = wantCode(t, err, domain.CodeInvalidInput)

	// A pending bridge only stores them: the job sends the card.
	p := newBridgeEnv()
	p.register(t)
	p.setNeeds(t, "a")
	if len(p.br.registered) != 1 || p.repo.row.NeedsVersion != 1 {
		t.Errorf("pending: %v", p.br.registered)
	}
}

func TestBridgeStatusApprovedNeeds(t *testing.T) {
	e := newBridgeEnv().active(t)
	e.br.answer = app.Registration{CardStatus: domain.CardPending, Lifecycle: "active"}
	e.setNeeds(t, "a")
	want := []app.BridgeNeedStatus{{Server: "ext", AgentID: brTargetID, Skills: []string{"a"}}}
	if s := e.status(t); !s.Usable || !reflect.DeepEqual(s.Needs, want) {
		t.Fatalf("status %+v", s)
	}
	e.br.answer.CardStatus = domain.CardPublished
	e.sync(t)
	if s := e.status(t); !s.Needs[0].Approved {
		t.Fatalf("status %+v", s)
	}
	// Published, but of the version before.
	e.br.err = errors.New("down")
	e.setNeeds(t, "a", "b")
	if s := e.status(t); s.Needs[0].Approved {
		t.Fatalf("status %+v", s)
	}
}

func TestBridgeStatusLinkChanged(t *testing.T) {
	e := newBridgeEnv().active(t)
	for _, c := range []struct {
		setup   func()
		problem string
	}{
		{func() { e.links.row.Generation++ }, "link_changed"},
		{func() { e.links.row.State = domain.LinkUnlinked }, "no_link"},
		{func() { e.f.Deps.PersonIssuer = "" }, "no_oidc"},
	} {
		c.setup()
		if s := e.status(t); s.Problem != c.problem || s.Usable || !s.Configured {
			t.Errorf("status %+v, want %s", s, c.problem)
		}
	}
	if s := newBridgeEnv().status(t); !reflect.DeepEqual(s, app.BridgeStatus{Needs: []app.BridgeNeedStatus{}}) {
		t.Errorf("without a bridge %+v", s)
	}
}

func TestRemoveBridgeAudits(t *testing.T) {
	e := newBridgeEnv()
	actor := brActor
	remove := func() {
		t.Helper()
		if err := app.RemoveBridge(context.Background(), e.f.Deps, &actor); err != nil {
			t.Fatal(err)
		}
	}
	remove()
	e.register(t)
	remove()
	want := kernel.AuditEntry{Action: "ecosystem.bridge_removed", ActorID: &actor, Meta: map[string]any{"agentId": brAgentID}}
	if e.repo.row != nil || len(e.repo.audit) != 2 || !reflect.DeepEqual(e.repo.audit[1], want) {
		t.Errorf("audit %+v", e.repo.audit)
	}
}

func TestReadAgentCardNeedsUsableBridge(t *testing.T) {
	ctx := context.Background()
	e := newBridgeEnv()
	for range 2 { // no bridge, then a pending one
		if _, err := app.ReadAgentCard(ctx, e.f.Deps, brTargetID); !errors.Is(err, app.ErrBridgeNotReady) {
			t.Fatalf("card: %v", err)
		}
		if _, err := app.ListRegistryAgents(ctx, e.f.Deps); !errors.Is(err, app.ErrBridgeNotReady) {
			t.Fatalf("list: %v", err)
		}
		if e.repo.row == nil {
			e.register(t)
		}
	}
	e = newBridgeEnv().active(t)
	e.br.agent = app.AgentRead{ID: brTargetID, Label: "Extractor", AcceptsDelegated: true, CardURL: "https://x.example.com/card.json"}
	got, err := app.ReadAgentCard(ctx, e.f.Deps, brTargetID)
	if err != nil || got.Label != "Extractor" || !got.AcceptsDelegated || string(got.Card) != `{"name":"x"}` || got.CardURL != "https://x.example.com/card.json" {
		t.Fatalf("card %v %q", err, got.Label)
	}
	list, err := app.ListRegistryAgents(ctx, e.f.Deps)
	if err != nil || len(list) != 1 || !slices.Equal(e.br.reads, []string{"agent " + brTargetID, "card " + brTargetID, "list"}) {
		t.Fatalf("list %v %v", err, e.br.reads)
	}
	e.br.readErr = &app.RegistryError{Err: app.ErrAgentNotFound, Reason: "status_4xx"}
	if _, err := app.ReadAgentCard(ctx, e.f.Deps, brTargetID); !errors.Is(err, app.ErrAgentNotFound) {
		t.Fatalf("card: %v", err)
	}
	e.f.Deps.OpenKey = func(kernel.SecretBytes) (app.ResourceKey, error) { return nil, errors.New("sealed by another key") }
	if _, err := app.ReadAgentCard(ctx, e.f.Deps, brTargetID); !errors.Is(err, app.ErrBridgeNotReady) {
		t.Fatalf("unreadable key: %v", err)
	}
}

// replaced makes the registry's answer arrive after the bridge was removed and registered anew.
func (e *bridgeEnv) replaced() {
	e.br.during = func() {
		e.repo.row = &app.Bridge{AgentID: brAgentID, Thumbprint: "tp-new", State: domain.BridgePending, Needs: []domain.BridgeNeed{}}
	}
}

func (e *bridgeEnv) wantNewBridgeUntouched(t *testing.T) {
	t.Helper()
	if r := e.repo.row; r == nil || r.Thumbprint != "tp-new" || r.State != domain.BridgePending || r.CardStatus != "" ||
		r.RegisteredAt != nil || r.RegisteredVersion != nil {
		t.Fatalf("the new bridge was changed by the old answer: %+v", r)
	}
}

// An approval of the old key must not mark the new identity approved.
func TestSyncBridgeCardDiscardsTheAnswerToAReplacedBridge(t *testing.T) {
	e := newBridgeEnv()
	e.register(t)
	e.br.answer = app.Registration{CardStatus: domain.CardPublished, Lifecycle: "active"}
	e.replaced()
	e.sync(t)
	e.wantNewBridgeUntouched(t)
}

// A refusal of the old registration must not delete the new one.
func TestRegisterBridgeRefusalLeavesAReplacementAlone(t *testing.T) {
	e := newBridgeEnv()
	e.br.err = app.ErrBridgeRefused
	e.replaced()
	actor := brActor
	_, err := app.RegisterBridge(context.Background(), e.f.Deps, brAgentID, &actor)
	_ = wantCode(t, err, domain.CodeInvalidInput)
	e.wantNewBridgeUntouched(t)
}

// republisher is the catalog as RegisterBridge asks it: it stores the needs of its a2a servers.
type republisher struct {
	t   *testing.T
	e   *bridgeEnv
	err error
}

func (r republisher) RepublishBridgeNeeds(context.Context) error {
	if r.err != nil {
		return r.err
	}
	r.e.setNeeds(r.t, "extract")
	return nil
}

// Needs published while there was no bridge are gone: a new bridge asks for them, and its first
// card already carries them.
func TestRegisterBridgeRepublishesTheNeeds(t *testing.T) {
	e := newBridgeEnv()
	e.f.Deps.BridgeNeedsSource = republisher{t: t, e: e}
	s := e.register(t)
	if len(s.Needs) != 1 || s.Needs[0].Server != "ext" {
		t.Fatalf("needs %+v", s.Needs)
	}
	if len(e.br.registered) != 1 || e.repo.row.RegisteredVersion == nil || *e.repo.row.RegisteredVersion != e.repo.row.NeedsVersion {
		t.Fatalf("registered %v, version %v of %d", e.br.registered, e.repo.row.RegisteredVersion, e.repo.row.NeedsVersion)
	}
}

// The bridge-needs job repairs a failed republication, so the registration goes on.
func TestRegisterBridgeSurvivesNoNeeds(t *testing.T) {
	e := newBridgeEnv()
	e.f.Deps.BridgeNeedsSource = republisher{err: errors.New("no catalog")}
	if s := e.register(t); !s.Configured || len(e.br.registered) != 1 {
		t.Fatalf("%+v, registrations %v", s, e.br.registered)
	}
}

// unreadableAfterRepublish publishes the needs and makes the read that follows fail.
type unreadableAfterRepublish struct{ republisher }

func (r unreadableAfterRepublish) RepublishBridgeNeeds(ctx context.Context) error {
	err := r.republisher.RepublishBridgeNeeds(ctx)
	r.e.repo.getErr = errors.New("database gone")
	return err
}

// The row is stored by then, so a failed read is logged and the registration goes on; the job sends
// the needs that were not read.
func TestRegisterBridgeSurvivesAnUnreadableRow(t *testing.T) {
	e := newBridgeEnv()
	var records strings.Builder
	e.f.Deps.Logger = ecoLogger{b: &records}
	e.f.Deps.BridgeNeedsSource = unreadableAfterRepublish{republisher{t: t, e: e}}
	if s := e.register(t); !s.Configured || len(e.br.registered) != 1 {
		t.Fatalf("%+v, registrations %v", s, e.br.registered)
	}
	if !strings.Contains(records.String(), "needs_not_read") || strings.Contains(records.String(), "database gone") {
		t.Fatalf("records %s", records.String())
	}
	e.sync(t)
	if len(e.br.registered) != 2 || *e.repo.row.RegisteredVersion != e.repo.row.NeedsVersion {
		t.Fatalf("registrations %v, version %v of %d", e.br.registered, *e.repo.row.RegisteredVersion, e.repo.row.NeedsVersion)
	}
}
