package app_test

import (
	"context"
	"encoding/json"
	"errors"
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
	ecoIssuer = "https://reg.example"
	ecoRID    = "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"
	ecoCode   = "rlc_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"
	ecoLink   = "https://reg.internal/.well-known/oauth-authorization-server#" + ecoCode
	ecoPEM    = "-----BEGIN PRIVATE KEY-----\nPLAIN-KEY-MATERIAL\n-----END PRIVATE KEY-----\n"
)

// ecoLinks is the one row of the link, with the repository's rules the use cases lean on.
type ecoLinks struct {
	app.EcosystemLinkRepository
	row         *app.EcosystemLink
	generation  int64
	begun       []app.EcosystemLink
	aborted     []int64
	audit       []kernel.AuditEntry
	events      []kernel.Event
	completeErr error
	beforeAbort func()
}

func (l *ecoLinks) Get(context.Context) (*app.EcosystemLink, error) {
	if l.row == nil {
		return nil, nil
	}
	r := *l.row
	return &r, nil
}

func (l *ecoLinks) BeginLink(_ context.Context, r app.EcosystemLink) (int64, bool, error) {
	if l.row != nil && l.row.State != domain.LinkUnlinked && l.row.Source != app.EcosystemSourceEnv {
		return 0, false, nil
	}
	l.begun = append(l.begun, r)
	l.generation++
	r.Generation, r.State = l.generation, domain.LinkLinking
	l.row = &r
	return l.generation, true, nil
}

func (l *ecoLinks) CompleteLink(ctx context.Context, r app.EcosystemLink, audit []kernel.AuditEntry, events []kernel.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.completeErr != nil {
		return l.completeErr
	}
	if l.row == nil || l.row.State != domain.LinkLinking || l.row.Generation != r.Generation {
		return app.ErrLinkAttemptLost
	}
	r.State = domain.LinkLinked
	l.row = &r
	l.audit, l.events = append(l.audit, audit...), append(l.events, events...)
	return nil
}

func (l *ecoLinks) AbortLink(ctx context.Context, generation int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.beforeAbort != nil {
		l.beforeAbort()
	}
	l.aborted = append(l.aborted, generation)
	if l.row != nil && l.row.Generation == generation && l.row.State == domain.LinkLinking {
		l.row = nil
	}
	return nil
}

func (l *ecoLinks) Unlink(_ context.Context, audit []kernel.AuditEntry) error {
	if l.row == nil || l.row.State == domain.LinkUnlinked {
		return nil
	}
	l.row.State, l.row.KeySealed = domain.LinkUnlinked, kernel.SecretBytes{}
	l.audit = append(l.audit, audit...)
	return nil
}

type ecoRegistry struct {
	calls                                  []string
	discoverErr, consumeErr, unlinkSelfErr error
	answer                                 func(*app.LinkedResource)
	code                                   kernel.Secret
	jwk                                    []byte
	during, discovering                    func()
	noEcosystem                            bool
}

func (r *ecoRegistry) Discover(_ context.Context, url string) (domain.RegistryMetadata, error) {
	r.calls = append(r.calls, "discover "+url)
	if r.discovering != nil {
		r.discovering()
	}
	if r.discoverErr != nil {
		return domain.RegistryMetadata{}, r.discoverErr
	}
	var m domain.RegistryMetadata
	err := json.Unmarshal([]byte(`{"issuer":"`+ecoIssuer+`","token_endpoint":"`+ecoIssuer+`/oauth/token",
	  "jwks_uri":"`+ecoIssuer+`/jwks","ecosystem":{"contract_version":"1",
	  "resource_link_endpoint":"`+ecoIssuer+`/api/v1/resource-links",
	  "resource_sections_endpoint":"`+ecoIssuer+`/api/v1/resource/sections",
	  "resource_events_endpoint":"`+ecoIssuer+`/api/v1/resource/events",
	  "resource_link_self_endpoint":"`+ecoIssuer+`/api/v1/resource/link"}}`), &m)
	if r.noEcosystem {
		m.Ecosystem = nil
	}
	return m, err
}

func (r *ecoRegistry) Consume(ctx context.Context, e domain.RegistryEndpoints, code kernel.Secret, jwk []byte) (app.LinkedResource, error) {
	r.calls = append(r.calls, "consume "+e.Link)
	r.code, r.jwk = code, jwk
	if r.during != nil {
		r.during()
	}
	// A real client gives the request up with its context.
	if ctx.Err() != nil {
		return app.LinkedResource{}, &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: "network"}
	}
	if r.consumeErr != nil {
		return app.LinkedResource{}, r.consumeErr
	}
	a := app.LinkedResource{ResourceID: ecoRID, Name: "mcp", Audience: "urn:uuid:" + ecoRID, Issuer: ecoIssuer, CredentialThumbprint: "tp"}
	if r.answer != nil {
		r.answer(&a)
	}
	return a, nil
}

func (r *ecoRegistry) UnlinkSelf(_ context.Context, c app.ResourceCredentials) error {
	r.calls = append(r.calls, "unlink-self "+c.ID)
	return r.unlinkSelfErr
}

func (r *ecoRegistry) Events(context.Context, app.ResourceCredentials, *string) (app.FeedPage, error) {
	return app.FeedPage{}, errors.New("not used")
}

type ecoBox struct{}

func (ecoBox) Seal(plain string) ([]byte, error) { return []byte("sealed:" + reverse(plain)), nil }
func (ecoBox) Open(sealed []byte) (string, error) {
	return reverse(strings.TrimPrefix(string(sealed), "sealed:")), nil
}

func reverse(s string) string {
	b := []byte(s)
	slices.Reverse(b)
	return string(b)
}

// ecoTrust reads the fake row as the adapter does: a link with a key has a resource.
type ecoTrust struct {
	links       *ecoLinks
	invalidated int
	unreadable  bool
}

func (t *ecoTrust) Current(context.Context) (app.EcosystemSnapshot, error) {
	s := app.EcosystemSnapshot{}
	if r := t.links.row; r != nil && !t.unreadable && r.State == domain.LinkLinked {
		s.Resource = &app.ResourceCredentials{ID: r.ResourceID}
	}
	return s, nil
}

func (t *ecoTrust) Invalidate() { t.invalidated++ }

func (t *ecoTrust) CredentialsOf(l app.EcosystemLink) (app.ResourceCredentials, bool) {
	return app.ResourceCredentials{ID: l.ResourceID}, l.KeySealed.IsSet() && !t.unreadable
}

type ecoEnv struct {
	f     *fixture
	links *ecoLinks
	reg   *ecoRegistry
	trust *ecoTrust
	pem   []byte
	log   *strings.Builder
}

type ecoLogger struct{ b *strings.Builder }

func (ecoLogger) Debug(string, ...any) {}

func (l ecoLogger) Warn(msg string, args ...any) {
	b, _ := json.Marshal(append([]any{msg}, args...))
	l.b.Write(b)
}

func newEcoEnv() *ecoEnv {
	e := &ecoEnv{f: newFixture(), links: &ecoLinks{}, reg: &ecoRegistry{}, log: &strings.Builder{}}
	e.trust = &ecoTrust{links: e.links}
	d := &e.f.Deps
	d.Links, d.Registry, d.Trust, d.Box, d.Logger = e.links, e.reg, e.trust, ecoBox{}, ecoLogger{e.log}
	d.NewResourceKey = func() (app.NewResourceKey, error) {
		e.pem = []byte(ecoPEM)
		return app.NewResourceKey{PEM: e.pem, PublicJWK: []byte(`{"kty":"OKP"}`), Thumbprint: "tp"}, nil
	}
	return e
}

func (e *ecoEnv) link(ctx context.Context) (app.EcosystemStatus, error) {
	actor := "admin-1"
	return app.LinkEcosystem(ctx, e.f.Deps, kernel.NewSecret(ecoLink), &actor)
}

// noSecrets: neither the code nor the key is in anything a person reads.
func (e *ecoEnv) noSecrets(t *testing.T, err error) {
	t.Helper()
	audit, jerr := json.Marshal(e.links.audit)
	if jerr != nil {
		t.Fatal(jerr)
	}
	text := string(audit) + e.log.String()
	if err != nil {
		text += err.Error()
	}
	if strings.Contains(text, ecoCode) || strings.Contains(text, "PLAIN-KEY") {
		t.Errorf("a secret leaks: %s", text)
	}
}

func wantRefusal(t *testing.T, err error, code, message string) {
	t.Helper()
	de, ok := domain.AsError(err)
	if !ok || de.Code != code || de.Message != message {
		t.Fatalf("error = %v, want %s: %s", err, code, message)
	}
}

func TestLinkEcosystem(t *testing.T) {
	e := newEcoEnv()
	got, err := e.link(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := app.EcosystemStatus{Source: "link", State: domain.LinkLinked, Issuer: ecoIssuer, ResourceID: ecoRID, ResourceName: "mcp", FeedEnabled: true}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("status %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual([]string{
		"discover https://reg.internal/.well-known/oauth-authorization-server",
		"consume https://reg.internal/api/v1/resource-links",
	}, e.reg.calls) {
		t.Errorf("calls %v", e.reg.calls)
	}
	if e.reg.code.Reveal() != ecoCode || string(e.reg.jwk) != `{"kty":"OKP"}` {
		t.Errorf("consume got code and jwk %s", e.reg.jwk)
	}
	begun := e.links.begun[0]
	if begun.RegistryURL != "https://reg.internal" || begun.Issuer != ecoIssuer || begun.ResourceID != "" {
		t.Errorf("begun %+v", begun)
	}
	if plain, _ := (ecoBox{}).Open(begun.KeySealed.Reveal()); plain != ecoPEM || strings.Contains(string(begun.KeySealed.Reveal()), "PLAIN-KEY") {
		t.Error("the stored key is not the sealed PEM")
	}
	if slices.ContainsFunc(e.pem, func(b byte) bool { return b != 0 }) {
		t.Error("the PEM buffer is not wiped")
	}
	row := e.links.row
	if row.Audience != "urn:uuid:"+ecoRID || row.ResourceName != "mcp" || row.Generation != 1 || !row.KeySealed.IsSet() {
		t.Errorf("row %+v", row)
	}
	actor := "admin-1"
	if !reflect.DeepEqual([]kernel.AuditEntry{{Action: "ecosystem.linked", ActorID: &actor, Meta: map[string]any{
		"issuer": ecoIssuer, "resourceId": ecoRID, "resourceName": "mcp",
	}}}, e.links.audit) {
		t.Errorf("audit %+v", e.links.audit)
	}
	if len(e.links.events) != 1 || e.links.events[0].Type != "identity.ecosystem_linked" {
		t.Errorf("events %+v", e.links.events)
	}
	if e.trust.invalidated == 0 {
		t.Error("the trust snapshot is not invalidated")
	}
	e.noSecrets(t, nil)
}

func TestLinkEcosystemRefusals(t *testing.T) {
	unreachable := func(reason string) error { return &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: reason} }
	const noRegistry, refusedCode = "the agents registry cannot be reached", "the link code was refused"
	for _, c := range []struct {
		name          string
		setup         func(*ecoEnv)
		code, message string
		calls         int
		aborted       int
	}{
		{"configured by environment", func(e *ecoEnv) { e.f.Deps.EnvTrust = true }, "configured_by_environment", "configured by environment", 0, 0},
		{"already linked", func(e *ecoEnv) {
			e.links.row = &app.EcosystemLink{Source: "link", State: domain.LinkLinked}
		}, "already_linked", "already linked", 0, 0},
		{"refused by the registry", func(e *ecoEnv) {
			e.links.row = &app.EcosystemLink{Source: "link", State: domain.LinkRefused}
		}, "already_linked", "already linked", 0, 0},
		{"another attempt in flight", func(e *ecoEnv) {
			e.links.row = &app.EcosystemLink{Source: "link", State: domain.LinkLinking}
		}, "already_linked", "already linked", 0, 0},
		// The early look found nothing; BeginLink is the guard.
		{"linked meanwhile", func(e *ecoEnv) {
			e.reg.discovering = func() { e.links.row = &app.EcosystemLink{Source: "link", State: domain.LinkLinked} }
		}, "already_linked", "already linked", 1, 0},
		{"unreachable at discovery", func(e *ecoEnv) { e.reg.discoverErr = unreachable("network") }, "registry_unreachable", noRegistry, 1, 0},
		{"a registry that cannot link", func(e *ecoEnv) { e.reg.noEcosystem = true }, "registry_unreachable", noRegistry, 1, 0},
		{"code refused", func(e *ecoEnv) {
			e.reg.consumeErr = &app.RegistryError{Err: app.ErrLinkCodeRefused, Reason: "status_4xx"}
		}, "link_code_refused", refusedCode, 2, 1},
		{"unreachable at the exchange", func(e *ecoEnv) { e.reg.consumeErr = unreachable("timeout") }, "registry_unreachable", noRegistry, 2, 1},
		{"another audience", func(e *ecoEnv) {
			e.reg.answer = func(a *app.LinkedResource) { a.Audience = "urn:uuid:11111111-1111-4111-8111-111111111111" }
		}, "registry_unreachable", noRegistry, 2, 1},
		{"another issuer", func(e *ecoEnv) {
			e.reg.answer = func(a *app.LinkedResource) { a.Issuer = "https://evil.example" }
		}, "registry_unreachable", noRegistry, 2, 1},
		{"another key", func(e *ecoEnv) {
			e.reg.answer = func(a *app.LinkedResource) { a.CredentialThumbprint = "other" }
		}, "registry_unreachable", noRegistry, 2, 1},
		// The row is another attempt's now; the resource this one made is given back.
		{"a newer attempt", func(e *ecoEnv) {
			e.reg.during = func() { e.links.row.Generation = 99 }
		}, "already_linked", "already linked", 3, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEcoEnv()
			c.setup(e)
			_, err := e.link(context.Background())
			wantRefusal(t, err, c.code, c.message)
			if len(e.reg.calls) != c.calls || len(e.links.aborted) != c.aborted {
				t.Errorf("calls %v, aborted %v", e.reg.calls, e.links.aborted)
			}
			if len(e.links.audit) != 0 || len(e.links.events) != 0 {
				t.Errorf("audit %v events %v", e.links.audit, e.links.events)
			}
			e.noSecrets(t, err)
		})
	}
}

func TestLinkEcosystemAgainAfterARefusal(t *testing.T) {
	e := newEcoEnv()
	e.reg.consumeErr = &app.RegistryError{Err: app.ErrLinkCodeRefused, Reason: "status_4xx"}
	if _, err := e.link(context.Background()); err == nil {
		t.Fatal("linked with a refused code")
	}
	e.reg.consumeErr = nil
	s, err := e.link(context.Background())
	if err != nil || s.State != domain.LinkLinked {
		t.Fatalf("%+v, %v", s, err)
	}
}

func TestUnlinkEcosystemWhileAnAttemptIsInFlight(t *testing.T) {
	e := newEcoEnv()
	e.reg.during = func() {
		s, err := app.UnlinkEcosystem(context.Background(), e.f.Deps, nil)
		if err != nil || s.State != "" || s.RemoteFailed {
			t.Errorf("unlink: %+v, %v", s, err)
		}
	}
	_, err := e.link(context.Background())
	wantRefusal(t, err, "registry_unreachable", "the agents registry cannot be reached")
	if !reflect.DeepEqual(e.links.aborted, []int64{1}) || e.links.row != nil {
		t.Errorf("aborted %v, row %+v", e.links.aborted, e.links.row)
	}
	// The registry made a resource for the attempt: it is told to drop it.
	if last := e.reg.calls[len(e.reg.calls)-1]; last != "unlink-self "+ecoRID {
		t.Errorf("calls %v", e.reg.calls)
	}
	if len(e.links.audit) != 0 || len(e.links.events) != 0 {
		t.Errorf("audit %v events %v", e.links.audit, e.links.events)
	}
	e.noSecrets(t, err)
}

// The attempt completes between the unlink's read and its abort: the link is then unlinked.
func TestUnlinkEcosystemOverAnAttemptThatCompletes(t *testing.T) {
	e := newEcoEnv()
	e.links.row = linkedRow()
	e.links.row.State = domain.LinkLinking
	e.links.beforeAbort = func() { e.links.row = linkedRow(); e.links.row.Generation = 8 }
	s, err := app.UnlinkEcosystem(context.Background(), e.f.Deps, nil)
	if err != nil || s.State != domain.LinkUnlinked {
		t.Fatalf("%+v, %v", s, err)
	}
	if len(e.links.audit) != 1 || e.links.audit[0].Meta["resourceId"] != ecoRID {
		t.Errorf("audit %+v", e.links.audit)
	}
}

func TestEcosystemWithoutATrust(t *testing.T) {
	e := newEcoEnv()
	e.links.row, e.f.Deps.Trust = linkedRow(), nil
	s, err := app.GetEcosystemStatus(context.Background(), e.f.Deps)
	if err != nil || s.State != domain.LinkLinked || s.FeedEnabled {
		t.Fatalf("%+v, %v", s, err)
	}
	s, err = app.UnlinkEcosystem(context.Background(), e.f.Deps, nil)
	if err != nil || s.State != domain.LinkUnlinked || !s.RemoteFailed {
		t.Fatalf("%+v, %v", s, err)
	}
}

// A client that goes away must neither leave the attempt standing nor lose a consumed code.
func TestLinkEcosystemCallerGone(t *testing.T) {
	for _, fails := range []bool{true, false} {
		e := newEcoEnv()
		ctx, cancel := context.WithCancel(context.Background())
		e.reg.during = cancel
		if fails {
			e.reg.consumeErr = &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: "network"}
		}
		_, _ = e.link(ctx)
		if fails && (len(e.links.aborted) != 1 || e.links.row != nil) {
			t.Errorf("not aborted: %v %+v", e.links.aborted, e.links.row)
		}
		if !fails && (e.links.row == nil || e.links.row.State != domain.LinkLinked) {
			t.Errorf("not completed: %+v", e.links.row)
		}
	}
}

// A newer link of the same resource stands where the attempt was: giving the attempt's resource
// back would unlink that link too.
func TestLinkEcosystemLostToALinkOfTheSameResource(t *testing.T) {
	e := newEcoEnv()
	e.reg.during = func() { e.links.row = linkedRow() }
	_, err := e.link(context.Background())
	wantRefusal(t, err, "already_linked", "already linked")
	if slices.Contains(e.reg.calls, "unlink-self "+ecoRID) {
		t.Errorf("the standing link's resource was unlinked: %v", e.reg.calls)
	}
}

// An abandoned attempt and a row of the variables do not stop a new link.
func TestLinkEcosystemOverARowThatDoesNotStand(t *testing.T) {
	for _, row := range []app.EcosystemLink{
		{Source: "link", State: domain.LinkUnlinked},
		{Source: "env", State: domain.LinkLinked},
	} {
		e := newEcoEnv()
		e.links.row = &row
		if s, err := e.link(context.Background()); err != nil || s.State != domain.LinkLinked {
			t.Errorf("%s %s: %+v, %v", row.Source, row.State, s, err)
		}
	}
	e := newEcoEnv()
	e.links.row = &app.EcosystemLink{Source: "link", State: domain.LinkLinking, Abandoned: true}
	_, _ = e.link(context.Background())
	if len(e.reg.calls) == 0 {
		t.Error("an abandoned attempt stopped a new one before discovery")
	}
}

func TestLinkEcosystemInvalidString(t *testing.T) {
	e := newEcoEnv()
	_, err := app.LinkEcosystem(context.Background(), e.f.Deps, kernel.NewSecret("nonsense#"+ecoCode), nil)
	wantRefusal(t, err, domain.CodeInvalidInput, "link: must be the link string from the agents registry")
	if len(e.reg.calls) != 0 {
		t.Errorf("calls %v", e.reg.calls)
	}
}

func linkedRow() *app.EcosystemLink {
	return &app.EcosystemLink{
		Source: "link", State: domain.LinkLinked, Issuer: ecoIssuer, ResourceID: ecoRID, ResourceName: "mcp",
		KeySealed: kernel.NewSecretBytes([]byte("sealed:x")), Generation: 7,
	}
}

func TestUnlinkEcosystem(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*ecoEnv)
		calls int
		told  string
	}{
		{"told", func(*ecoEnv) {}, 1, "done"},
		{"registry gone", func(e *ecoEnv) {
			e.reg.unlinkSelfErr = &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: "network"}
		}, 1, "failed"},
		{"key unreadable", func(e *ecoEnv) { e.trust.unreadable = true }, 0, "failed"},
		// The variables beside a link stop the start, and the start's error names this command.
		{"variables set beside the link", func(e *ecoEnv) { e.f.Deps.EnvTrust = true }, 1, "done"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEcoEnv()
			e.links.row = linkedRow()
			c.setup(e)
			s, err := app.UnlinkEcosystem(context.Background(), e.f.Deps, nil)
			if err != nil {
				t.Fatal(err)
			}
			if s.State != domain.LinkUnlinked || s.FeedEnabled || s.RemoteFailed != (c.told == "failed") {
				t.Errorf("status %+v", s)
			}
			if len(e.reg.calls) != c.calls || e.links.row.State != domain.LinkUnlinked {
				t.Errorf("calls %v row %+v", e.reg.calls, e.links.row)
			}
			if !reflect.DeepEqual([]kernel.AuditEntry{{Action: "ecosystem.unlinked", Meta: map[string]any{
				"issuer": ecoIssuer, "resourceId": ecoRID, "remote": c.told,
			}}}, e.links.audit) {
				t.Errorf("audit %+v", e.links.audit)
			}
			if e.trust.invalidated == 0 {
				t.Error("the trust snapshot is not invalidated")
			}
		})
	}
}

func TestUnlinkEcosystemRefusedAndIdle(t *testing.T) {
	for _, c := range []struct {
		name string
		row  *app.EcosystemLink
		env  bool
		code string
	}{
		{"a row of the variables", &app.EcosystemLink{Source: "env", State: domain.LinkLinked}, true, "configured_by_environment"},
		{"a row of variables since removed", &app.EcosystemLink{Source: "env", State: domain.LinkLinked}, false, "configured_by_environment"},
		{"variables, no row", nil, true, "configured_by_environment"},
		{"no link", nil, false, ""},
		{"unlinked already", &app.EcosystemLink{Source: "link", State: domain.LinkUnlinked}, false, ""},
	} {
		e := newEcoEnv()
		e.links.row, e.f.Deps.EnvTrust = c.row, c.env
		_, err := app.UnlinkEcosystem(context.Background(), e.f.Deps, nil)
		if c.code == "" && err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if c.code != "" {
			wantRefusal(t, err, c.code, "configured by environment")
		}
		if len(e.reg.calls) != 0 || len(e.links.audit) != 0 {
			t.Errorf("%s: %v %v", c.name, e.reg.calls, e.links.audit)
		}
	}
}

func TestGetEcosystemStatus(t *testing.T) {
	ok := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		setup func(*ecoEnv)
		want  app.EcosystemStatus
	}{
		{"no link", func(*ecoEnv) {}, app.EcosystemStatus{}},
		{"linked", func(e *ecoEnv) {
			e.links.row = linkedRow()
			e.links.row.FeedOKAt = &ok
		}, app.EcosystemStatus{Source: "link", State: domain.LinkLinked, Issuer: ecoIssuer, ResourceID: ecoRID, ResourceName: "mcp", FeedEnabled: true, FeedLastSuccessAt: &ok}},
		{
			"key unreadable", func(e *ecoEnv) { e.links.row, e.trust.unreadable = linkedRow(), true },
			app.EcosystemStatus{Source: "link", State: domain.LinkLinked, Issuer: ecoIssuer, ResourceID: ecoRID, ResourceName: "mcp"},
		},
		{"a row of variables since removed", func(e *ecoEnv) {
			e.links.row = &app.EcosystemLink{Source: "env", State: domain.LinkLinked, Issuer: ecoIssuer}
		}, app.EcosystemStatus{}},
	} {
		e := newEcoEnv()
		c.setup(e)
		got, err := app.GetEcosystemStatus(context.Background(), e.f.Deps)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(c.want, got) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if e.trust.invalidated != 0 {
			t.Errorf("%s: reading the status invalidates the trust snapshot", c.name)
		}
	}
}
