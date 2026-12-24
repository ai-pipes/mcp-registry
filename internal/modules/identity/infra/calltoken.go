package infra

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	// callTokenMaxLen bounds what is parsed; a call token is a few hundred bytes.
	callTokenMaxLen = 4 << 10
	// jwksBodyMax bounds the key set document.
	jwksBodyMax = 1 << 20
	// unknownKidInterval is the least time between two fetches caused by a kid that no token has
	// verified with yet, so made-up kids cannot flood the registry. A key rotation is delayed by
	// at most this long.
	unknownKidInterval = 10 * time.Second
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
	base := cfg.HTTPClient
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
	jwks := &jwksTransport{next: rt}
	client := &http.Client{
		Transport:     jwks,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       timeout,
	}
	keys := &throttledKeys{
		remote: oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), cfg.JWKSURL),
		down:   &jwks.down,
		clock:  clock,
		known:  map[string]struct{}{},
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

// Verify implements app.CallTokenVerifier. An expired token that is otherwise good is returned
// with its claims: the use case judges expiry. Every error is app.ErrCallTokenInvalid or
// app.ErrCallTokenUnavailable, bare: go-oidc's messages may quote the token's claims.
func (v *CallTokenVerifier) Verify(ctx context.Context, raw string) (domain.CallTokenClaims, error) {
	if reason := precheckCallToken(raw); reason != "" {
		return v.refuse(ctx, reason, app.ErrCallTokenInvalid)
	}
	// Set by the key set when it fails this verification while the registry is down.
	var outage bool
	vctx := context.WithValue(ctx, outageKey{}, &outage)
	token, err := v.verifier.Verify(vctx, raw)
	var expired *oidc.TokenExpiredError
	if errors.As(err, &expired) {
		// The signature, issuer and audience held: go-oidc checks expiry last.
		token, err = v.expired.Verify(vctx, raw)
	}
	if err != nil {
		// A request that gave up, or a key set that does not answer, says nothing about the token.
		if ctx.Err() != nil || outage {
			return v.refuse(ctx, "keys_unavailable", app.ErrCallTokenUnavailable)
		}
		return v.refuse(ctx, callTokenReason(err), app.ErrCallTokenInvalid)
	}
	var extra struct {
		ClientID string `json:"client_id"`
		JTI      string `json:"jti"`
		Cnf      struct {
			JKT string `json:"jkt"`
		} `json:"cnf"`
	}
	if err := token.Claims(&extra); err != nil {
		return v.refuse(ctx, "malformed", app.ErrCallTokenInvalid)
	}
	return domain.CallTokenClaims{
		Issuer: token.Issuer, Subject: token.Subject, Audience: token.Audience,
		IssuedAt: token.IssuedAt, ExpiresAt: token.Expiry,
		ClientID: extra.ClientID, JTI: extra.JTI, KeyThumbprint: extra.Cnf.JKT,
	}, nil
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

var errUnknownKid = errors.New("call token: unknown key")

// throttledKeys is the remote key set behind the unknown-kid throttle: a kid no token has
// verified with may reach it once per unknownKidInterval. Tokens arriving while such a call runs
// wait for it, so agents starting together are not refused.
type throttledKeys struct {
	remote oidc.KeySet
	down   *atomic.Bool // the transport's: the last fetch found the registry down
	clock  kernel.Clock

	mu     sync.Mutex
	known  map[string]struct{} // kids of verified signatures, so bounded by the registry's keys
	last   time.Time           // when the last call for an unknown kid began
	flight chan struct{}       // closed when that call ends; nil when none runs
}

// outageKey is the context key of Verify's outage flag (go-oidc hides the key set's error in
// text, and passes the context through).
type outageKey struct{}

// VerifySignature implements oidc.KeySet.
func (k *throttledKeys) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	payload, err := k.throttled(ctx, jwt)
	if outage, ok := ctx.Value(outageKey{}).(*bool); ok && err != nil && k.down.Load() {
		*outage = true
	}
	return payload, err
}

func (k *throttledKeys) throttled(ctx context.Context, jwt string) ([]byte, error) {
	header, ok := jwsHeader(jwt)
	if !ok {
		return nil, errUnknownKid
	}
	kid := header["kid"]
	for {
		k.mu.Lock()
		if _, ok := k.known[kid]; ok {
			k.mu.Unlock()
			return k.verify(ctx, kid, jwt)
		}
		if running := k.flight; running != nil {
			k.mu.Unlock()
			select {
			case <-running:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		now := k.clock.Now()
		if !k.last.IsZero() && now.Sub(k.last) < unknownKidInterval {
			k.mu.Unlock()
			return nil, errUnknownKid
		}
		done := make(chan struct{})
		k.last, k.flight = now, done
		k.mu.Unlock()

		var payload []byte
		var err error
		// The call outlives a caller that gives up: others wait on it. The client's timeout
		// bounds it.
		go func(ctx context.Context) {
			payload, err = k.verify(ctx, kid, jwt)
			k.mu.Lock()
			k.flight = nil
			k.mu.Unlock()
			close(done)
		}(context.WithoutCancel(ctx))
		select {
		case <-done:
			return payload, err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (k *throttledKeys) verify(ctx context.Context, kid, jwt string) ([]byte, error) {
	payload, err := k.remote.VerifySignature(ctx, jwt)
	if err == nil {
		k.mu.Lock()
		k.known[kid] = struct{}{}
		k.mu.Unlock()
	}
	return payload, err
}

var errJWKSTooLarge = errors.New("call token: the key set is larger than 1 MiB")

// jwksTransport serves the key set requests only. It reads the whole body, so that a connection
// lost or timed out half way counts like no answer, and remembers whether the last request found
// the registry down (no answer or a 5xx).
type jwksTransport struct {
	next http.RoundTripper
	down atomic.Bool
}

func (t *jwksTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err != nil {
		t.down.Store(true)
		return nil, err
	}
	wire := resp.Body
	defer func() { _ = wire.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksBodyMax+1))
	down := err != nil || resp.StatusCode >= http.StatusInternalServerError
	t.down.Store(down)
	switch {
	case err != nil:
		return nil, err
	case len(body) > jwksBodyMax && !down:
		return nil, errJWKSTooLarge
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}
