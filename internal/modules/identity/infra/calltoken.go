package infra

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	// callTokenMaxLen bounds what is parsed. It is about the server's limit on request headers.
	// The contract's worst case (256 sections and 100 long groups) does not fit: an agent asks for
	// the sections it needs.
	callTokenMaxLen = 16 << 10
	// jwksBodyMax bounds the key set document.
	jwksBodyMax = 1 << 20
	// jwksFetchInterval is the least time between two fetches of the key set, whatever asks for
	// one, so that no stream of tokens can flood the registry.
	jwksFetchInterval = 10 * time.Second
	// jwksMaxAge is how old the cached key set may get before it is fetched again, so that a key
	// the registry removed stops verifying.
	jwksMaxAge = 10 * time.Minute
	// jwksMaxStale is how long after the last successful fetch a cached key may still be used
	// while the registry does not answer: a revoked key must not live as long as an outage does.
	jwksMaxStale = time.Hour
)

// CallTokenConfig is what the call token verifier needs.
type CallTokenConfig struct {
	// Issuer and Audience are compared byte for byte; JWKSURL is already defaulted by the
	// configuration.
	Issuer, Audience, JWKSURL string
	Logger                    *slog.Logger // nil: discard
	// HTTPClient is optional (tests); its Transport is used, redirects are never followed, and a
	// timeout of requestTimeout is applied when it has none.
	HTTPClient *http.Client
	Clock      kernel.Clock // nil: the system clock
}

// CallTokenVerifier checks the agents registry's call tokens against its JWKS through go-oidc.
type CallTokenVerifier struct {
	log *slog.Logger
	// verifier refuses an expired token; expired is the same without that check, to read the
	// claims of one.
	verifier, expired *oidc.IDTokenVerifier
}

var _ app.CallTokenVerifier = (*CallTokenVerifier)(nil)

// NewCallTokenVerifier builds the adapter; it makes no request.
func NewCallTokenVerifier(cfg CallTokenConfig) *CallTokenVerifier {
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	clock := cfg.Clock
	if clock == nil {
		clock = kernel.SystemClock{}
	}
	keys := &jwksKeySet{
		url:    cfg.JWKSURL,
		client: registryClient(cfg.HTTPClient),
		clock:  clock,
		log:    log,
	}
	config := oidc.Config{
		ClientID:             cfg.Audience,
		SupportedSigningAlgs: []string{oidc.EdDSA},
		// The shifted clock gives exp its leeway.
		Now: func() time.Time { return clock.Now().Add(-domain.CallTokenLeeway) },
	}
	unexpiring := config
	unexpiring.SkipExpiryCheck = true
	return &CallTokenVerifier{
		log:      log,
		verifier: oidc.NewVerifier(cfg.Issuer, keys, &config),
		expired:  oidc.NewVerifier(cfg.Issuer, keys, &unexpiring),
	}
}

// registryClient is the HTTP client of requests to the agents registry, over base (nil: the
// defaults): no proxy, no redirects, and a timeout of requestTimeout unless base has its own.
func registryClient(base *http.Client) *http.Client {
	if base == nil {
		base = &http.Client{}
	}
	rt := base.Transport
	if rt == nil {
		// No proxy, as for the other clients (NewOIDCProvider).
		tr := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the default transport is an *http.Transport
		tr.Proxy = nil
		rt = tr
	}
	timeout := base.Timeout
	if timeout == 0 {
		timeout = requestTimeout
	}
	return &http.Client{
		Transport:     rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       timeout,
	}
}

// Verify implements app.CallTokenVerifier. An expired token that is otherwise good is returned
// with its claims: the use case judges expiry. Every error is app.ErrCallTokenInvalid or
// app.ErrCallTokenUnavailable, bare: go-oidc's messages may quote the token's claims.
func (v *CallTokenVerifier) Verify(ctx context.Context, raw string) (domain.CallTokenClaims, error) {
	if reason := precheckCallToken(raw); reason != "" {
		return v.refuse(ctx, reason, app.ErrCallTokenInvalid)
	}
	// Set by the key set when it cannot tell whether the signature is good.
	var outage bool
	vctx := context.WithValue(ctx, outageKey{}, &outage)
	token, err := v.verifier.Verify(vctx, raw)
	var expired *oidc.TokenExpiredError
	if errors.As(err, &expired) {
		// go-oidc judges iss, aud and exp before the signature; on expiry we verify again without
		// the expiry check, which also checks the signature. Never return the first parse's claims.
		token, err = v.expired.Verify(vctx, raw)
	}
	if err != nil {
		// A key set that cannot be had, or that the request did not wait for, says nothing about
		// the token.
		if outage {
			return v.refuse(ctx, "keys_unavailable", app.ErrCallTokenUnavailable)
		}
		return v.refuse(ctx, callTokenReason(err), app.ErrCallTokenInvalid)
	}
	var extra struct {
		ClientID string   `json:"client_id"`
		JTI      string   `json:"jti"`
		Scope    string   `json:"scope"`
		Groups   []string `json:"groups"`
		Cnf      struct {
			JKT string `json:"jkt"`
		} `json:"cnf"`
		SubProfile string   `json:"sub_profile"`
		Act        *actJSON `json:"act"`
		IDP        *struct {
			Iss string `json:"iss"`
			Sub string `json:"sub"`
		} `json:"idp"`
		Delegation string `json:"delegation"`
		Txn        string `json:"txn"`
		ParentJTI  string `json:"parent_jti"`
	}
	if err := token.Claims(&extra); err != nil {
		return v.refuse(ctx, "malformed", app.ErrCallTokenInvalid)
	}
	claims := domain.CallTokenClaims{
		Issuer: token.Issuer, Subject: token.Subject, Audience: token.Audience,
		IssuedAt: token.IssuedAt, ExpiresAt: token.Expiry,
		ClientID: extra.ClientID, JTI: extra.JTI, KeyThumbprint: extra.Cnf.JKT,
		Scope: extra.Scope, Groups: extra.Groups,
		SubjectProfile: extra.SubProfile, Act: flattenAct(extra.Act),
		Delegation: extra.Delegation, Txn: extra.Txn, ParentJTI: extra.ParentJTI,
	}
	if extra.IDP != nil {
		claims.IDP = &domain.CallTokenIdentity{Issuer: extra.IDP.Iss, Subject: extra.IDP.Sub}
	}
	return claims, nil
}

// actJSON is the act claim: an actor, over the one that delegated to it (RFC 8693, 4.1).
type actJSON struct {
	Iss        string   `json:"iss"`
	Sub        string   `json:"sub"`
	SubProfile string   `json:"sub_profile"`
	Act        *actJSON `json:"act"`
}

// flattenAct lists the chain outermost first, nil without act. The length of the token bounds
// it; how deep it may be is the domain's rule.
func flattenAct(a *actJSON) []domain.CallTokenActor {
	var out []domain.CallTokenActor
	for ; a != nil; a = a.Act {
		out = append(out, domain.CallTokenActor{Issuer: a.Iss, Subject: a.Sub, SubjectProfile: a.SubProfile})
	}
	return out
}

func (v *CallTokenVerifier) refuse(ctx context.Context, reason string, err error) (domain.CallTokenClaims, error) {
	v.log.DebugContext(ctx, "call token refused", slog.String("reason", reason))
	return domain.CallTokenClaims{}, err
}

// precheckCallToken refuses, before go-oidc and before any request, what cannot be a call token.
// The result is the reason, "" when the token may be verified.
func precheckCallToken(raw string) string {
	if len(raw) > callTokenMaxLen || strings.Count(raw, ".") != 2 {
		return "malformed"
	}
	header, ok := jwsHeader(raw)
	if !ok {
		return "malformed"
	}
	if typ := header["typ"]; !strings.EqualFold(typ, "at+jwt") && !strings.EqualFold(typ, "application/at+jwt") {
		return "typ"
	}
	if header["alg"] != oidc.EdDSA {
		return "alg"
	}
	return ""
}

// jwsHeader reads the string members typ, alg and kid of the protected header. Names are matched
// exactly, as go-jose matches them: decoding into a struct would ignore case, and "kiD" would
// then stand in for "kid".
func jwsHeader(raw string) (map[string]string, bool) {
	first, _, _ := strings.Cut(raw, ".")
	b, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil {
		return nil, false
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(b, &members); err != nil {
		return nil, false
	}
	// No critical extension is understood here, so none may be asked for (RFC 7515, 4.1.11).
	if _, ok := members["crit"]; ok {
		return nil, false
	}
	out := map[string]string{}
	for _, name := range []string{"typ", "alg", "kid"} {
		if v, ok := members[name]; ok {
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return nil, false
			}
			out[name] = s
		}
	}
	return out, true
}

// callTokenReason names go-oidc's refusal for the log. It only has its text to go by.
func callTokenReason(err error) string {
	switch msg := err.Error(); {
	case strings.HasPrefix(msg, "failed to verify signature"):
		return "signature"
	case strings.HasPrefix(msg, "oidc: id token issued by a different provider"):
		return "issuer"
	case strings.HasPrefix(msg, "oidc: expected audience"):
		return "audience"
	}
	return "malformed"
}

var (
	errKeysUnavailable = errors.New("call token: the key set is unavailable")
	errCallSignature   = errors.New("call token: no key of the set made this signature")
)

// outageKey is the context key of Verify's outage flag (go-oidc hides the key set's error in
// text, and passes the context through).
type outageKey struct{}

// jwksKeySet is the registry's Ed25519 keys as an oidc.KeySet. It is ours because go-oidc's
// RemoteKeySet fetches again on every bad signature, so a forged token with a public kid would
// reach the registry each time.
//
// Every fetch, whatever asks for it, waits its turn (jwksFetchInterval), and tokens arriving
// while one runs share it. A kid is the RFC 7638 thumbprint of its key and never changes it, so a
// cached kid with a bad signature is invalid without asking again.
//
// A kid that is not cached and may not be fetched yet is "unavailable", not "invalid": nothing
// was learnt about the token, and in a key rotation burst a legitimate agent must not be counted
// by the IP limiter. An attacker gains nothing, as no request is made. So a second new kid within
// the interval waits for up to that long, which is accepted: rotation is rare.
//
// A well-formed answer replaces the set, an empty one included: that revokes every key. A failed
// fetch keeps the old set, but for no longer than jwksMaxStale.
type jwksKeySet struct {
	url    string
	client *http.Client
	clock  kernel.Clock
	log    *slog.Logger

	mu sync.Mutex
	// keys is the last set fetched successfully, by kid; nil until the first one.
	keys             map[string][]ed25519.PublicKey
	fetched, started time.Time // when the fetch that gave keys, and the latest fetch, began
	failed           bool      // the latest finished fetch did not give a key set
	flight           *jwksFetch
}

// jwksFetch is a fetch in progress; failed is set before done is closed.
type jwksFetch struct {
	done   chan struct{}
	failed bool
}

// VerifySignature implements oidc.KeySet. go-oidc has parsed the token and checked alg.
func (k *jwksKeySet) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	payload, err := k.check(ctx, jwt)
	if outage, ok := ctx.Value(outageKey{}).(*bool); ok && errors.Is(err, errKeysUnavailable) {
		*outage = true
	}
	return payload, err
}

func (k *jwksKeySet) check(ctx context.Context, jwt string) ([]byte, error) {
	header, ok := jwsHeader(jwt)
	parts := strings.Split(jwt, ".")
	if !ok || len(parts) != 3 {
		return nil, errCallSignature
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errCallSignature
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errCallSignature
	}
	signed := []byte(jwt[:len(parts[0])+1+len(parts[1])])
	keys, err := k.keysFor(ctx, header["kid"])
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if ed25519.Verify(key, signed, signature) {
			return payload, nil
		}
	}
	return nil, errCallSignature
}

// usable returns the cached keys named kid, none once the set is older than jwksMaxStale. k.mu
// is held.
func (k *jwksKeySet) usable(kid string, now time.Time) []ed25519.PublicKey {
	if now.Sub(k.fetched) > jwksMaxStale {
		return nil
	}
	return k.keys[kid]
}

// keysFor returns the keys named kid: none when a fresh enough set, or one just fetched, has no
// such kid. It fails when that cannot be told.
func (k *jwksKeySet) keysFor(ctx context.Context, kid string) ([]ed25519.PublicKey, error) {
	k.mu.Lock()
	now := k.clock.Now()
	cached := k.usable(kid, now)
	if cached != nil && now.Sub(k.fetched) <= jwksMaxAge {
		k.mu.Unlock()
		return cached, nil
	}
	f := k.flight
	switch {
	case f != nil:
		// While the registry fails, only the caller that started the fetch waits for it.
		if cached != nil && k.failed {
			k.mu.Unlock()
			return cached, nil
		}
	case !k.started.IsZero() && now.Sub(k.started) < jwksFetchInterval:
		k.mu.Unlock()
		if cached != nil {
			return cached, nil
		}
		return nil, errKeysUnavailable
	default:
		f = &jwksFetch{done: make(chan struct{})}
		k.flight, k.started = f, now
		// The fetch outlives a caller that gives up: others wait on it.
		go k.refresh(f, now) //nolint:gosec // G118: the shared fetch must not carry one request's context; the client timeout bounds it
	}
	k.mu.Unlock()
	select {
	case <-f.done:
	case <-ctx.Done():
	}
	if ctx.Err() != nil {
		return nil, errKeysUnavailable
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	// A failed fetch leaves the old set in place, and it still counts.
	if keys := k.usable(kid, k.clock.Now()); keys != nil {
		return keys, nil
	}
	if f.failed {
		return nil, errKeysUnavailable
	}
	return nil, nil
}

// refresh replaces the cached set with the keys of a new fetch, begun at start. The client's
// timeout bounds it.
func (k *jwksKeySet) refresh(f *jwksFetch, start time.Time) {
	ctx := context.Background()
	keys, reason := k.fetch(ctx)
	if reason != "" {
		// Only the label: the answer and the error text may quote the address or worse.
		k.log.WarnContext(ctx, "call token keys unavailable", slog.String("reason", reason))
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if reason == "" {
		k.keys, k.fetched = keys, start
	}
	k.failed, k.flight, f.failed = reason != "", nil, reason != ""
	close(f.done)
}

// fetch reads the key set document and keeps its Ed25519 keys; keys of other kinds, and entries
// that cannot be read, are skipped. When there is no document, the second result labels why.
func (k *jwksKeySet) fetch(ctx context.Context) (map[string][]ed25519.PublicKey, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, nil)
	if err != nil {
		return nil, "connect"
	}
	req.Header.Set("Accept", "application/json")
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, jwksFailureReason(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode >= http.StatusInternalServerError:
		return nil, "status_5xx"
	case resp.StatusCode >= http.StatusBadRequest:
		return nil, "status_4xx"
	case resp.StatusCode >= http.StatusMultipleChoices:
		return nil, "redirect"
	default:
		return nil, "status_other"
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksBodyMax+1))
	if err != nil {
		return nil, jwksFailureReason(err)
	}
	if len(body) > jwksBodyMax {
		return nil, "body_too_large"
	}
	// A key set has a keys array (RFC 7517, 5). Only an explicit one, empty or not, may replace
	// the cache; a map keeps the member's name exact.
	var document map[string]json.RawMessage
	var list []json.RawMessage
	if json.Unmarshal(body, &document) != nil || json.Unmarshal(document["keys"], &list) != nil || list == nil {
		return nil, "bad_json"
	}
	keys := map[string][]ed25519.PublicKey{}
	for _, raw := range list {
		var jwk struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			Kid string `json:"kid"`
			X   string `json:"x"`
		}
		if json.Unmarshal(raw, &jwk) != nil || jwk.Kty != "OKP" || jwk.Crv != "Ed25519" {
			continue
		}
		x, err := base64.RawURLEncoding.DecodeString(jwk.X)
		if err != nil || len(x) != ed25519.PublicKeySize {
			continue
		}
		keys[jwk.Kid] = append(keys[jwk.Kid], ed25519.PublicKey(x))
	}
	return keys, ""
}

// jwksFailureReason labels a request or a body read that did not complete.
func jwksFailureReason(err error) string {
	var t interface{ Timeout() bool }
	if errors.As(err, &t) && t.Timeout() {
		return "timeout"
	}
	return "connect"
}
