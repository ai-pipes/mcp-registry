package infra

import (
	"cmp"
	"context"
	"crypto"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	// unlinkTimeout bounds the whole of UnlinkSelf, which is best effort.
	unlinkTimeout = 5 * time.Second
	// feedPageLimit is the page asked for; feedEventsMax the most events taken, the contract's
	// largest page.
	feedPageLimit = 200
	feedEventsMax = 500
	// feedFieldMax bounds an event's id, type and agent id.
	feedFieldMax = 128
	// tokenTTLMax bounds how long a resource token is kept, whatever the answer says.
	tokenTTLMax = time.Hour
	// retryAfterMaxSeconds bounds a Retry-After taken from an answer.
	retryAfterMaxSeconds = 24 * 60 * 60
	// tokenMargin is how long before its expiry a resource token is no longer used.
	tokenMargin = 10 * time.Second
)

// The reasons of a failed request: the only words about it that reach a log or an error.
const (
	reasonNetwork   = "network"
	reasonTimeout   = "timeout"
	reasonMalformed = "malformed_answer"
	reasonRedirect  = "redirect"
	reasonStatus5xx = "status_5xx"
	reasonStatus4xx = "status_4xx"
	reasonStatus    = "status_other"
	reasonSigning   = "signing_failed"
)

var feedCursorShape = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ResourceTokens caches resource tokens by the registry, the resource and its key, so that the
// feed and the publication of sections share one. It is safe for concurrent use.
type ResourceTokens struct {
	mu sync.Mutex
	m  map[tokenKey]cachedToken
}

type tokenKey struct{ issuer, id, thumbprint string }

type cachedToken struct {
	token kernel.Secret
	until time.Time
}

// NewResourceTokens is an empty cache.
func NewResourceTokens() *ResourceTokens { return &ResourceTokens{m: map[tokenKey]cachedToken{}} }

// The methods of a nil cache keep and find nothing.
func (t *ResourceTokens) get(k tokenKey, now time.Time) (kernel.Secret, bool) {
	if t == nil {
		return kernel.Secret{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.m[k]
	return c.token, ok && now.Before(c.until)
}

// put also drops what has expired, so that keys of old links do not stay.
func (t *ResourceTokens) put(k tokenKey, c cachedToken, now time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, old := range t.m {
		if !now.Before(old.until) {
			delete(t.m, key)
		}
	}
	if now.Before(c.until) {
		t.m[k] = c
	}
}

func (t *ResourceTokens) drop(k tokenKey) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, k)
}

// resourceConn makes the requests to the agents registry, those of a resource with its token.
type resourceConn struct {
	client *http.Client
	clock  kernel.Clock
	tokens *ResourceTokens
	// answerMax bounds an answer's body; 0 is resourceAnswerMax.
	answerMax int
}

// answer is what came of one request. status is 0 when nothing answered; reason is set when the
// answer could not be had whole.
type answer struct {
	status int
	body   []byte
	reason string
	// retryAfter is the Retry-After header in seconds, 0 when there is none.
	retryAfter time.Duration
}

// do makes one request. No error of the HTTP client is kept: it may quote the address or worse.
func (c resourceConn) do(ctx context.Context, method, address, contentType string, bearer kernel.Secret, body string) answer {
	req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		return answer{reason: reasonNetwork}
	}
	return c.send(req, contentType, bearer)
}

// send is do for a request the caller has made.
func (c resourceConn) send(req *http.Request, contentType string, bearer kernel.Secret) answer {
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if bearer.IsSet() {
		req.Header.Set("Authorization", "Bearer "+bearer.Reveal())
	}
	resp, err := c.client.Do(req) //nolint:gosec // G704: the address is of the registry the operator linked, and redirects are not followed
	if err != nil {
		return answer{reason: registryTransportReason(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	a := answer{status: resp.StatusCode}
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		a.retryAfter = time.Duration(min(seconds, retryAfterMaxSeconds)) * time.Second
	}
	limit := cmp.Or(c.answerMax, resourceAnswerMax)
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	switch {
	case err != nil:
		a.reason = registryTransportReason(err)
	case len(b) > limit:
		a.reason = reasonMalformed
	default:
		a.body = b
	}
	return a
}

func registryTransportReason(err error) string {
	var t interface{ Timeout() bool }
	if errors.As(err, &t) && t.Timeout() {
		return reasonTimeout
	}
	return reasonNetwork
}

// unwanted labels an answer whose status is not the one asked for.
func (a answer) unwanted() string {
	switch {
	case a.status == 0:
		return a.reason
	case a.status >= http.StatusInternalServerError:
		return reasonStatus5xx
	case a.status >= http.StatusBadRequest:
		return reasonStatus4xx
	case a.status >= http.StatusMultipleChoices:
		return reasonRedirect
	}
	return reasonStatus
}

// expect is "" when the answer has the status and was read whole, and otherwise why not.
func (a answer) expect(status int) string {
	if a.status != status {
		return a.unwanted()
	}
	return a.reason
}

// tokenFailure is why there is no resource token. status is that of the token endpoint, 0 when it
// did not answer; refused is that it does not take the resource's credentials.
type tokenFailure struct {
	status  int
	reason  string
	refused bool
}

// token is the resource's token: the cached one, or a new one of client_credentials with
// private_key_jwt.
func (c resourceConn) token(ctx context.Context, r app.ResourceCredentials, key crypto.Signer, k tokenKey) (kernel.Secret, *tokenFailure) {
	now := c.clock.Now()
	if token, ok := c.tokens.get(k, now); ok {
		return token, nil
	}
	assertion, err := clientAssertion(r, key, k.thumbprint, now)
	if err != nil {
		return kernel.Secret{}, &tokenFailure{reason: reasonSigning}
	}
	form := url.Values{
		"grant_type":            {"client_credentials"},
		"client_assertion_type": {jwtBearerAssertion},
		"client_assertion":      {assertion},
		"resource":              {r.Issuer},
	}
	a := c.do(ctx, http.MethodPost, r.Endpoints.Token, "application/x-www-form-urlencoded", kernel.Secret{}, form.Encode())
	// Decoded into a map: the token goes into a kernel.Secret, never into a plain field.
	var doc map[string]any
	decoded := json.Unmarshal(a.body, &doc)
	if reason := a.expect(http.StatusOK); reason != "" {
		return kernel.Secret{}, &tokenFailure{
			status: a.status, reason: reason,
			refused: a.status == http.StatusUnauthorized && doc["error"] == "invalid_client",
		}
	}
	value, _ := doc["access_token"].(string)
	tokenType, _ := doc["token_type"].(string)
	if decoded != nil || value == "" || !strings.EqualFold(tokenType, "Bearer") {
		return kernel.Secret{}, &tokenFailure{status: a.status, reason: reasonMalformed}
	}
	token := kernel.NewSecret(value)
	// Without expires_in the token is used once.
	seconds, _ := doc["expires_in"].(float64)
	ttl := time.Duration(min(max(seconds, 0), tokenTTLMax.Seconds())) * time.Second
	c.tokens.put(k, cachedToken{token: token, until: now.Add(ttl - tokenMargin)}, now)
	return token, nil
}

// authorized makes a request with the resource's token. An answer 401 drops the token, and the
// request is made once more with a new one.
func (c resourceConn) authorized(ctx context.Context, r app.ResourceCredentials, method, address, contentType, body string) (answer, *tokenFailure) {
	key, ok := signerOf(r.Key)
	if !ok {
		return answer{}, &tokenFailure{reason: reasonSigning}
	}
	_, thumbprint, err := PublicJWK(key)
	if err != nil {
		return answer{}, &tokenFailure{reason: reasonSigning}
	}
	k := tokenKey{r.Issuer, r.ID, thumbprint}
	var a answer
	for range 2 {
		token, failure := c.token(ctx, r, key, k)
		if failure != nil {
			return answer{}, failure
		}
		if a = c.do(ctx, method, address, contentType, token, body); a.status != http.StatusUnauthorized {
			return a, nil
		}
		c.tokens.drop(k)
	}
	return a, nil
}

// RegistryClientConfig is what the registry client needs.
type RegistryClientConfig struct {
	// HTTPClient is optional (tests), used as CallTokenConfig.HTTPClient is.
	HTTPClient *http.Client
	Logger     *slog.Logger // nil: discard
	Clock      kernel.Clock // nil: the system clock
	// Tokens is the cache shared with the ResourceClient; nil: one of its own.
	Tokens *ResourceTokens
}

// RegistryClient talks to the agents registry the gateway links to. No code, key or token reaches
// a log or an error.
type RegistryClient struct {
	resourceConn
	log *slog.Logger
}

var _ app.Registry = (*RegistryClient)(nil)

// NewRegistryClient builds the adapter; it makes no request.
func NewRegistryClient(cfg RegistryClientConfig) *RegistryClient {
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	clock := cfg.Clock
	if clock == nil {
		clock = kernel.SystemClock{}
	}
	tokens := cfg.Tokens
	if tokens == nil {
		tokens = NewResourceTokens()
	}
	return &RegistryClient{log: log, resourceConn: resourceConn{client: registryClient(cfg.HTTPClient), clock: clock, tokens: tokens}}
}

// failed logs a request that the caller makes once, and is its error.
func (c *RegistryClient) failed(ctx context.Context, msg string, sentinel error, reason string) error {
	c.log.WarnContext(ctx, msg, slog.String("reason", reason))
	return &app.RegistryError{Err: sentinel, Reason: reason}
}

// Discover implements app.Registry.
func (c *RegistryClient) Discover(ctx context.Context, discoveryURL string) (domain.RegistryMetadata, error) {
	a := c.do(ctx, http.MethodGet, discoveryURL, "", kernel.Secret{}, "")
	reason := a.expect(http.StatusOK)
	var m domain.RegistryMetadata
	if reason == "" && json.Unmarshal(a.body, &m) != nil {
		reason = reasonMalformed
	}
	if reason != "" {
		return domain.RegistryMetadata{}, c.failed(ctx, "agents registry discovery failed", app.ErrRegistryUnreachable, reason)
	}
	return m, nil
}

// Consume implements app.Registry.
func (c *RegistryClient) Consume(ctx context.Context, e domain.RegistryEndpoints, code kernel.Secret, publicJWK []byte) (app.LinkedResource, error) {
	const msg = "agents registry link failed"
	// A map, so that no field holds the code as a plain string; its keys are marshalled in order.
	body, err := json.Marshal(map[string]any{"code": code.Reveal(), "public_jwk": json.RawMessage(publicJWK)})
	if err != nil {
		return app.LinkedResource{}, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonSigning)
	}
	a := c.do(ctx, http.MethodPost, e.Link, "application/json", kernel.Secret{}, string(body))
	if reason := a.expect(http.StatusCreated); reason != "" {
		sentinel := app.ErrRegistryUnreachable
		if a.status == http.StatusBadRequest && a.problem("invalid-link-code") {
			sentinel = app.ErrLinkCodeRefused
		}
		return app.LinkedResource{}, c.failed(ctx, msg, sentinel, reason)
	}
	var doc struct {
		ResourceID string `json:"resource_id"`
		Name       string `json:"name"`
		Audience   string `json:"audience"`
		Issuer     string `json:"issuer"`
		Thumbprint string `json:"credential_thumbprint"`
	}
	bounded := func(s string, limit int) bool { return s != "" && len(s) <= limit }
	if json.Unmarshal(a.body, &doc) != nil || !bounded(doc.ResourceID, feedFieldMax) || !bounded(doc.Name, feedFieldMax) ||
		!bounded(doc.Audience, 2*feedFieldMax) || !bounded(doc.Issuer, 2048) || len(doc.Thumbprint) > feedFieldMax {
		return app.LinkedResource{}, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonMalformed)
	}
	return app.LinkedResource{
		ResourceID: doc.ResourceID, Name: doc.Name, Audience: doc.Audience, Issuer: doc.Issuer,
		CredentialThumbprint: doc.Thumbprint,
	}, nil
}

// problem is whether the answer is an RFC 9457 problem of one of the codes.
func (a answer) problem(codes ...string) bool {
	var p struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(a.body, &p) != nil {
		return false
	}
	for _, code := range codes {
		if strings.HasSuffix(p.Type, "/problems/"+code) {
			return true
		}
	}
	return false
}

// resourceError is the error of a resource's request that did not get the wanted status; nil when
// it did.
func resourceError(a answer, failure *tokenFailure, want int) *app.RegistryError {
	if failure != nil {
		if failure.refused {
			return &app.RegistryError{Err: app.ErrFeedRefused, Reason: failure.reason}
		}
		return &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: failure.reason}
	}
	reason := a.expect(want)
	switch {
	case reason == "":
		return nil
	case a.status == http.StatusUnauthorized:
		return &app.RegistryError{Err: app.ErrFeedRefused, Reason: reason}
	}
	return &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: reason}
}

// UnlinkSelf implements app.Registry.
func (c *RegistryClient) UnlinkSelf(ctx context.Context, r app.ResourceCredentials) error {
	ctx, cancel := context.WithTimeout(ctx, unlinkTimeout)
	defer cancel()
	a, failure := c.authorized(ctx, r, http.MethodDelete, r.Endpoints.Self, "", "")
	if err := resourceError(a, failure, http.StatusNoContent); err != nil {
		return c.failed(ctx, "agents registry unlink failed", err.Err, err.Reason)
	}
	return nil
}

// Events implements app.Registry. It is called every few seconds, so a failure is logged at debug:
// the caller decides what an operator hears.
func (c *RegistryClient) Events(ctx context.Context, r app.ResourceCredentials, after *string) (app.FeedPage, error) {
	page, err := c.events(ctx, r, after)
	if err != nil {
		c.log.DebugContext(ctx, "agents registry feed not read", slog.String("reason", err.Reason))
		return app.FeedPage{}, err
	}
	return page, nil
}

func (c *RegistryClient) events(ctx context.Context, r app.ResourceCredentials, after *string) (app.FeedPage, *app.RegistryError) {
	query := url.Values{"limit": {strconv.Itoa(feedPageLimit)}}
	if after != nil {
		query.Set("after", *after)
	}
	a, failure := c.authorized(ctx, r, http.MethodGet, r.Endpoints.Events+"?"+query.Encode(), "", "")
	if err := resourceError(a, failure, http.StatusOK); err != nil {
		if failure == nil && (a.status == http.StatusGone ||
			a.status == http.StatusBadRequest && a.problem("invalid-cursor", "cursor-resync", "resync-required")) {
			err.Err = app.ErrFeedCursor
		}
		return app.FeedPage{}, err
	}
	var doc struct {
		Events []struct {
			ID        string          `json:"id"`
			Type      string          `json:"type"`
			AgentID   string          `json:"agent_id"`
			NotBefore json.RawMessage `json:"not_before"`
		} `json:"events"`
		Cursor string `json:"cursor"`
		More   bool   `json:"more"`
	}
	malformed := &app.RegistryError{Err: app.ErrRegistryUnreachable, Reason: reasonMalformed}
	if json.Unmarshal(a.body, &doc) != nil || len(doc.Events) > feedEventsMax || !feedCursorShape.MatchString(doc.Cursor) {
		return app.FeedPage{}, malformed
	}
	page := app.FeedPage{Cursor: doc.Cursor, More: doc.More, Events: make([]domain.FeedEvent, 0, len(doc.Events))}
	for _, e := range doc.Events {
		if max(len(e.ID), len(e.Type), len(e.AgentID)) > feedFieldMax {
			return app.FeedPage{}, malformed
		}
		page.Events = append(page.Events, domain.FeedEvent{ID: e.ID, Type: e.Type, AgentID: e.AgentID, NotBefore: unixSeconds(e.NotBefore)})
	}
	return page, nil
}

// unixSeconds is an event's not_before, 0 when it is absent or not an integer of 64 bits: one
// unusable value must not hide the rest of the page, and the domain has a fallback for it.
func unixSeconds(raw json.RawMessage) int64 {
	var v int64
	if json.Unmarshal(raw, &v) != nil {
		return 0
	}
	return v
}
