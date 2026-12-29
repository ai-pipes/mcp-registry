package infra

import (
	"cmp"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	// maxSections is the most sections the registry takes for one resource.
	maxSections = 256
	// contractOnBehalf is the call token contract of calls on behalf of a person.
	contractOnBehalf = 2
	// sectionsBodyMax is the largest body the registry takes.
	sectionsBodyMax = 64 << 10
	// assertionLifetime is exp - iat of a client assertion; the registry takes at most 300 s.
	assertionLifetime = time.Minute
	// resourceAnswerMax bounds an answer of the registry.
	resourceAnswerMax = 1 << 20
	// jwtBearerAssertion is the client_assertion_type of private_key_jwt (RFC 7523).
	jwtBearerAssertion = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" //nolint:gosec // G101: an assertion type URN, not a credential
)

// ResourceClientConfig is what the gateway needs to act as its resource in the agents registry.
type ResourceClientConfig struct {
	// Issuer is the registry's identity: the resource indicator and, with /oauth/token, the
	// assertion's audience. RegistryURL is only where the requests are sent.
	Issuer, RegistryURL string
	// ResourceID is the resource's UUID (the client id); ResourceName the name a call token's
	// scope uses for it.
	ResourceID, ResourceName string
	Key                      ResourceKey
	Logger                   *slog.Logger // nil: discard
	// HTTPClient is optional (tests), used as CallTokenConfig.HTTPClient is.
	HTTPClient *http.Client
	Clock      kernel.Clock // nil: the system clock
	// Endpoints are the registry's addresses of a linked gateway; only Token and Sections are used.
	// Zero: the fixed paths under RegistryURL.
	Endpoints domain.RegistryEndpoints
	// Tokens is the cache shared with the RegistryClient; nil: a new token for every publication.
	Tokens *ResourceTokens
	// OnBehalf declares contract 2 with the sections: the gateway takes calls on behalf of a person.
	OnBehalf bool
}

// ResourceKey holds the resource's private key so that it cannot be printed: an Ed25519 key is a
// []byte, which fmt would write out. It prints as kernel.SecretRedacted, and like kernel.Secret
// holds the value two unexported pointers deep, for the holders whose methods fmt does not call.
type ResourceKey struct{ box *resourceKeyBox }

type resourceKeyBox struct{ p *crypto.Signer }

// NewResourceKey wraps an Ed25519 or ECDSA P-256 private key.
func NewResourceKey(key crypto.Signer) ResourceKey {
	return ResourceKey{box: &resourceKeyBox{p: &key}}
}

func (k ResourceKey) signer() crypto.Signer { return *k.box.p }

// IsResourceKey implements app.ResourceKey.
func (k ResourceKey) IsResourceKey() {}

// signerOf is the private key of credentials made with NewResourceKey.
func signerOf(k app.ResourceKey) (crypto.Signer, bool) {
	key, ok := k.(ResourceKey)
	if !ok || key.box == nil {
		return nil, false
	}
	return key.signer(), true
}

// Format implements fmt.Formatter for every verb.
func (k ResourceKey) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, kernel.SecretRedacted) }

// String implements fmt.Stringer.
func (k ResourceKey) String() string { return kernel.SecretRedacted }

// LogValue implements slog.LogValuer.
func (k ResourceKey) LogValue() slog.Value { return slog.StringValue(kernel.SecretRedacted) }

// MarshalJSON implements json.Marshaler.
func (k ResourceKey) MarshalJSON() ([]byte, error) {
	return []byte(`"` + kernel.SecretRedacted + `"`), nil
}

// ResourceClient publishes the resource's sections to the agents registry. It authenticates with
// the resource's own key (client_credentials with private_key_jwt); with a shared cache it uses the
// feed's token. No token, assertion or key reaches a log or an error.
type ResourceClient struct {
	cfg  ResourceClientConfig
	log  *slog.Logger
	conn resourceConn
}

// NewResourceClient builds the adapter; it makes no request.
func NewResourceClient(cfg ResourceClientConfig) *ResourceClient {
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	clock := cfg.Clock
	if clock == nil {
		clock = kernel.SystemClock{}
	}
	if cfg.Endpoints == (domain.RegistryEndpoints{}) {
		base := strings.TrimRight(cfg.RegistryURL, "/")
		cfg.Endpoints = domain.RegistryEndpoints{
			Issuer: cfg.Issuer, Token: base + "/oauth/token", Sections: base + "/api/v1/resource/sections",
		}
	}
	return &ResourceClient{cfg: cfg, log: log, conn: resourceConn{client: registryClient(cfg.HTTPClient), clock: clock, tokens: cfg.Tokens}}
}

// ResourcePublisherConfig is what ResourcePublisher needs; the resource comes with each call.
type ResourcePublisherConfig struct {
	Logger *slog.Logger // nil: discard
	// HTTPClient is optional (tests), used as CallTokenConfig.HTTPClient is.
	HTTPClient *http.Client
	Clock      kernel.Clock // nil: the system clock
	// Tokens is the cache shared with the RegistryClient; nil: a new token for every publication.
	Tokens *ResourceTokens
	// OnBehalf is ResourceClientConfig.OnBehalf, for the resource of every call.
	OnBehalf bool
}

// ResourcePublisher is app.SectionPublisher: a ResourceClient for the resource of each call, over
// one HTTP client.
type ResourcePublisher struct {
	log      *slog.Logger
	conn     resourceConn
	onBehalf bool
}

var _ app.SectionPublisher = (*ResourcePublisher)(nil)

// NewResourcePublisher builds the adapter; it makes no request.
func NewResourcePublisher(cfg ResourcePublisherConfig) *ResourcePublisher {
	c := NewResourceClient(ResourceClientConfig{Logger: cfg.Logger, HTTPClient: cfg.HTTPClient, Clock: cfg.Clock, Tokens: cfg.Tokens})
	return &ResourcePublisher{log: c.log, conn: c.conn, onBehalf: cfg.OnBehalf}
}

// PublishSections implements app.SectionPublisher, as ResourceClient.PublishSections does.
func (p *ResourcePublisher) PublishSections(ctx context.Context, r app.ResourceCredentials, sections []app.Section) error {
	key, ok := r.Key.(ResourceKey)
	if !ok {
		return errors.New("ecosystem sections not published: " + reasonSigning)
	}
	c := &ResourceClient{log: p.log, conn: p.conn, cfg: ResourceClientConfig{
		Issuer: r.Issuer, ResourceID: r.ID, ResourceName: r.Name, Endpoints: r.Endpoints, Key: key, OnBehalf: p.onBehalf,
	}}
	return c.PublishSections(ctx, sections)
}

// The wire form of PUT /api/v1/resource/sections.
type sectionsDocument struct {
	// Contract is absent for version 1: the registry then issues no token on behalf of a person.
	Contract *int              `json:"contract,omitempty"`
	Sections []sectionDocument `json:"sections"`
}

type sectionDocument struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// PublishSections implements app.SectionPublisher: the whole list, ordered by name and cut to
// maxSections and to a body of sectionsBodyMax. The error names only a neutral reason, which is also logged.
func (c *ResourceClient) PublishSections(ctx context.Context, sections []app.Section) error {
	sorted := slices.Clone(sections)
	slices.SortStableFunc(sorted, func(a, b app.Section) int { return cmp.Compare(a.Name, b.Name) })
	if len(sorted) > maxSections {
		c.log.WarnContext(ctx, "ecosystem sections over the limit", slog.Int("count", len(sorted)), slog.Int("limit", maxSections))
		sorted = sorted[:maxSections]
	}
	doc := sectionsDocument{Sections: make([]sectionDocument, 0, len(sorted))}
	size := len(`{"sections":[]}`)
	if c.cfg.OnBehalf {
		contract := contractOnBehalf
		doc.Contract = &contract
		size += len(`"contract":2,`)
	}
	for _, s := range sorted {
		b, err := json.Marshal(sectionDocument(s))
		if err != nil {
			return errors.New("ecosystem sections not published: encoding_failed")
		}
		if len(doc.Sections) > 0 {
			size++ // the comma
		}
		if size += len(b); size > sectionsBodyMax {
			c.log.WarnContext(ctx, "ecosystem sections over the limit", slog.Int("count", len(sorted)),
				slog.Int("sent", len(doc.Sections)), slog.Int("limit_bytes", sectionsBodyMax))
			break
		}
		doc.Sections = append(doc.Sections, sectionDocument(s))
	}
	name, reason := c.publish(ctx, doc)
	if reason != "" {
		c.log.WarnContext(ctx, "ecosystem sections not published", slog.String("reason", reason))
		return errors.New("ecosystem sections not published: " + reason)
	}
	c.log.InfoContext(ctx, "ecosystem sections published", slog.Int("count", len(doc.Sections)))
	if name != c.cfg.ResourceName {
		// The registry's own name is its text, so only a fixed label is logged.
		c.log.WarnContext(ctx, "ecosystem resource name differs",
			slog.String("configured", c.cfg.ResourceName), slog.String("registry", "another_name"))
	}
	return nil
}

// publish returns the resource's name in the registry, or why nothing was published.
func (c *ResourceClient) publish(ctx context.Context, doc sectionsDocument) (name, reason string) {
	body, err := json.Marshal(doc)
	if err != nil {
		return "", "malformed_answer"
	}
	credentials := app.ResourceCredentials{
		ID: c.cfg.ResourceID, Name: c.cfg.ResourceName, Issuer: c.cfg.Issuer,
		Endpoints: c.cfg.Endpoints, Key: c.cfg.Key,
	}
	a, failure := c.conn.authorized(ctx, credentials, http.MethodPut, c.cfg.Endpoints.Sections, "application/json", string(body))
	switch {
	case failure != nil && failure.reason == reasonSigning:
		return "", reasonSigning
	case failure != nil && failure.status == 0:
		return "", "unreachable"
	case failure != nil && failure.status != http.StatusOK:
		return "", "token_status_" + strconv.Itoa(failure.status)
	case failure != nil:
		return "", "malformed_answer"
	case a.status == 0:
		return "", "unreachable"
	case a.status != http.StatusOK:
		return "", "publish_status_" + strconv.Itoa(a.status)
	}
	var resource struct {
		Name string `json:"name"`
	}
	if a.reason != "" || json.Unmarshal(a.body, &resource) != nil || resource.Name == "" {
		return "", "malformed_answer"
	}
	return resource.Name, ""
}

// clientAssertion is a new one-time client assertion, a compact JWS signed with the resource's key.
func clientAssertion(r app.ResourceCredentials, key crypto.Signer, kid string, now time.Time) (string, error) {
	alg := "EdDSA"
	if _, ok := key.Public().(*ecdsa.PublicKey); ok {
		alg = "ES256"
	}
	header, err := json.Marshal(map[string]string{"alg": alg, "kid": kid})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iss": r.ID, "sub": r.ID, "aud": r.Issuer + "/oauth/token",
		"iat": now.Unix(), "exp": now.Add(assertionLifetime).Unix(), "jti": rand.Text(),
	})
	if err != nil {
		return "", err
	}
	signed := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	signature, err := sign(key, []byte(signed))
	if err != nil {
		return "", err
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// sign is the JWS signature of data: Ed25519 over the data, or for P-256 ECDSA over its SHA-256 as
// R and S of 32 bytes each (RFC 7518, 3.4), which the signer gives as ASN.1.
func sign(key crypto.Signer, data []byte) ([]byte, error) {
	if _, ok := key.Public().(ed25519.PublicKey); ok {
		return key.Sign(rand.Reader, data, crypto.Hash(0))
	}
	sum := sha256.Sum256(data)
	der, err := key.Sign(rand.Reader, sum[:], crypto.SHA256)
	if err != nil {
		return nil, err
	}
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &sig); err != nil {
		return nil, err
	}
	out := make([]byte, 64)
	sig.R.FillBytes(out[:32])
	sig.S.FillBytes(out[32:])
	return out, nil
}

// PublicJWK is the public half of key as a JWK, and its RFC 7638 thumbprint (the kid). The JWK
// holds exactly the thumbprint's members, in their order.
func PublicJWK(key crypto.Signer) ([]byte, string, error) {
	var jwk struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y,omitempty"`
	}
	switch pub := key.Public().(type) {
	case ed25519.PublicKey:
		jwk.Crv, jwk.Kty, jwk.X = "Ed25519", "OKP", base64.RawURLEncoding.EncodeToString(pub)
	case *ecdsa.PublicKey:
		if pub.Curve != elliptic.P256() {
			return nil, "", errors.New("the key is not Ed25519 or P-256")
		}
		point, err := pub.Bytes() // 0x04, X, Y
		if err != nil {
			return nil, "", err
		}
		jwk.Crv, jwk.Kty = "P-256", "EC"
		jwk.X = base64.RawURLEncoding.EncodeToString(point[1:33])
		jwk.Y = base64.RawURLEncoding.EncodeToString(point[33:])
	default:
		return nil, "", errors.New("the key is not Ed25519 or P-256")
	}
	b, err := json.Marshal(jwk)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(b)
	return b, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}
