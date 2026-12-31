package infra_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
)

const (
	brIssuer = "https://registry.test"
	brAgent  = "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"
	brTarget = "1d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f02"
	brDeleg  = "2d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f03"
	brTxn    = "0123456789abcdef0123456789abcdef"
	brParent = "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"
)

// brRequest is one request the fake registry got.
type brRequest struct {
	method, path, query string
	header              http.Header
	body                string
}

func (r brRequest) form(t *testing.T) url.Values {
	t.Helper()
	v, err := url.ParseQuery(r.body)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// brServer is a fake agents registry that answers by handler and remembers the requests.
type brServer struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []brRequest
}

func newBRServer(t *testing.T, handler func(w http.ResponseWriter, r brRequest)) *brServer {
	t.Helper()
	s := &brServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r := brRequest{method: req.Method, path: req.URL.Path, query: req.URL.RawQuery, header: req.Header.Clone(), body: string(b)}
		s.mu.Lock()
		s.reqs = append(s.reqs, r)
		s.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *brServer) requests() []brRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]brRequest(nil), s.reqs...)
}

func brAnswer(status int, body string) func(http.ResponseWriter, brRequest) {
	return func(w http.ResponseWriter, _ brRequest) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func brCredentials(t *testing.T, base string) (app.BridgeCredentials, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return app.BridgeCredentials{
		AgentID: brAgent, Issuer: brIssuer, RegistryURL: base, TokenEndpoint: base + "/oauth/token",
		Key: infra.NewResourceKey(priv),
	}, pub
}

func brClient() *infra.BridgeClient { return infra.NewBridgeClient(infra.RegistryClientConfig{}) }

// brJWS decodes a compact JWS and checks its signature.
func brJWS(t *testing.T, raw string, pub ed25519.PublicKey) (header, claims map[string]any) {
	t.Helper()
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		t.Fatalf("%d parts", len(parts))
	}
	decode := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), decode(parts[2])) {
		t.Fatal("bad signature")
	}
	if err := json.Unmarshal(decode(parts[0]), &header); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(decode(parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	return header, claims
}

func brThumbprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + base64.RawURLEncoding.EncodeToString(pub) + `"}`))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func brAccessToken(jti string, exp int64) string {
	enc := base64.RawURLEncoding.EncodeToString
	return "eyJ0eXAiOiJhdCtqd3QifQ." + enc([]byte(`{"jti":"`+jti+`","exp":`+strconv.FormatInt(exp, 10)+`}`)) + ".c2ln"
}

func brReason(t *testing.T, err error, sentinel error, reason string) {
	t.Helper()
	var re *app.RegistryError
	if !errors.As(err, &re) || !errors.Is(err, sentinel) || re.Reason != reason {
		t.Fatalf("error = %v, want %v: %s", err, sentinel, reason)
	}
}

func TestRegisterSendsAssertionWithJWKOnFirstTime(t *testing.T) {
	s := newBRServer(t, brAnswer(200, `{"agent_id":"`+brAgent+`","lifecycle":"pending_review","card_status":"pending"}`))
	c, pub := brCredentials(t, s.URL)
	for _, first := range []bool{true, false} {
		got, err := brClient().Register(context.Background(), c, first, "https://mcp.test")
		if err != nil {
			t.Fatal(err)
		}
		if want := (app.Registration{CardStatus: domain.CardPending, Lifecycle: "pending_review"}); got != want {
			t.Fatalf("got %+v", got)
		}
	}
	reqs := s.requests()
	wantBody := `{"url":"https://mcp.test/bridge","agent_card_url":"https://mcp.test/bridge/agent-card.json"}`
	sum := sha256.Sum256([]byte(wantBody))
	for i, r := range reqs {
		if r.method != "POST" || r.path != "/api/v1/register" || r.body != wantBody || r.header.Get("Content-Type") != "application/json" {
			t.Fatalf("request %+v", r)
		}
		raw, ok := strings.CutPrefix(r.header.Get("Authorization"), "Bearer ")
		if !ok {
			t.Fatal("no bearer assertion")
		}
		header, claims := brJWS(t, raw, pub)
		if header["typ"] != "registration+jwt" || header["alg"] != "EdDSA" || header["kid"] != brThumbprint(pub) {
			t.Fatalf("header %v", header)
		}
		if jwk, has := header["jwk"].(map[string]any); has != (i == 0) || has && jwk["crv"] != "Ed25519" {
			t.Fatalf("jwk of request %d: %v", i, header["jwk"])
		}
		iat, _ := claims["iat"].(float64)
		exp, _ := claims["exp"].(float64)
		if claims["iss"] != brAgent || claims["sub"] != brAgent || claims["aud"] != brIssuer+"/api/v1/register" ||
			claims["body_sha256"] != base64.RawURLEncoding.EncodeToString(sum[:]) || exp-iat != 60 || claims["jti"] == "" {
			t.Fatalf("claims %v", claims)
		}
	}
}

func TestRegisterMapsRefusals(t *testing.T) {
	for _, tc := range []struct {
		status   int
		body     string
		sentinel error
		reason   string
	}{
		{403, `{"type":"/problems/credential-pending"}`, app.ErrCredentialPending, "status_4xx"},
		{401, `{"type":"/problems/invalid-key"}`, app.ErrBridgeRefused, "status_4xx"},
		{400, `{"type":"/problems/validation-error","detail":"host_not_allowed: x"}`, app.ErrRegistrationRefused, app.RegistrationHostNotAllowed},
		{422, `{"type":"/problems/invalid-card","detail":"interface_host_not_allowed"}`, app.ErrRegistrationRefused, app.RegistrationInvalidCard},
		{400, `{"type":"/problems/validation-error","detail":"other"}`, app.ErrRegistryUnreachable, "status_4xx"},
		{500, ``, app.ErrRegistryUnreachable, "status_5xx"},
		{200, `{"card_status":"surprise"}`, app.ErrRegistryUnreachable, "malformed_answer"},
	} {
		s := newBRServer(t, brAnswer(tc.status, tc.body))
		c, _ := brCredentials(t, s.URL)
		_, err := brClient().Register(context.Background(), c, true, "https://mcp.test")
		brReason(t, err, tc.sentinel, tc.reason)
	}
}

// brForm checks the fields every exchange has and returns the rest.
func brForm(t *testing.T, r brRequest, pub ed25519.PublicKey) map[string]string {
	t.Helper()
	if r.method != "POST" || r.path != "/oauth/token" || r.header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("request %s %s", r.method, r.path)
	}
	form := r.form(t)
	out := map[string]string{}
	for k, v := range form {
		if len(v) != 1 {
			t.Fatalf("%s is sent %d times", k, len(v))
		}
		out[k] = v[0]
	}
	if out["client_assertion_type"] != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" ||
		out["grant_type"] != "urn:ietf:params:oauth:grant-type:token-exchange" {
		t.Fatalf("form %v", out)
	}
	header, claims := brJWS(t, out["client_assertion"], pub)
	if header["kid"] != brThumbprint(pub) || claims["iss"] != brAgent || claims["sub"] != brAgent || claims["aud"] != brIssuer+"/oauth/token" {
		t.Fatalf("assertion %v %v", header, claims)
	}
	delete(out, "client_assertion")
	delete(out, "client_assertion_type")
	delete(out, "grant_type")
	return out
}

func brSameForm(t *testing.T, got, want map[string]string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("form = %v, want %v", got, want)
	}
}

func TestExchangeIDTokenForm(t *testing.T) {
	s := newBRServer(t, brAnswer(400, `{"error":"consent_required","reason":"consent_pending","consent_request_id":"cr-1",
	  "consent_uri":"https://registry.test/consent/cr-1","interval":5,"expires_in":600}`))
	c, pub := brCredentials(t, s.URL)
	got, err := brClient().ExchangeIDToken(context.Background(), c, kernel.NewSecret("ID-TOKEN"), brTarget, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	brSameForm(t, brForm(t, s.requests()[0], pub), map[string]string{ //nolint:gosec // G101: values of a fake exchange, not credentials
		"subject_token": "ID-TOKEN", "subject_token_type": "urn:ietf:params:oauth:token-type:id_token",
		"resource": "urn:uuid:" + brTarget, "scope": "a b",
	})
	if s.requests()[0].header.Get("Traceparent") != "" {
		t.Fatal("traceparent on the ID token exchange")
	}
	want := app.STSRefusal{
		Code: "consent_required", Reason: "consent_pending", ConsentRequestID: "cr-1",
		ConsentURI: "https://registry.test/consent/cr-1", Interval: 5, ExpiresIn: 600,
	}
	if got.Refusal == nil || *got.Refusal != want || got.Token.IsSet() {
		t.Fatalf("got %+v %+v", got, got.Refusal)
	}
}

func TestExchangeDelegationSendsTxnAndTraceparent(t *testing.T) {
	exp := time.Now().Add(time.Minute).Unix()
	s := newBRServer(t, brAnswer(200, `{"access_token":"`+brAccessToken("j1", exp)+`","token_type":"Bearer","expires_in":60,
	  "delegation_id":"`+brDeleg+`"}`))
	c, pub := brCredentials(t, s.URL)
	got, err := brClient().ExchangeDelegation(context.Background(), c, brDeleg, brTarget, "extract", brTxn, brParent)
	if err != nil {
		t.Fatal(err)
	}
	r := s.requests()[0]
	brSameForm(t, brForm(t, r, pub), map[string]string{ //nolint:gosec // G101: values of a fake exchange, not credentials
		"subject_token": brDeleg, "subject_token_type": "urn:agents-registry:params:oauth:token-type:delegation",
		"resource": "urn:uuid:" + brTarget, "scope": "extract", "txn": brTxn,
	})
	if r.header.Get("Traceparent") != brParent {
		t.Fatalf("traceparent %q", r.header.Get("Traceparent"))
	}
	if got.Refusal != nil || got.JTI != "j1" || got.ExpiresAt.Unix() != exp || got.DelegationID != brDeleg ||
		got.Token.Reveal() != brAccessToken("j1", exp) {
		t.Fatalf("jti %q, delegation %q, refusal %v", got.JTI, got.DelegationID, got.Refusal)
	}
	if out := fmt.Sprintf("%v %+v", got, got); strings.Contains(out, "eyJ") {
		t.Fatal("the answer prints the token")
	}
}

func TestExchangeSuccessWithoutUsableTokenIsMalformed(t *testing.T) {
	for _, body := range []string{
		`{"token_type":"Bearer"}`,
		`{"access_token":"opaque","token_type":"Bearer"}`,
		`{"access_token":"` + brAccessToken("j", 1) + `","token_type":"mac"}`,
		`{"access_token":"` + brAccessToken("", 1) + `","token_type":"Bearer"}`,
		`{"access_token":"` + brAccessToken("j", 1) + `","token_type":"Bearer","delegation_id":"not-a-uuid"}`,
		`nonsense`,
	} {
		s := newBRServer(t, brAnswer(200, body))
		c, _ := brCredentials(t, s.URL)
		_, err := brClient().ExchangeDelegation(context.Background(), c, brDeleg, brTarget, "s", brTxn, brParent)
		brReason(t, err, app.ErrRegistryUnreachable, "malformed_answer")
	}
}

func TestExchangeRefusalStatuses(t *testing.T) {
	for _, tc := range []struct {
		status     int
		retry      string
		body       string
		want       app.STSRefusal
		wantReason string
	}{
		{status: 401, body: `{"error":"invalid_client","reason":"client_not_active"}`, want: app.STSRefusal{Code: "invalid_client", Reason: "client_not_active"}},
		{
			status: 503, retry: "30", body: `{"error":"temporarily_unavailable","reason":"idp_unreachable"}`,
			want: app.STSRefusal{Code: "temporarily_unavailable", Reason: "idp_unreachable", RetryAfter: 30 * time.Second},
		},
		{
			status: 429, retry: "2", body: `{"error":"slow_down","reason":"rate_limited"}`,
			want: app.STSRefusal{Code: "slow_down", Reason: "rate_limited", RetryAfter: 2 * time.Second},
		},
		{
			status: 400, body: `{"error":"consent_required","reason":"presence_required","delegation_id":"` + brDeleg + `"}`,
			want: app.STSRefusal{Code: "consent_required", Reason: "presence_required", DelegationID: brDeleg},
		},
		{status: 400, body: `{"reason":"no_code"}`, wantReason: "status_4xx"},
		{status: 400, body: `{"error":"x","consent_request_id":"` + strings.Repeat("a", 200) + `"}`, wantReason: "status_4xx"},
		{status: 500, body: `{"error":"server_error"}`, wantReason: "status_5xx"},
		{status: 200, body: strings.Repeat(" ", 1<<20+1), wantReason: "malformed_answer"},
	} {
		s := newBRServer(t, func(w http.ResponseWriter, _ brRequest) {
			if tc.retry != "" {
				w.Header().Set("Retry-After", tc.retry)
			}
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		})
		c, _ := brCredentials(t, s.URL)
		got, err := brClient().ExchangeDelegation(context.Background(), c, brDeleg, brTarget, "s", brTxn, brParent)
		if tc.wantReason != "" {
			brReason(t, err, app.ErrRegistryUnreachable, tc.wantReason)
			continue
		}
		if err != nil || got.Refusal == nil || *got.Refusal != tc.want {
			t.Fatalf("%d: %v %+v", tc.status, err, got.Refusal)
		}
	}
}

func TestPollConsentForm(t *testing.T) {
	s := newBRServer(t, brAnswer(400, `{"error":"authorization_pending","reason":"consent_pending"}`))
	c, pub := brCredentials(t, s.URL)
	for _, trace := range [][2]string{{"", ""}, {brTxn, brParent}} {
		got, err := brClient().PollConsent(context.Background(), c, "cr-1", brTarget, "a b", trace[0], trace[1])
		if err != nil || got.Refusal == nil || got.Refusal.Reason != "consent_pending" {
			t.Fatalf("%v %+v", err, got)
		}
	}
	want := map[string]string{ //nolint:gosec // G101: values of a fake exchange, not credentials
		"subject_token": "cr-1", "subject_token_type": "urn:agents-registry:params:oauth:token-type:consent-request",
		"resource": "urn:uuid:" + brTarget, "scope": "a b",
	}
	reqs := s.requests()
	brSameForm(t, brForm(t, reqs[0], pub), want)
	if reqs[0].header.Get("Traceparent") != "" {
		t.Fatal("traceparent without one given")
	}
	want["txn"] = brTxn
	brSameForm(t, brForm(t, reqs[1], pub), want)
	if reqs[1].header.Get("Traceparent") != brParent {
		t.Fatal("no traceparent")
	}
}

// brReads answers the token endpoint and gives the read API to handler.
func brReads(t *testing.T, handler func(w http.ResponseWriter, r brRequest)) *brServer {
	t.Helper()
	var mu sync.Mutex
	issued := 0
	return newBRServer(t, func(w http.ResponseWriter, r brRequest) {
		if r.path == "/oauth/token" {
			mu.Lock()
			issued++
			n := issued
			mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"access_token":"rt-%d","token_type":"Bearer","expires_in":300}`, n)
			return
		}
		handler(w, r)
	})
}

func TestReadAgentUsesRegistryToken(t *testing.T) {
	var calls int
	s := brReads(t, func(w http.ResponseWriter, _ brRequest) {
		calls++
		switch calls {
		case 1: // the cached token is refused once
			w.WriteHeader(401)
		case 2:
			_, _ = io.WriteString(w, `{"id":"`+brTarget+`","label":"Extractor","lifecycle":"active","agent_card_url":"https://x.example.com/card.json","card":{"protocol":"1.0",
			  "accepts_delegated":true,"skills":[{"id":"extract","name":"Extract","description":"d"}]}}`)
		case 3:
			_, _ = io.WriteString(w, `{"id":"`+brTarget+`","label":"Extractor","lifecycle":"active","card":{"protocol":"1.0","skills":[]}}`)
		default:
			w.WriteHeader(404)
		}
	})
	c, _ := brCredentials(t, s.URL)
	client := brClient()
	got, err := client.ReadAgent(context.Background(), c, brTarget)
	if err != nil {
		t.Fatal(err)
	}
	want := app.AgentRead{
		ID: brTarget, Label: "Extractor", Protocol: "1.0", Lifecycle: "active", AcceptsDelegated: true,
		CardURL: "https://x.example.com/card.json",
		Skills:  []app.AgentSkillRead{{ID: "extract", Name: "Extract", Description: "d"}},
	}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Fatalf("got %+v", got)
	}
	reqs := s.requests()
	form := reqs[0].form(t)
	if form.Get("grant_type") != "client_credentials" || form.Get("resource") != brIssuer {
		t.Fatalf("form %v", form.Get("grant_type"))
	}
	if reqs[1].method != "GET" || reqs[1].path != "/api/v1/agents/"+brTarget || reqs[1].header.Get("Authorization") != "Bearer rt-1" ||
		len(reqs) != 4 || reqs[3].header.Get("Authorization") != "Bearer rt-2" {
		t.Fatalf("requests %d", len(reqs))
	}
	if got, err = client.ReadAgent(context.Background(), c, brTarget); err != nil || got.AcceptsDelegated {
		t.Fatalf("a card without the key: %v %+v", err, got)
	}
	_, err = client.ReadAgent(context.Background(), c, brTarget)
	brReason(t, err, app.ErrAgentNotFound, "status_4xx")
}

func TestReadAgentRefusedCredentials(t *testing.T) {
	s := newBRServer(t, brAnswer(401, `{"error":"invalid_client"}`))
	c, _ := brCredentials(t, s.URL)
	_, err := brClient().ReadAgent(context.Background(), c, brTarget)
	brReason(t, err, app.ErrBridgeRefused, "status_4xx")

	s = brReads(t, func(w http.ResponseWriter, _ brRequest) { w.WriteHeader(401) })
	c, _ = brCredentials(t, s.URL)
	_, err = brClient().ListAgents(context.Background(), c)
	brReason(t, err, app.ErrBridgeRefused, "status_4xx")
}

func TestReadCardLimitsBody(t *testing.T) {
	card := `{"name":"x"}`
	s := brReads(t, func(w http.ResponseWriter, r brRequest) {
		if r.path != "/api/v1/agents/"+brTarget+"/card" {
			t.Errorf("path %s", r.path)
		}
		_, _ = io.WriteString(w, card)
	})
	c, _ := brCredentials(t, s.URL)
	got, err := brClient().ReadCard(context.Background(), c, brTarget)
	if err != nil || string(got) != card {
		t.Fatalf("%v %q", err, got)
	}
	card = strings.Repeat("x", 1<<20+1)
	_, err = brClient().ReadCard(context.Background(), c, brTarget)
	brReason(t, err, app.ErrRegistryUnreachable, "malformed_answer")
}

func TestListAgentsPages(t *testing.T) {
	total := 250
	s := brReads(t, func(w http.ResponseWriter, r brRequest) {
		q, _ := url.ParseQuery(r.query)
		offset, _ := strconv.Atoi(q.Get("offset"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		if r.path != "/api/v1/agents" || limit != 200 {
			t.Errorf("request %s %s", r.path, r.query)
		}
		items := []string{}
		for i := offset; i < min(offset+limit, total); i++ {
			// Large pages are read whole.
			items = append(items, fmt.Sprintf(`{"id":"a%d","label":"%s","lifecycle":"active","card":null}`, i, strings.Repeat("l", 8<<10)))
		}
		_, _ = fmt.Fprintf(w, `{"items":[%s],"total":%d,"limit":200,"offset":%d}`, strings.Join(items, ","), total, offset)
	})
	c, _ := brCredentials(t, s.URL)
	got, err := brClient().ListAgents(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	var queries []string
	for _, r := range s.requests()[1:] {
		queries = append(queries, r.query)
	}
	if len(got) != 250 || got[249].ID != "a249" || fmt.Sprint(queries) != "[limit=200&offset=0 limit=200&offset=200]" {
		t.Fatalf("%d agents, %v", len(got), queries)
	}
	total = 5000
	if got, err = brClient().ListAgents(context.Background(), c); err != nil || len(got) != 1000 {
		t.Fatalf("%v: %d agents", err, len(got))
	}
}

func TestBridgeClientNeverFollowsRedirects(t *testing.T) {
	other := newBRServer(t, brAnswer(200, `{}`))
	s := newBRServer(t, func(w http.ResponseWriter, _ brRequest) {
		w.Header().Set("Location", other.URL+"/elsewhere")
		w.WriteHeader(302)
	})
	c, _ := brCredentials(t, s.URL)
	_, err := brClient().ExchangeDelegation(context.Background(), c, brDeleg, brTarget, "s", brTxn, brParent)
	brReason(t, err, app.ErrRegistryUnreachable, "redirect")
	_, err = brClient().Register(context.Background(), c, true, "https://mcp.test")
	brReason(t, err, app.ErrRegistryUnreachable, "redirect")
	_, err = brClient().ReadAgent(context.Background(), c, brTarget)
	brReason(t, err, app.ErrRegistryUnreachable, "redirect")
	if n := len(other.requests()); n != 0 {
		t.Fatalf("%d requests followed", n)
	}
}
