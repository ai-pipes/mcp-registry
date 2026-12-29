package infra_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
)

const (
	ctIssuer   = "https://registry.test"
	ctAudience = "urn:uuid:0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"
	ctAgent    = "7a1f4b2c-9d8e-4f6a-b3c2-1d0e9f8a7b6c"
)

var ctStart = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// ctClock is a clock the test moves.
type ctClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *ctClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *ctClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type ctKey struct {
	kid  string
	priv ed25519.PrivateKey
}

func newCTKey(t testing.TB, kid string) ctKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return ctKey{kid: kid, priv: priv}
}

func (k ctKey) public() []byte { return []byte(k.priv.Public().(ed25519.PublicKey)) } //nolint:forcetypeassert // an ed25519 key

func jwksOf(keys ...ctKey) []byte {
	list := []map[string]string{}
	for _, k := range keys {
		list = append(list, map[string]string{
			"kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "use": "sig", "kid": k.kid,
			"x": base64.RawURLEncoding.EncodeToString(k.public()),
		})
	}
	b, _ := json.Marshal(map[string]any{"keys": list}) //nolint:errchkjson // maps of strings
	return b
}

type jwksServer struct {
	*httptest.Server
	mu       sync.Mutex
	status   int
	body     []byte
	delay    time.Duration
	requests int
}

func newJWKSServer(t testing.TB, keys ...ctKey) *jwksServer {
	t.Helper()
	s := &jwksServer{status: http.StatusOK, body: jwksOf(keys...)}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.requests++
		status, body, delay := s.status, s.body, s.delay
		s.mu.Unlock()
		time.Sleep(delay)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *jwksServer) set(status int, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.body = status, body
}

func (s *jwksServer) count() int { s.mu.Lock(); defer s.mu.Unlock(); return s.requests }

func segment(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func ctHeader(k ctKey) map[string]any {
	return map[string]any{"alg": "EdDSA", "typ": "at+jwt", "kid": k.kid}
}

// ctClaims has the shape of the agents registry's call token.
func ctClaims(now time.Time) map[string]any {
	return map[string]any{
		"aud": ctAudience, "client_id": ctAgent, "cnf": map[string]string{"jkt": strings.Repeat("k", 43)},
		"exp": now.Add(15 * time.Minute).Unix(), "iat": now.Unix(), "iss": ctIssuer,
		"jti": "jti-1", "scope": "mcp", "sub": ctAgent,
	}
}

func signParts(k ctKey, header, claims map[string]any) string {
	input := segment(header) + "." + segment(claims)
	return input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(k.priv, []byte(input)))
}

func ctToken(k ctKey) string { return signParts(k, ctHeader(k), ctClaims(ctStart)) }

func newVerifier(url string, clock *ctClock) *infra.CallTokenVerifier {
	return infra.NewCallTokenVerifier(infra.CallTokenConfig{
		Issuer: ctIssuer, Audience: ctAudience, JWKSURL: url, Clock: clock,
	})
}

func wantRefusal(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want %v", err, want)
	}
}

func wantAccepted(t *testing.T, v *infra.CallTokenVerifier, raw string) domain.CallTokenClaims {
	t.Helper()
	c, err := v.Verify(context.Background(), raw)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	return c
}

func TestCallTokenVerifierAcceptsARegistryToken(t *testing.T) {
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	got := wantAccepted(t, newVerifier(s.URL, &ctClock{t: ctStart}), ctToken(k))
	want := domain.CallTokenClaims{
		Issuer: ctIssuer, Subject: ctAgent, ClientID: ctAgent, JTI: "jti-1",
		KeyThumbprint: strings.Repeat("k", 43), Audience: []string{ctAudience},
		IssuedAt: ctStart, ExpiresAt: ctStart.Add(15 * time.Minute),
	}
	if !got.IssuedAt.Equal(want.IssuedAt) || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Errorf("iat, exp = %v, %v", got.IssuedAt, got.ExpiresAt)
	}
	if got.Issuer != want.Issuer || got.Subject != want.Subject || got.ClientID != want.ClientID ||
		got.JTI != want.JTI || got.KeyThumbprint != want.KeyThumbprint || !slices.Equal(got.Audience, want.Audience) {
		t.Errorf("claims = %+v, want %+v", got, want)
	}
}

func TestCallTokenVerifierReadsScopeAndGroups(t *testing.T) {
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	claims := ctClaims(ctStart)
	delete(claims, "cnf")
	claims["scope"], claims["groups"] = "mcp:git", []string{"ops"}
	got := wantAccepted(t, v, signParts(k, ctHeader(k), claims))
	if got.Scope != "mcp:git" || !slices.Equal(got.Groups, []string{"ops"}) || got.KeyThumbprint != "" {
		t.Errorf("claims = %+v", got)
	}
	claims["groups"] = "ops"
	_, err := v.Verify(context.Background(), signParts(k, ctHeader(k), claims))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
}

func TestCallTokenVerifierRefusesANonStringScope(t *testing.T) {
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	var buf bytes.Buffer
	v := infra.NewCallTokenVerifier(infra.CallTokenConfig{
		Issuer: ctIssuer, Audience: ctAudience, JWKSURL: s.URL, Clock: &ctClock{t: ctStart},
		Logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	claims := ctClaims(ctStart)
	claims["scope"] = []string{"mcp:git"}
	_, err := v.Verify(context.Background(), signParts(k, ctHeader(k), claims))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
	if !strings.Contains(buf.String(), `"reason":"malformed"`) {
		t.Errorf("logs = %s", buf.String())
	}
}

// A token that names many sections and groups is far longer than one that names none.
func TestCallTokenVerifierAcceptsManySections(t *testing.T) {
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	sections, groups := make([]string, 150), make([]string, 20)
	for i := range sections {
		sections[i] = fmt.Sprintf("mcp:%060d", i)
	}
	for i := range groups {
		groups[i] = fmt.Sprintf("group-%02d", i)
	}
	claims := ctClaims(ctStart)
	claims["scope"], claims["groups"] = strings.Join(sections, " "), groups
	raw := signParts(k, ctHeader(k), claims)
	if len(raw) < 12<<10 || len(raw) > 16<<10 {
		t.Fatalf("token of %d bytes, want 12 to 16 KiB", len(raw))
	}
	got := wantAccepted(t, newVerifier(s.URL, &ctClock{t: ctStart}), raw)
	if got.Scope != claims["scope"] || !slices.Equal(got.Groups, groups) {
		t.Errorf("scope of %d bytes, %d groups", len(got.Scope), len(got.Groups))
	}
}

func TestCallTokenVerifierAcceptsAnAudienceArray(t *testing.T) {
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	claims := ctClaims(ctStart)
	claims["aud"] = []string{"x", ctAudience}
	wantAccepted(t, newVerifier(s.URL, &ctClock{t: ctStart}), signParts(k, ctHeader(k), claims))
}

func TestCallTokenVerifierRefuses(t *testing.T) {
	k, other := newCTKey(t, "a"), newCTKey(t, "a")
	s := newJWKSServer(t, k)
	header := func(key string, value any) string {
		h := ctHeader(k)
		if value == nil {
			delete(h, key)
		} else {
			h[key] = value
		}
		return signParts(k, h, ctClaims(ctStart))
	}
	hs256 := func() string {
		input := segment(map[string]any{"alg": "HS256", "typ": "at+jwt", "kid": "a"}) + "." + segment(ctClaims(ctStart))
		mac := hmac.New(sha256.New, k.public())
		mac.Write([]byte(input))
		return input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	}
	slash := ctClaims(ctStart)
	slash["iss"] = ctIssuer + "/"
	long := ctClaims(ctStart)
	long["pad"] = strings.Repeat("p", 16<<10)
	for name, raw := range map[string]string{
		"typ JWT":     header("typ", "JWT"),
		"typ missing": header("typ", nil),
		"alg none": segment(map[string]any{"alg": "none", "typ": "at+jwt", "kid": "a"}) +
			"." + segment(ctClaims(ctStart)) + ".",
		"alg HS256 with the public key as secret": hs256(),
		"alg RS256":                  header("alg", "RS256"),
		"signature of another key":   signParts(other, ctHeader(other), ctClaims(ctStart)),
		"issuer with trailing slash": signParts(k, ctHeader(k), slash),
		"no dots":                    "abc",
		"over 16 KiB":                signParts(k, ctHeader(k), long),
		"unknown kid":                header("kid", "nope"),
		"header not base64":          "!!!.e30.AA",
		"header not JSON":            "AAAA.e30.AA",
		"critical header":            header("crit", []string{"exp"}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newVerifier(s.URL, &ctClock{t: ctStart}).Verify(context.Background(), raw)
			wantRefusal(t, err, app.ErrCallTokenInvalid)
		})
	}
}

func TestCallTokenVerifierRefusesAnotherAudience(t *testing.T) {
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	for _, aud := range []string{ctIssuer, "urn:uuid:11111111-2222-4333-8444-555555555555"} {
		claims := ctClaims(ctStart)
		claims["aud"] = aud
		_, err := v.Verify(context.Background(), signParts(k, ctHeader(k), claims))
		wantRefusal(t, err, app.ErrCallTokenInvalid)
	}
}

func TestCallTokenVerifierReturnsExpiredClaims(t *testing.T) {
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	for _, ago := range []time.Duration{31 * time.Second, 29 * time.Second} {
		claims := ctClaims(ctStart.Add(-15*time.Minute - ago))
		got := wantAccepted(t, v, signParts(k, ctHeader(k), claims))
		if !got.ExpiresAt.Equal(ctStart.Add(-ago)) || got.Subject != ctAgent || got.JTI == "" {
			t.Errorf("claims = %+v", got)
		}
	}
	// Expiry is the only check that is passed on: an expired token for someone else is refused.
	claims := ctClaims(ctStart.Add(-time.Hour))
	claims["aud"] = "x"
	_, err := v.Verify(context.Background(), signParts(k, ctHeader(k), claims))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
}

func TestCallTokenVerifierFollowsKeyRotation(t *testing.T) {
	a, b := newCTKey(t, "a"), newCTKey(t, "b")
	s := newJWKSServer(t, a)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	wantAccepted(t, v, ctToken(a))
	s.set(http.StatusOK, jwksOf(b))
	clock.Advance(11 * time.Second) // a rotation costs at most one unknown-kid window
	wantAccepted(t, v, ctToken(b))
	if n := s.count(); n != 2 {
		t.Errorf("JWKS requests = %d, want 2", n)
	}
}

func TestCallTokenVerifierThrottlesUnknownKids(t *testing.T) {
	a, x := newCTKey(t, "a"), newCTKey(t, "x")
	s := newJWKSServer(t, a)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	for i := range 50 {
		h := ctHeader(a)
		h["kid"] = "unknown-" + strconv.Itoa(i)
		_, err := v.Verify(context.Background(), signParts(a, h, ctClaims(ctStart)))
		want := app.ErrCallTokenUnavailable // throttled: no fetch, so no verdict on the token
		if i == 0 {
			want = app.ErrCallTokenInvalid // fetched, and the kid is not there
		}
		wantRefusal(t, err, want)
	}
	if n := s.count(); n != 1 {
		t.Errorf("JWKS requests = %d, want 1", n)
	}
	clock.Advance(11 * time.Second)
	s.set(http.StatusOK, jwksOf(a, x))
	wantAccepted(t, v, ctToken(x))
}

// Agents calling at once on a cold start share the one fetch; none is refused by the throttle.
func TestCallTokenVerifierSharesTheFirstFetch(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	s.delay = 100 * time.Millisecond
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	raw := ctToken(a)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := v.Verify(context.Background(), raw); err != nil {
				t.Errorf("Verify: %v", err)
			}
		}()
	}
	wg.Wait()
	if n := s.count(); n != 1 {
		t.Errorf("JWKS requests = %d, want 1", n)
	}
}

// A caller that gives up does not take the fetch with it.
func TestCallTokenVerifierKeepsTheFetchOfACancelledRequest(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	s.delay = 100 * time.Millisecond
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err := v.Verify(ctx, ctToken(a))
	wantRefusal(t, err, app.ErrCallTokenUnavailable)
	wantAccepted(t, v, ctToken(a))
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }
func (brokenBody) Close() error             { return nil }

func TestCallTokenVerifierReportsAnUnreachableKeySet(t *testing.T) {
	k := newCTKey(t, "a")
	verify := func(ctx context.Context, v *infra.CallTokenVerifier) error {
		_, err := v.Verify(ctx, ctToken(k))
		return err
	}
	t.Run("closed", func(t *testing.T) {
		s := newJWKSServer(t, k)
		s.Close()
		v := newVerifier(s.URL, &ctClock{t: ctStart})
		wantRefusal(t, verify(context.Background(), v), app.ErrCallTokenUnavailable)
		// Within the throttle window the keys are still unavailable, the token is not judged.
		wantRefusal(t, verify(context.Background(), v), app.ErrCallTokenUnavailable)
	})
	t.Run("503", func(t *testing.T) {
		s := newJWKSServer(t, k)
		s.set(http.StatusServiceUnavailable, nil)
		wantRefusal(t, verify(context.Background(), newVerifier(s.URL, &ctClock{t: ctStart})), app.ErrCallTokenUnavailable)
	})
	t.Run("timeout", func(t *testing.T) {
		s := newJWKSServer(t, k)
		s.delay = 200 * time.Millisecond
		v := infra.NewCallTokenVerifier(infra.CallTokenConfig{
			Issuer: ctIssuer, Audience: ctAudience, JWKSURL: s.URL,
			HTTPClient: &http.Client{Timeout: 20 * time.Millisecond},
		})
		wantRefusal(t, verify(context.Background(), v), app.ErrCallTokenUnavailable)
	})
	t.Run("broken body", func(t *testing.T) {
		v := infra.NewCallTokenVerifier(infra.CallTokenConfig{
			Issuer: ctIssuer, Audience: ctAudience, JWKSURL: "http://jwks.test/keys",
			HTTPClient: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.ReadCloser(brokenBody{})}, nil
			})},
		})
		wantRefusal(t, verify(context.Background(), v), app.ErrCallTokenUnavailable)
	})
	t.Run("cancelled request", func(t *testing.T) {
		s := newJWKSServer(t, k)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		wantRefusal(t, verify(ctx, newVerifier(s.URL, &ctClock{t: ctStart})), app.ErrCallTokenUnavailable)
	})
	for name, answer := range map[string]struct {
		status int
		body   []byte
	}{
		"404":               {http.StatusNotFound, jwksOf(k)},
		"204":               {http.StatusNoContent, nil},
		"over 1 MiB":        {http.StatusOK, append(jwksOf(k), bytes.Repeat([]byte(" "), 2<<20)...)},
		"not JSON":          {http.StatusOK, []byte("<html>")},
		"no keys member":    {http.StatusOK, []byte(`{}`)},
		"null":              {http.StatusOK, []byte(`null`)},
		"keys null":         {http.StatusOK, []byte(`{"keys":null}`)},
		"keys is an object": {http.StatusOK, []byte(`{"keys":{}}`)},
		"keys is a string":  {http.StatusOK, []byte(`{"keys":"a"}`)},
	} {
		t.Run(name, func(t *testing.T) {
			s := newJWKSServer(t, k)
			s.set(answer.status, answer.body)
			wantRefusal(t, verify(context.Background(), newVerifier(s.URL, &ctClock{t: ctStart})), app.ErrCallTokenUnavailable)
		})
	}
}

func TestCallTokenVerifierSkipsKeysItCannotUse(t *testing.T) {
	k := newCTKey(t, "a")
	var set struct {
		Keys []any `json:"keys"`
	}
	if err := json.Unmarshal(jwksOf(k), &set); err != nil {
		t.Fatal(err)
	}
	x := base64.RawURLEncoding.EncodeToString(k.public())
	set.Keys = append([]any{
		"junk",
		map[string]any{"kty": "RSA", "kid": "a", "n": "AQAB", "e": "AQAB"},
		map[string]any{"kty": "OKP", "crv": "X25519", "kid": "a", "x": x},
		map[string]any{"kty": "OKP", "crv": "Ed25519", "kid": "a", "x": "AAAA"},
		map[string]any{"kty": "OKP", "crv": "Ed25519", "kid": "a", "x": "!"},
		map[string]any{"kty": "OKP", "crv": "Ed25519", "kid": 7, "x": x},
	}, set.Keys...)
	body, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	s := newJWKSServer(t)
	s.set(http.StatusOK, body)
	wantAccepted(t, newVerifier(s.URL, &ctClock{t: ctStart}), ctToken(k))
}

// Every key of the fetched set is cached, used or not, and a kid never changes its key (it is the
// key's thumbprint): a forged signature under it causes no fetch, inside or outside the window.
func TestCallTokenVerifierForgedKnownKidDoesNotRefetch(t *testing.T) {
	a, b := newCTKey(t, "a"), newCTKey(t, "b")
	s := newJWKSServer(t, a, b)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	wantAccepted(t, v, ctToken(a))
	for _, kid := range []string{"a", "b"} {
		for range 25 {
			_, err := v.Verify(context.Background(), ctToken(newCTKey(t, kid)))
			wantRefusal(t, err, app.ErrCallTokenInvalid)
		}
		clock.Advance(11 * time.Second)
	}
	wantAccepted(t, v, ctToken(b))
	if n := s.count(); n != 1 {
		t.Errorf("JWKS requests = %d, want 1", n)
	}
}

func TestCallTokenVerifierDoesNotJudgeAThrottledUnknownKid(t *testing.T) {
	a, b := newCTKey(t, "a"), newCTKey(t, "b")
	s := newJWKSServer(t, a)
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	wantAccepted(t, v, ctToken(a))
	s.set(http.StatusOK, jwksOf(a, b))
	_, err := v.Verify(context.Background(), ctToken(b))
	wantRefusal(t, err, app.ErrCallTokenUnavailable)
	if n := s.count(); n != 1 {
		t.Errorf("JWKS requests = %d, want 1", n)
	}
}

func TestCallTokenVerifierRefreshesAnOldKeySet(t *testing.T) {
	a, b := newCTKey(t, "a"), newCTKey(t, "b")
	s := newJWKSServer(t, a)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	wantAccepted(t, v, ctToken(a))
	s.set(http.StatusOK, jwksOf(b))
	clock.Advance(10 * time.Minute)
	wantAccepted(t, v, ctToken(a))
	if n := s.count(); n != 1 {
		t.Fatalf("JWKS requests at 10 min = %d, want 1", n)
	}
	clock.Advance(time.Second)
	_, err := v.Verify(context.Background(), ctToken(a))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
	wantAccepted(t, v, ctToken(b))
	if n := s.count(); n != 2 {
		t.Errorf("JWKS requests = %d, want 2", n)
	}
}

func TestCallTokenVerifierKeepsTheOldKeySetWhileARefreshFails(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	wantAccepted(t, v, ctToken(a))
	s.set(http.StatusServiceUnavailable, nil)
	clock.Advance(11 * time.Minute)
	wantAccepted(t, v, ctToken(a)) // the refresh fails
	wantAccepted(t, v, ctToken(a)) // the next one is throttled
	_, err := v.Verify(context.Background(), ctToken(newCTKey(t, "a")))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
	_, err = v.Verify(context.Background(), ctToken(newCTKey(t, "b")))
	wantRefusal(t, err, app.ErrCallTokenUnavailable)
	if n := s.count(); n != 2 {
		t.Errorf("JWKS requests = %d, want 2", n)
	}
	// The issuer recovers: the next window replaces the set.
	s.set(http.StatusOK, jwksOf(newCTKey(t, "c")))
	clock.Advance(11 * time.Second)
	_, err = v.Verify(context.Background(), ctToken(a))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
}

// A hanging issuer holds only the caller that started the refresh: once it has failed, the others
// are served from the old set.
func TestCallTokenHungRefresh(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	wantAccepted(t, v, ctToken(a))
	s.set(http.StatusServiceUnavailable, nil)
	clock.Advance(11 * time.Minute)
	wantAccepted(t, v, ctToken(a))
	s.mu.Lock()
	s.delay = 500 * time.Millisecond
	s.mu.Unlock()
	clock.Advance(11 * time.Second)
	started := make(chan struct{})
	go func() {
		defer close(started)
		wantAccepted(t, v, ctToken(a))
	}()
	for deadline := time.Now().Add(5 * time.Second); s.count() < 3; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no refresh was started")
		}
	}
	begin := time.Now()
	wantAccepted(t, v, ctToken(a))
	if d := time.Since(begin); d > 250*time.Millisecond {
		t.Errorf("waited %v for a refresh that was not needed", d)
	}
	<-started
}

func TestCallTokenVerifierFollowsNoRedirect(t *testing.T) {
	k := newCTKey(t, "a")
	target := newJWKSServer(t, k)
	s := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	t.Cleanup(s.Close)
	_, err := newVerifier(s.URL, &ctClock{t: ctStart}).Verify(context.Background(), ctToken(k))
	wantRefusal(t, err, app.ErrCallTokenUnavailable)
	if n := target.count(); n != 0 {
		t.Errorf("requests to the redirect target = %d", n)
	}
}

func TestCallTokenVerifierMakesNoRequestWhenBuilt(t *testing.T) {
	s := newJWKSServer(t, newCTKey(t, "a"))
	newVerifier(s.URL, &ctClock{t: ctStart})
	if n := s.count(); n != 0 {
		t.Errorf("requests = %d", n)
	}
}

func TestCallTokenVerifierLogsNoToken(t *testing.T) {
	k, other := newCTKey(t, "a"), newCTKey(t, "a")
	s := newJWKSServer(t, k)
	var buf bytes.Buffer
	v := infra.NewCallTokenVerifier(infra.CallTokenConfig{
		Issuer: ctIssuer, Audience: ctAudience, JWKSURL: s.URL,
		Logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	raw := ctToken(other)
	_, err := v.Verify(context.Background(), raw)
	wantRefusal(t, err, app.ErrCallTokenInvalid)
	logs := buf.String()
	if !strings.Contains(logs, `"msg":"call token refused"`) || !strings.Contains(logs, `"reason":"signature"`) {
		t.Errorf("logs = %s", logs)
	}
	for _, part := range strings.Split(raw, ".") {
		if strings.Contains(logs, part) {
			t.Error("the log holds a part of the token")
		}
	}
}

// An outage is the verdict of the verification that met it: a later token refused with the cached
// key is invalid, or the limiter would not count it until the next fetch.
func TestCallTokenVerifierForgetsAPastOutage(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	wantAccepted(t, v, ctToken(a))
	s.set(http.StatusServiceUnavailable, nil)
	clock.Advance(11 * time.Second)
	_, err := v.Verify(context.Background(), ctToken(newCTKey(t, "b")))
	wantRefusal(t, err, app.ErrCallTokenUnavailable)
	wantAccepted(t, v, ctToken(a))
	claims := ctClaims(ctStart)
	claims["aud"] = "x"
	_, err = v.Verify(context.Background(), signParts(a, ctHeader(a), claims))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
}

// A well-formed answer replaces the cache even without a usable key: that is how all keys are
// revoked.
func TestCallTokenVerifierAnEmptySetRevokes(t *testing.T) {
	for name, body := range map[string][]byte{
		"no keys":        jwksOf(),
		"no usable keys": []byte(`{"keys":[{"kty":"RSA","kid":"a","n":"AQAB","e":"AQAB"}]}`),
	} {
		t.Run(name, func(t *testing.T) {
			a := newCTKey(t, "a")
			s := newJWKSServer(t, a)
			clock := &ctClock{t: ctStart}
			v := newVerifier(s.URL, clock)
			wantAccepted(t, v, ctToken(a))
			s.set(http.StatusOK, body)
			clock.Advance(10*time.Minute + time.Second)
			_, err := v.Verify(context.Background(), ctToken(a))
			wantRefusal(t, err, app.ErrCallTokenInvalid)
		})
	}
}

func TestCallTokenVerifierDropsAKeySetOlderThanAnHour(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	clock := &ctClock{t: ctStart}
	v := newVerifier(s.URL, clock)
	wantAccepted(t, v, ctToken(a))
	s.set(http.StatusServiceUnavailable, nil)
	clock.Advance(time.Hour)
	wantAccepted(t, v, ctToken(a)) // the refresh fails, the set is still young enough
	clock.Advance(time.Second)
	_, err := v.Verify(context.Background(), ctToken(a)) // throttled
	wantRefusal(t, err, app.ErrCallTokenUnavailable)
	clock.Advance(11 * time.Second)
	_, err = v.Verify(context.Background(), ctToken(a)) // a failed refresh
	wantRefusal(t, err, app.ErrCallTokenUnavailable)
	s.mu.Lock()
	s.delay = 100 * time.Millisecond
	s.mu.Unlock()
	clock.Advance(11 * time.Second)
	var wg sync.WaitGroup
	for range 5 { // while a refresh is in flight
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.Verify(context.Background(), ctToken(a))
			wantRefusal(t, err, app.ErrCallTokenUnavailable)
		}()
	}
	wg.Wait()
	s.set(http.StatusOK, jwksOf(a))
	clock.Advance(11 * time.Second)
	wantAccepted(t, v, ctToken(a))
}

// A request that gave up is still judged when judging needs no fetch.
func TestCallTokenVerifierJudgesACancelledRequestFromTheCache(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	wantAccepted(t, v, ctToken(a))
	claims := ctClaims(ctStart)
	claims["aud"] = "x"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := v.Verify(ctx, signParts(a, ctHeader(a), claims))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
}

func TestCallTokenVerifierRefusesAForgedExpiredToken(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	wantAccepted(t, v, ctToken(a))
	forger := newCTKey(t, "a")
	got, err := v.Verify(context.Background(), signParts(forger, ctHeader(forger), ctClaims(ctStart.Add(-time.Hour))))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
	if got.Subject != "" {
		t.Errorf("claims = %+v, want none", got)
	}
}

// tokenOfLength pads a good token to exactly n bytes.
func tokenOfLength(t *testing.T, k ctKey, n int) string {
	t.Helper()
	for headerPad := range 4 {
		header := ctHeader(k)
		header["x"] = strings.Repeat("h", headerPad)
		// Base64 makes three bytes of padding four of token: start just short of n.
		for pad := max(0, (n-len(signParts(k, header, ctClaims(ctStart))))*3/4-16); pad < n; pad++ {
			claims := ctClaims(ctStart)
			claims["pad"] = strings.Repeat("p", pad)
			raw := signParts(k, header, claims)
			if len(raw) == n {
				return raw
			}
			if len(raw) > n {
				break
			}
		}
	}
	t.Fatalf("no token of %d bytes", n)
	return ""
}

func TestCallTokenVerifierLengthLimit(t *testing.T) {
	a := newCTKey(t, "a")
	s := newJWKSServer(t, a)
	v := newVerifier(s.URL, &ctClock{t: ctStart})
	wantAccepted(t, v, tokenOfLength(t, a, 16<<10))
	_, err := v.Verify(context.Background(), tokenOfLength(t, a, 16<<10+1))
	wantRefusal(t, err, app.ErrCallTokenInvalid)
}

func TestCallTokenVerifierWarnsOfEachFailedFetch(t *testing.T) {
	k := newCTKey(t, "a")
	const marker = "text-of-the-registry"
	answer := func(status int, body string) roundTrip {
		return func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
	}
	for reason, transport := range map[string]roundTrip{
		"status_4xx":     answer(http.StatusNotFound, marker),
		"status_5xx":     answer(http.StatusBadGateway, marker),
		"status_other":   answer(http.StatusNoContent, ""),
		"redirect":       answer(http.StatusFound, marker),
		"bad_json":       answer(http.StatusOK, marker),
		"body_too_large": answer(http.StatusOK, strings.Repeat(" ", 2<<20)),
		"connect":        func(*http.Request) (*http.Response, error) { return nil, errors.New(marker) },
		"timeout":        func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded },
	} {
		t.Run(reason, func(t *testing.T) {
			var buf bytes.Buffer
			v := infra.NewCallTokenVerifier(infra.CallTokenConfig{
				Issuer: ctIssuer, Audience: ctAudience, JWKSURL: "http://jwks.test/private-path",
				HTTPClient: &http.Client{Transport: transport},
				Logger:     slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})),
			})
			for range 3 { // the second and third are throttled
				_, err := v.Verify(context.Background(), ctToken(k))
				wantRefusal(t, err, app.ErrCallTokenUnavailable)
			}
			logs := buf.String()
			if n := strings.Count(logs, "\n"); n != 1 {
				t.Errorf("%d records, want 1: %s", n, logs)
			}
			if !strings.Contains(logs, `"level":"WARN","msg":"call token keys unavailable","reason":"`+reason+`"}`) {
				t.Errorf("logs = %s", logs)
			}
			if strings.Contains(logs, marker) || strings.Contains(logs, "private-path") {
				t.Errorf("the log holds text of the request: %s", logs)
			}
		})
	}
}

// A document that is not a key set is a failed fetch: it revokes nothing.
func TestCallTokenVerifierKeepsTheSetOnADocumentThatIsNoKeySet(t *testing.T) {
	for _, body := range []string{`{}`, `null`, `{"keys":null}`, `{"keys":{}}`, `{"keys":"a"}`, `{"Keys":[]}`} {
		t.Run(body, func(t *testing.T) {
			a := newCTKey(t, "a")
			s := newJWKSServer(t, a)
			clock := &ctClock{t: ctStart}
			var buf bytes.Buffer
			v := infra.NewCallTokenVerifier(infra.CallTokenConfig{
				Issuer: ctIssuer, Audience: ctAudience, JWKSURL: s.URL, Clock: clock,
				Logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})),
			})
			wantAccepted(t, v, ctToken(a))
			s.set(http.StatusOK, []byte(body))
			clock.Advance(10*time.Minute + time.Second)
			wantAccepted(t, v, ctToken(a))
			if !strings.Contains(buf.String(), `"reason":"bad_json"`) {
				t.Errorf("logs = %s", buf.String())
			}
		})
	}
}

// The issuer's ids of an on-behalf token: the person, a delegating agent, the delegation and txn.
const (
	ctPerson     = "0b7e6a52-1111-4c2d-9f3a-2d4e6f8a0b1c"
	ctOtherAgent = "0b7e6a52-2222-4c2d-9f3a-2d4e6f8a0b1c"
	ctThirdAgent = "0b7e6a52-3333-4c2d-9f3a-2d4e6f8a0b1c"
	ctDelegation = "0b7e6a52-4444-4c2d-9f3a-2d4e6f8a0b1c"
	ctTxn        = "0123456789abcdef0123456789abcdef"
)

// ctAct is an act entry as the issuer signs it, over the next one when given.
func ctAct(sub string, next map[string]any) map[string]any {
	a := map[string]any{"iss": ctIssuer, "sub": sub, "sub_profile": "ai_agent"}
	if next != nil {
		a["act"] = next
	}
	return a
}

func ctActor(sub string) domain.CallTokenActor {
	return domain.CallTokenActor{Issuer: ctIssuer, Subject: sub, SubjectProfile: "ai_agent"}
}

func verifyWith(t *testing.T, set map[string]any) (domain.CallTokenClaims, error) {
	t.Helper()
	k := newCTKey(t, "a")
	s := newJWKSServer(t, k)
	claims := ctClaims(ctStart)
	maps.Copy(claims, set)
	return newVerifier(s.URL, &ctClock{t: ctStart}).Verify(context.Background(), signParts(k, ctHeader(k), claims))
}

func TestVerifyDecodesOnBehalfClaims(t *testing.T) {
	got, err := verifyWith(t, map[string]any{
		"sub": ctPerson, "sub_profile": "user", "act": ctAct(ctAgent, nil),
		"idp":        map[string]any{"iss": "https://idp.example", "sub": "person-1"},
		"delegation": ctDelegation, "txn": ctTxn, "parent_jti": "jti-0",
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	gotV2 := domain.CallTokenClaims{
		SubjectProfile: got.SubjectProfile, Act: got.Act, IDP: got.IDP,
		Delegation: got.Delegation, Txn: got.Txn, ParentJTI: got.ParentJTI,
	}
	want := domain.CallTokenClaims{
		SubjectProfile: "user", Act: []domain.CallTokenActor{ctActor(ctAgent)},
		IDP:        &domain.CallTokenIdentity{Issuer: "https://idp.example", Subject: "person-1"},
		Delegation: ctDelegation, Txn: ctTxn, ParentJTI: "jti-0",
	}
	if !reflect.DeepEqual(gotV2, want) {
		t.Errorf("v2 claims = %+v, want %+v", gotV2, want)
	}
}

func TestVerifyFlattensNestedAct(t *testing.T) {
	got, err := verifyWith(t, map[string]any{
		"act": ctAct(ctAgent, ctAct(ctOtherAgent, ctAct(ctThirdAgent, nil))),
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := []domain.CallTokenActor{ctActor(ctAgent), ctActor(ctOtherAgent), ctActor(ctThirdAgent)}
	if !slices.Equal(got.Act, want) {
		t.Errorf("act = %+v, want %+v", got.Act, want)
	}
}

func TestVerifyActOfWrongTypeIsMalformed(t *testing.T) {
	for name, act := range map[string]any{
		"string": "x",
		"nested": map[string]any{"sub": ctAgent, "act": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := verifyWith(t, map[string]any{"act": act})
			wantRefusal(t, err, app.ErrCallTokenInvalid)
		})
	}
}

func TestVerifyV1TokenHasNoV2Claims(t *testing.T) {
	got, err := verifyWith(t, nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got.SubjectProfile != "" || got.Act != nil || got.IDP != nil ||
		got.Delegation != "" || got.Txn != "" || got.ParentJTI != "" {
		t.Errorf("claims = %+v, want no v2 claims", got)
	}
}
