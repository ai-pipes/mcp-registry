package infra

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	// EcosystemTrustTTL is how long a replica uses what it read of the link.
	EcosystemTrustTTL = 2 * time.Second
	// trustReadTimeout bounds one read of the link.
	trustReadTimeout = 5 * time.Second
)

var resourceAudience = regexp.MustCompile(`^urn:uuid:([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// EnvTrust is the agents registry the CALL_TOKEN_* variables name.
type EnvTrust struct {
	Issuer, Audience, JWKSURL, ResourceName, RegistryURL string
	// Key is the resource's private key; nil: no feed and no publication.
	Key app.ResourceKey
}

// endpoints are the fixed paths of the registry under RegistryURL; the key set has its own address.
func (e EnvTrust) endpoints() domain.RegistryEndpoints {
	base := strings.TrimRight(e.RegistryURL, "/")
	return domain.RegistryEndpoints{
		Issuer: e.Issuer, JWKS: e.JWKSURL,
		Token:    base + "/oauth/token",
		Link:     base + "/api/v1/resource-links",
		Sections: base + "/api/v1/resource/sections",
		Events:   base + "/api/v1/resource/events",
		Self:     base + "/api/v1/resource/link",
	}
}

// resourceID is the resource's UUID, the audience without urn:uuid:, or "" for another audience.
func (e EnvTrust) resourceID() string {
	if m := resourceAudience.FindStringSubmatch(e.Audience); m != nil {
		return m[1]
	}
	return ""
}

// Link is the row the variables are stored as (app.EcosystemLinkRepository.SyncEnv).
func (e EnvTrust) Link() app.EcosystemLink {
	return app.EcosystemLink{
		Source: app.EcosystemSourceEnv, State: domain.LinkLinked, Issuer: e.Issuer, RegistryURL: e.RegistryURL,
		Endpoints: e.endpoints(), ResourceID: e.resourceID(), ResourceName: e.ResourceName, Audience: e.Audience,
	}
}

// stored is whether the env row l is the one these variables store.
func (e EnvTrust) stored(l app.EcosystemLink) bool {
	return l.Issuer == e.Issuer && l.ResourceID == e.resourceID() && l.Audience == e.Audience &&
		l.Endpoints.Events == e.endpoints().Events
}

// EcosystemTrustConfig is what the trust snapshot is built from.
type EcosystemTrustConfig struct {
	Env       *EnvTrust // nil: the variables are unset
	Links     app.EcosystemLinkRepository
	Box       kernel.SecretBox
	Verifiers func(issuer, audience, jwks string) app.CallTokenVerifier
	Clock     kernel.Clock // nil: the system clock
	Logger    *slog.Logger // nil: discard
}

// EcosystemTrust implements app.EcosystemTrust: the link row, or the variables with the state of
// their row, read at most once per EcosystemTrustTTL. A read that fails keeps the last snapshot;
// with none it is an error, whose snapshot only says Configured when the variables are set.
type EcosystemTrust struct {
	cfg EcosystemTrustConfig

	mu     sync.Mutex
	read   time.Time // of the last read, failed or not; zero: none yet
	cached *app.EcosystemSnapshot
	err    error // of the last read, while nothing is cached

	// The verifiers keep their key sets: one for the variables, one per generation of a link.
	envVerifier  app.CallTokenVerifier
	linkVerifier app.CallTokenVerifier
	generation   int64
	// keyUnreadable is that the current episode of a key that cannot be opened has been logged.
	keyUnreadable bool
	// mismatch is that the current episode of a row the variables did not store has been logged.
	mismatch bool
}

var _ app.EcosystemTrust = (*EcosystemTrust)(nil)

// NewEcosystemTrust builds the adapter; it reads nothing.
func NewEcosystemTrust(cfg EcosystemTrustConfig) *EcosystemTrust {
	if cfg.Clock == nil {
		cfg.Clock = kernel.SystemClock{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &EcosystemTrust{cfg: cfg}
}

// Current implements app.EcosystemTrust.
func (t *EcosystemTrust) Current(ctx context.Context) (app.EcosystemSnapshot, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.cfg.Clock.Now()
	if t.read.IsZero() || now.Sub(t.read) >= EcosystemTrustTTL || now.Before(t.read) {
		t.refresh(ctx)
		t.read = now
	}
	if t.cached == nil {
		return app.EcosystemSnapshot{Configured: t.cfg.Env != nil}, t.err
	}
	return *t.cached, nil
}

// Invalidate implements app.EcosystemTrust.
func (t *EcosystemTrust) Invalidate() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.read = time.Time{}
}

// CredentialsOf implements app.EcosystemTrust.
func (t *EcosystemTrust) CredentialsOf(l app.EcosystemLink) (app.ResourceCredentials, bool) {
	key, ok := t.openKey(l.KeySealed)
	if !ok {
		return app.ResourceCredentials{}, false
	}
	return credentialsOf(l, key), true
}

func credentialsOf(l app.EcosystemLink, key crypto.Signer) app.ResourceCredentials {
	return app.ResourceCredentials{
		ID: l.ResourceID, Name: l.ResourceName, Issuer: l.Issuer, Endpoints: l.Endpoints, Key: NewResourceKey(key),
	}
}

func (t *EcosystemTrust) refresh(ctx context.Context) {
	// The read serves every request: the one that started it may be cancelled.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), trustReadTimeout)
	defer cancel()
	row, err := t.cfg.Links.Get(ctx)
	if err != nil {
		t.err = err
		if t.cached != nil {
			t.cfg.Logger.WarnContext(ctx, "ecosystem link not read, keeping the last one",
				slog.String("error", kernel.ErrorLabel(err)))
		}
		return
	}
	var s app.EcosystemSnapshot
	switch {
	case t.cfg.Env != nil:
		s = t.fromEnv(ctx, row)
	// A row of the variables, with them unset, is no configuration.
	case row != nil && row.Source == app.EcosystemSourceLink:
		s = t.fromLink(ctx, row)
	}
	// The episode ends once the key opens, or there is no key to open.
	if !s.KeyUnreadable {
		t.keyUnreadable = false
	}
	if !s.ConfigurationMismatch {
		t.mismatch = false
	}
	t.cached, t.err = &s, nil
}

// fromEnv is the snapshot of the variables. row is the stored link: the variables' own row gives
// the state and the threshold the feed left; without a row (nothing stored yet) the link stands.
// Any other row refuses every token: a link made with a link string in any state, or a row of the
// variables with other values (another replica's configuration). The feed of what this process
// would accept is then not read, so revocations would go unseen. A start repairs it (SyncEnv) or,
// beside a standing link, refuses to run.
func (t *EcosystemTrust) fromEnv(ctx context.Context, row *app.EcosystemLink) app.EcosystemSnapshot {
	env := t.cfg.Env
	s := app.EcosystemSnapshot{Configured: true, ResourceName: env.ResourceName, Link: domain.LinkView{State: domain.LinkLinked}}
	if row != nil {
		s.Link.NotBefore = row.NotBefore
		if row.Source != app.EcosystemSourceEnv || !env.stored(*row) {
			s.Link.State, s.ConfigurationMismatch = domain.LinkUnlinked, true
			if !t.mismatch {
				t.mismatch = true
				t.cfg.Logger.ErrorContext(ctx, "the stored ecosystem link is not of this CALL_TOKEN_* configuration: call tokens are refused")
			}
			return s
		}
		s.Link.State = row.State
	}
	if s.Link.State == domain.LinkLinked {
		if t.envVerifier == nil {
			t.envVerifier = t.cfg.Verifiers(env.Issuer, env.Audience, env.JWKSURL)
		}
		s.Verifier = t.envVerifier
	}
	if env.Key != nil {
		s.Resource = &app.ResourceCredentials{
			ID: env.resourceID(), Name: env.ResourceName, Issuer: env.Issuer, Endpoints: env.endpoints(), Key: env.Key,
		}
	}
	return s
}

func (t *EcosystemTrust) fromLink(ctx context.Context, row *app.EcosystemLink) app.EcosystemSnapshot {
	s := app.EcosystemSnapshot{
		Configured: true, ResourceName: row.ResourceName,
		Link: domain.LinkView{State: row.State, NotBefore: row.NotBefore},
	}
	if row.State != domain.LinkLinked && row.State != domain.LinkRefused {
		return s
	}
	key, ok := t.openKey(row.KeySealed)
	if !ok {
		// Fail closed: a link whose feed cannot be read trusts nothing.
		s.KeyUnreadable = true
		if !t.keyUnreadable {
			t.keyUnreadable = true
			t.cfg.Logger.ErrorContext(ctx, "ecosystem resource key cannot be opened: call tokens are refused until it can or the gateway is linked again")
		}
		return s
	}
	if row.State == domain.LinkLinked {
		if t.linkVerifier == nil || t.generation != row.Generation {
			t.linkVerifier, t.generation = t.cfg.Verifiers(row.Issuer, row.Audience, row.Endpoints.JWKS), row.Generation
		}
		s.Verifier = t.linkVerifier
	}
	c := credentialsOf(*row, key)
	s.Resource = &c
	return s
}

// openKey is the private key of a link (openSealedKey).
func (t *EcosystemTrust) openKey(sealed kernel.SecretBytes) (crypto.Signer, bool) {
	return openSealedKey(t.cfg.Box, sealed)
}

// errSealedKey is all that is told of a sealed key that does not open.
var errSealedKey = errors.New("the sealed key cannot be opened")

// OpenResourceKey opens the sealed key of a link or of the bridge (app.Deps.OpenKey).
func OpenResourceKey(box kernel.SecretBox, sealed kernel.SecretBytes) (app.ResourceKey, error) {
	key, ok := openSealedKey(box, sealed)
	if !ok {
		return nil, errSealedKey
	}
	return NewResourceKey(key), nil
}

// openSealedKey is a private key: sealed PKCS#8 PEM, Ed25519 or ECDSA P-256. Nothing of a failure
// is kept, it could quote the key.
func openSealedKey(box kernel.SecretBox, sealed kernel.SecretBytes) (crypto.Signer, bool) {
	if box == nil {
		return nil, false
	}
	plain, err := box.Open(sealed.Reveal())
	if err != nil {
		return nil, false
	}
	block, _ := pem.Decode([]byte(plain))
	if block == nil {
		return nil, false
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, false
	}
	switch k := parsed.(type) {
	case ed25519.PrivateKey:
		return k, true
	case *ecdsa.PrivateKey:
		return k, k.Curve == elliptic.P256()
	}
	return nil, false
}
