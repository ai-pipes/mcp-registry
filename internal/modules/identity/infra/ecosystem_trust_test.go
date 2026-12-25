package infra_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
)

// trustLinks is a link store that answers Get only and counts the reads.
type trustLinks struct {
	app.EcosystemLinkRepository
	row   *app.EcosystemLink
	err   error
	reads int
}

func (l *trustLinks) Get(context.Context) (*app.EcosystemLink, error) {
	l.reads++
	if l.err != nil || l.row == nil {
		return nil, l.err
	}
	row := *l.row
	return &row, nil
}

// trustBox seals by prefixing.
type trustBox struct{}

func (trustBox) Seal(plain string) ([]byte, error) { return []byte("sealed:" + plain), nil }

func (trustBox) Open(sealed []byte) (string, error) {
	plain, ok := strings.CutPrefix(string(sealed), "sealed:")
	if !ok {
		return "", errors.New("cannot open")
	}
	return plain, nil
}

type builtVerifier struct {
	app.CallTokenVerifier
	issuer, audience, jwks string
}

type trustFixture struct {
	links *trustLinks
	clock *ctClock
	log   bytes.Buffer
	built []*builtVerifier
	trust *infra.EcosystemTrust
}

func newTrust(env *infra.EnvTrust) *trustFixture {
	f := &trustFixture{links: &trustLinks{}, clock: &ctClock{t: ctStart}}
	f.trust = infra.NewEcosystemTrust(infra.EcosystemTrustConfig{
		Env: env, Links: f.links, Box: trustBox{}, Clock: f.clock,
		Logger: slog.New(slog.NewTextHandler(&f.log, nil)),
		Verifiers: func(issuer, audience, jwks string) app.CallTokenVerifier {
			v := &builtVerifier{issuer: issuer, audience: audience, jwks: jwks}
			f.built = append(f.built, v)
			return v
		},
	})
	return f
}

func (f *trustFixture) current(t *testing.T) app.EcosystemSnapshot {
	t.Helper()
	s, err := f.trust.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const trustResource = "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"

func envTrust() *infra.EnvTrust {
	return &infra.EnvTrust{
		Issuer: "https://reg.example", Audience: "urn:uuid:" + trustResource,
		JWKSURL: "http://reg.internal/jwks", ResourceName: "mcp", RegistryURL: "http://reg.internal/",
	}
}

func sealedKey(t *testing.T) kernel.SecretBytes {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := trustBox{}.Seal(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
	if err != nil {
		t.Fatal(err)
	}
	return kernel.NewSecretBytes(sealed)
}

var trustThreshold = time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)

func linkRow(t *testing.T, state domain.LinkState, generation int64) *app.EcosystemLink {
	t.Helper()
	l := &app.EcosystemLink{
		Source: app.EcosystemSourceLink, State: state, Issuer: "https://linked.example",
		RegistryURL: "https://linked.internal", Generation: generation,
		ResourceID: trustResource, ResourceName: "gw", Audience: "urn:uuid:" + trustResource,
		Endpoints: domain.RegistryEndpoints{ //nolint:gosec // G101: addresses of a fake registry, not credentials
			Issuer: "https://linked.example", JWKS: "https://linked.internal/jwks",
			Token: "https://linked.internal/oauth/token", Events: "https://linked.internal/events",
		},
		NotBefore: trustThreshold,
	}
	if state != domain.LinkUnlinked {
		l.KeySealed = sealedKey(t)
	}
	return l
}

func TestTrustFromEnv(t *testing.T) {
	t.Run("no row: linked, the resource from the file key and the registry URL", func(t *testing.T) {
		env := envTrust()
		env.Key = infra.NewResourceKey(rcEdKey(t))
		f := newTrust(env)
		s := f.current(t)
		if !s.Configured || s.Verifier == nil || s.ResourceName != "mcp" ||
			s.Link != (domain.LinkView{State: domain.LinkLinked}) {
			t.Fatalf("snapshot = %+v", s)
		}
		if v := f.built[0]; v.issuer != env.Issuer || v.audience != env.Audience || v.jwks != env.JWKSURL {
			t.Fatalf("verifier = %+v", v)
		}
		want := domain.RegistryEndpoints{ //nolint:gosec // G101: addresses of a fake registry, not credentials
			Issuer: env.Issuer, JWKS: env.JWKSURL,
			Token:    "http://reg.internal/oauth/token",
			Link:     "http://reg.internal/api/v1/resource-links",
			Sections: "http://reg.internal/api/v1/resource/sections",
			Events:   "http://reg.internal/api/v1/resource/events",
			Self:     "http://reg.internal/api/v1/resource/link",
		}
		r := s.Resource
		if r == nil || r.ID != trustResource || r.Name != "mcp" || r.Issuer != env.Issuer || r.Endpoints != want || r.Key == nil {
			t.Fatalf("resource = %+v", r)
		}
	})
	t.Run("without a key there is no resource", func(t *testing.T) {
		if s := newTrust(envTrust()).current(t); !s.Configured || s.Resource != nil {
			t.Fatalf("snapshot = %+v", s)
		}
	})
	for _, state := range []domain.LinkState{domain.LinkLinked, domain.LinkRefused} {
		t.Run("the env row gives the state and the threshold: "+string(state), func(t *testing.T) {
			f := newTrust(envTrust())
			row := envTrust().Link()
			row.State, row.NotBefore, row.Generation = state, trustThreshold, 4
			f.links.row = &row
			s := f.current(t)
			if s.Link != (domain.LinkView{State: state, NotBefore: trustThreshold}) {
				t.Fatalf("link = %+v", s.Link)
			}
			if (s.Verifier == nil) != (state != domain.LinkLinked) {
				t.Fatalf("verifier = %v", s.Verifier)
			}
		})
	}
	// At start this is an error; a replica that runs while another one links refuses everything.
	t.Run("a standing link beside the variables refuses everything", func(t *testing.T) {
		env := envTrust()
		env.Key = infra.NewResourceKey(rcEdKey(t))
		for _, state := range []domain.LinkState{domain.LinkLinking, domain.LinkLinked, domain.LinkRefused} {
			f := newTrust(env)
			f.links.row = linkRow(t, state, 7)
			s := f.current(t)
			if !s.Configured || s.Verifier != nil || s.Link.State == domain.LinkLinked || s.Resource != nil {
				t.Fatalf("%s: snapshot = %+v", state, s)
			}
		}
	})
	t.Run("an unlinked row leaves the variables in force, its threshold kept", func(t *testing.T) {
		f := newTrust(envTrust())
		f.links.row = linkRow(t, domain.LinkUnlinked, 7)
		s := f.current(t)
		if s.Verifier == nil || s.Link != (domain.LinkView{State: domain.LinkLinked, NotBefore: trustThreshold}) {
			t.Fatalf("snapshot = %+v", s)
		}
	})
}

// The stored env row is another configuration's than this process's: another replica stored it, and
// this one reads no revocations for what it trusts.
func TestTrustEnvRowOfAnotherConfiguration(t *testing.T) {
	for name, change := range map[string]func(*app.EcosystemLink){
		"issuer":   func(l *app.EcosystemLink) { l.Issuer = "https://other.example" },
		"resource": func(l *app.EcosystemLink) { l.ResourceID = "1d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01" },
		"audience": func(l *app.EcosystemLink) { l.Audience = "urn:other" },
		"feed":     func(l *app.EcosystemLink) { l.Endpoints.Events = "https://other.example/events" },
	} {
		t.Run(name, func(t *testing.T) {
			env := envTrust()
			env.Key = infra.NewResourceKey(rcEdKey(t))
			f := newTrust(env)
			row := env.Link()
			other := row
			change(&other)
			f.links.row = &other
			for range 2 {
				s := f.current(t)
				if !s.Configured || !s.ConfigurationMismatch || s.Verifier != nil || s.Resource != nil || s.Link.State != domain.LinkUnlinked {
					t.Fatalf("snapshot = %+v", s)
				}
				f.clock.Advance(infra.EcosystemTrustTTL)
			}
			logged := f.log.String()
			if strings.Count(logged, "level=ERROR") != 1 || strings.Contains(logged, "example") || strings.Contains(logged, trustResource) {
				t.Fatalf("log = %s", logged)
			}
			// The episode ends with the row of this configuration; the next one is logged again.
			f.links.row = &row
			if s := f.current(t); s.ConfigurationMismatch || s.Verifier == nil {
				t.Fatalf("snapshot = %+v", s)
			}
			f.clock.Advance(infra.EcosystemTrustTTL)
			f.links.row = &other
			f.current(t)
			if n := strings.Count(f.log.String(), "level=ERROR"); n != 2 {
				t.Fatalf("%d errors", n)
			}
		})
	}
}

func TestTrustFromLink(t *testing.T) {
	t.Run("linked", func(t *testing.T) {
		f := newTrust(nil)
		f.links.row = linkRow(t, domain.LinkLinked, 3)
		s := f.current(t)
		if !s.Configured || s.Verifier == nil || s.ResourceName != "gw" ||
			s.Link != (domain.LinkView{State: domain.LinkLinked, NotBefore: trustThreshold}) {
			t.Fatalf("snapshot = %+v", s)
		}
		if v := f.built[0]; v.issuer != "https://linked.example" || v.audience != "urn:uuid:"+trustResource || v.jwks != "https://linked.internal/jwks" {
			t.Fatalf("verifier = %+v", v)
		}
		r := s.Resource
		if r == nil || r.ID != trustResource || r.Name != "gw" || r.Issuer != "https://linked.example" ||
			r.Endpoints != f.links.row.Endpoints || r.Key == nil {
			t.Fatalf("resource = %+v", r)
		}
	})
	t.Run("refused keeps the key, for the feed, and verifies nothing", func(t *testing.T) {
		f := newTrust(nil)
		f.links.row = linkRow(t, domain.LinkRefused, 3)
		s := f.current(t)
		if !s.Configured || s.Verifier != nil || s.Link.State != domain.LinkRefused || s.Resource == nil {
			t.Fatalf("snapshot = %+v", s)
		}
	})
	for _, state := range []domain.LinkState{domain.LinkUnlinked, domain.LinkLinking} {
		t.Run(string(state), func(t *testing.T) {
			f := newTrust(nil)
			f.links.row = linkRow(t, state, 3)
			s := f.current(t)
			if !s.Configured || s.Verifier != nil || s.Link.State != state || s.Resource != nil {
				t.Fatalf("snapshot = %+v", s)
			}
		})
	}
	t.Run("never configured: no row, or an env row without the variables", func(t *testing.T) {
		for _, row := range []*app.EcosystemLink{nil, {Source: app.EcosystemSourceEnv, State: domain.LinkLinked, Generation: 2}} {
			f := newTrust(nil)
			f.links.row = row
			if s := f.current(t); s.Configured || s.Verifier != nil || s.Resource != nil {
				t.Fatalf("row %+v: snapshot = %+v", row, s)
			}
		}
	})
}

func TestTrustCachesTwoSeconds(t *testing.T) {
	f := newTrust(nil)
	f.links.row = linkRow(t, domain.LinkLinked, 3)
	first := f.current(t).Verifier
	f.clock.Advance(time.Second)
	if f.current(t); f.links.reads != 1 {
		t.Fatalf("reads = %d within a second, want 1", f.links.reads)
	}
	f.clock.Advance(time.Second)
	if s := f.current(t); f.links.reads != 2 || s.Verifier != first {
		t.Fatalf("reads = %d, same verifier %v: want a second read and the same verifier", f.links.reads, s.Verifier == first)
	}
	// Refused and linked again: one generation, so the key set cache stays.
	f.links.row.State = domain.LinkRefused
	f.clock.Advance(infra.EcosystemTrustTTL)
	f.current(t)
	f.links.row.State = domain.LinkLinked
	f.clock.Advance(infra.EcosystemTrustTTL)
	if s := f.current(t); s.Verifier != first {
		t.Fatal("a new verifier for the same generation")
	}
	f.links.row = linkRow(t, domain.LinkLinked, 9)
	f.clock.Advance(infra.EcosystemTrustTTL)
	if s := f.current(t); s.Verifier == first || len(f.built) != 2 {
		t.Fatalf("built = %d, want a new verifier for a new generation", len(f.built))
	}
}

func TestTrustReadError(t *testing.T) {
	boom := errors.New("SECRET database detail")
	f := newTrust(nil)
	f.links.err = boom
	if _, err := f.trust.Current(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("without a cache: err = %v", err)
	}
	f.links.err, f.links.row = nil, linkRow(t, domain.LinkLinked, 3)
	f.clock.Advance(infra.EcosystemTrustTTL)
	good := f.current(t)

	f.links.err = boom
	f.clock.Advance(infra.EcosystemTrustTTL)
	s := f.current(t)
	if s.Verifier != good.Verifier || s.Link != good.Link {
		t.Fatalf("snapshot = %+v, want the cached one", s)
	}
	if got := f.log.String(); !strings.Contains(got, "level=WARN") || strings.Contains(got, "SECRET") {
		t.Fatalf("log: %s", got)
	}
	// The failed read is not repeated at every request.
	reads := f.links.reads
	if f.current(t); f.links.reads != reads {
		t.Fatalf("reads = %d, want %d", f.links.reads, reads)
	}
}

// A cancelled request must not leave its error for the others.
func TestTrustReadOutlivesTheRequest(t *testing.T) {
	f := newTrust(nil)
	links := &ctxLinks{}
	trust := infra.NewEcosystemTrust(infra.EcosystemTrustConfig{Links: links, Clock: f.clock})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := trust.Current(ctx); err != nil {
		t.Fatal(err)
	}
}

type ctxLinks struct{ app.EcosystemLinkRepository }

func (ctxLinks) Get(ctx context.Context) (*app.EcosystemLink, error) { return nil, ctx.Err() }

// The publisher takes the resource from each call: the key of the snapshot in force.
func TestResourcePublisherPublishesAs(t *testing.T) {
	reg := newRCRegistry(t)
	key := rcEdKey(t)
	p := infra.NewResourcePublisher(infra.ResourcePublisherConfig{})
	env := envTrust()
	env.RegistryURL, env.Issuer, env.Key = reg.URL, rcIssuer, infra.NewResourceKey(key)
	env.Audience = "urn:uuid:" + rcResource
	r := newTrust(env).current(t).Resource
	if r == nil {
		t.Fatal("no resource")
	}
	if err := p.PublishSections(context.Background(), *r, gitSection); err != nil {
		t.Fatal(err)
	}
}

// Without the key the feed cannot be read, so a link that looks usable trusts nothing: one error
// record for each such episode, not one for each read.
func TestTrustUnreadableKey(t *testing.T) {
	for _, state := range []domain.LinkState{domain.LinkLinked, domain.LinkRefused} {
		t.Run(string(state), func(t *testing.T) {
			f := newTrust(nil)
			f.links.row = linkRow(t, state, 3)
			f.links.row.KeySealed = kernel.NewSecretBytes([]byte("SECRET-other-box"))
			read := func() app.EcosystemSnapshot {
				s := f.current(t)
				f.clock.Advance(infra.EcosystemTrustTTL)
				return s
			}
			errorsLogged := func() int { return strings.Count(f.log.String(), "level=ERROR") }
			for range 3 {
				s := read()
				if !s.Configured || s.Verifier != nil || s.Resource != nil || !s.KeyUnreadable || s.Link.State != state {
					t.Fatalf("snapshot = %+v", s)
				}
			}
			if errorsLogged() != 1 || strings.Contains(f.log.String(), "SECRET-") {
				t.Fatalf("log: %s", f.log.String())
			}
			f.links.row.KeySealed = sealedKey(t)
			if s := read(); s.KeyUnreadable || s.Resource == nil || (s.Verifier == nil) != (state != domain.LinkLinked) {
				t.Fatalf("readable again: snapshot = %+v", s)
			}
			f.links.row.KeySealed = kernel.SecretBytes{}
			read()
			read()
			if errorsLogged() != 2 {
				t.Fatalf("a second episode: log: %s", f.log.String())
			}
		})
	}
}

// An error says whether call tokens are known to be configured, which the variables alone tell.
func TestTrustReadErrorConfigured(t *testing.T) {
	for _, env := range []*infra.EnvTrust{nil, envTrust()} {
		f := newTrust(env)
		f.links.err = errors.New("down")
		for range 2 {
			s, err := f.trust.Current(context.Background())
			if err == nil || s.Configured != (env != nil) || s.Verifier != nil || s.Resource != nil {
				t.Fatalf("env %v: snapshot = %+v, err = %v", env != nil, s, err)
			}
		}
	}
}

func TestTrustInvalidate(t *testing.T) {
	f := newTrust(nil)
	if f.current(t).Configured {
		t.Fatal("configured without a row")
	}
	f.links.row = linkRow(t, domain.LinkLinked, 1)
	f.trust.Invalidate()
	if !f.current(t).Configured || f.links.reads != 2 {
		t.Fatalf("the new link is not read: %d reads", f.links.reads)
	}
}

func TestTrustCredentialsOf(t *testing.T) {
	f := newTrust(envTrust())
	row := linkRow(t, domain.LinkLinked, 1)
	c, ok := f.trust.CredentialsOf(*row)
	if !ok || c.ID != trustResource || c.Name != "gw" || c.Issuer != row.Issuer || c.Endpoints != row.Endpoints || c.Key == nil {
		t.Fatalf("%+v %t", c, ok)
	}
	row.KeySealed = kernel.NewSecretBytes([]byte("other"))
	if _, ok := f.trust.CredentialsOf(*row); ok {
		t.Fatal("credentials without a key that opens")
	}
}

func TestGenerateResourceKey(t *testing.T) {
	k, err := infra.GenerateResourceKey()
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(k.PEM)
	if block == nil {
		t.Fatal("no PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal("not PKCS#8")
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		t.Fatalf("%T", parsed)
	}
	jwk, thumbprint, err := infra.PublicJWK(priv)
	if err != nil || !bytes.Equal(jwk, k.PublicJWK) || thumbprint != k.Thumbprint {
		t.Fatalf("public half: %s %s, %v", k.PublicJWK, k.Thumbprint, err)
	}
	other, err := infra.GenerateResourceKey()
	if err != nil || other.Thumbprint == k.Thumbprint {
		t.Fatal("the same key twice", err)
	}
}
