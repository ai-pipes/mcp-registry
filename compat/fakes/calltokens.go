//go:build compat

package fakes

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// CallTokenIssuer is an agents registry as the gateway sees it: the keys of its STS at
// /.well-known/jwks.json and tokens signed with them; and the registry's side of the gateway's
// publication (POST /oauth/token with a private_key_jwt assertion of the resource's key, PUT
// /api/v1/resource/sections). It speaks https, as the gateway asks of an
// issuer that is not on loopback, with a certificate of its own authority (CAPEM): the app
// container trusts it through SSL_CERT_FILE, as an installation with an internal CA does.
//
// It is also the registry's side of the link made with a link string: the discovery document, the
// exchange of the code for a resource (POST /api/v1/resource-links), the events feed (GET
// /api/v1/resource/events) and the resource's own unlink (DELETE /api/v1/resource/link). The
// exchange replaces the resource's key with the one the gateway sent.
type CallTokenIssuer struct {
	key   ed25519.PrivateKey
	kid   string
	url   string
	caPEM []byte

	resourceID     string // the client id of the gateway's resource
	resourceName   string
	resourceKeyPEM []byte

	mu             sync.Mutex
	resourcePublic ed25519.PublicKey // of the variables' key, or of the last exchanged link code
	linkCode       string            // the pending link code, "" = none or used
	linkedJWK      map[string]any    // the public key of the last exchange
	events         []feedEvent       // the feed; the sequence number of events[i] is i+1
	refusing       bool              // the resource's credentials are not taken
	unlinked       bool              // the resource gave its link back; a new exchange clears it

	assertions map[string]bool   // jti of the accepted assertions
	tokens     map[string]string // access token -> client id
	published  [][]map[string]string
	publishers []string // client id of each accepted publication
	contracts  []int
	failing    bool
	failures   int

	bridge bridgeState // the registry's side of the gateway's bridge agent (bridge_registry.go)
}

// CallTokenClaimsInput is what a test chooses about a call token.
type CallTokenClaimsInput struct {
	Sub, Aud string
	TTL      time.Duration // negative: the token expired that long ago
	Typ      string        // "" = at+jwt
	Scope    string        // "" = no scope claim
	Groups   []string      // nil = no groups claim
	NoCnf    bool          // an agent without a key pair: no cnf claim
	JTI      string        // "" = a random one
	IssuedAt time.Time     // zero = now; TTL counts from it

	// Contract v2; a zero value leaves the claim out.
	SubProfile string     // sub_profile
	ClientID   string     // client_id, the presenter; "" = Sub
	Act        []string   // agent ids of the act chain, outermost first
	IDP        *[2]string // idp.iss, idp.sub
	Delegation string
	Txn        string
}

// resourceName is the name of the gateway's resource in the fake registry (the default of
// CALL_TOKEN_RESOURCE_NAME).
const resourceName = "mcp"

// StartCallTokenIssuer starts an issuer that stops with the test. resourceID is the client id of
// the gateway's resource: the only iss and sub a client assertion may name.
func StartCallTokenIssuer(t *testing.T, resourceID string) *CallTokenIssuer {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := b64(public)
	// The RFC 7638 thumbprint of the key.
	sum := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + x + `"}`))
	i := &CallTokenIssuer{
		key: private, kid: b64(sum[:]),
		resourceID: resourceID, resourceName: resourceName, assertions: map[string]bool{}, tokens: map[string]string{},
	}
	resourcePublic, resourcePrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(resourcePrivate)
	if err != nil {
		t.Fatal(err)
	}
	i.resourcePublic = resourcePublic
	i.resourceKeyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	cert, caPEM := selfSigned(t)
	i.caPEM = caPEM
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(caPEM)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{
			{"kty": "OKP", "crv": "Ed25519", "x": x, "kid": i.kid, "use": "sig", "alg": "EdDSA"},
		}})
	})
	mux.HandleFunc("POST /oauth/token", i.token)
	mux.HandleFunc("PUT /api/v1/resource/sections", i.putSections)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", i.discovery)
	mux.HandleFunc("POST /api/v1/resource-links", i.exchangeLinkCode)
	mux.HandleFunc("GET /api/v1/resource/events", i.feed)
	mux.HandleFunc("DELETE /api/v1/resource/link", i.unlinkSelf)
	i.bridgeRoutes(mux)
	port := serveTLS(t, mux,
		&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		&tls.Config{RootCAs: roots, ServerName: containerHost, MinVersion: tls.VersionTLS12})
	i.url = "https" + baseURL(port)[len("http"):]
	return i
}

// URL is the issuer as the app container reaches it.
func (i *CallTokenIssuer) URL() string { return i.url }

// CAPEM is the certificate the app container has to trust.
func (i *CallTokenIssuer) CAPEM() []byte { return i.caPEM }

// ResourceKeyPEM is the private key of the gateway's resource in the registry (Ed25519, PKCS#8),
// for CALL_TOKEN_RESOURCE_KEY_FILE.
func (i *CallTokenIssuer) ResourceKeyPEM() []byte { return i.resourceKeyPEM }

// PublishedSections are the bodies of the accepted publications, in order.
func (i *CallTokenIssuer) PublishedSections() [][]map[string]string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.published)
}

// Publishers are the client ids (iss of the assertion) of the accepted publications, in order.
func (i *CallTokenIssuer) Publishers() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.publishers)
}

// PublishedContracts are the contract members of the accepted publications, in order; 0 where a
// publication has none.
func (i *CallTokenIssuer) PublishedContracts() []int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.contracts)
}

// FailPublications makes PUT /api/v1/resource/sections answer 500 (or stop doing so).
func (i *CallTokenIssuer) FailPublications(fail bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.failing = fail
}

// FailedPublications counts the publications answered 500.
func (i *CallTokenIssuer) FailedPublications() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.failures
}

// token is the client_credentials grant of the gateway's resource: private_key_jwt with the
// resource's key, one use per assertion.
func (i *CallTokenIssuer) token(w http.ResponseWriter, r *http.Request) {
	form, err := url.ParseQuery(readBody(r))
	if err == nil && i.bridgeToken(w, r, form) {
		return
	}
	clientID, ok := "", false
	if err == nil && form.Get("grant_type") == "client_credentials" && form.Get("resource") == i.url &&
		form.Get("client_assertion_type") == "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" {
		clientID, ok = i.assertionClient(form.Get("client_assertion"))
	}
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	access := randomToken("resource-")
	i.mu.Lock()
	if i.refusing || i.unlinked {
		i.mu.Unlock()
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	i.tokens[access] = clientID
	i.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 60})
}

// assertionClient checks a client assertion as the registry does and returns its client id.
func (i *CallTokenIssuer) assertionClient(assertion string) (string, bool) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return "", false
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var claims struct {
		Iss, Sub, Aud, JTI string
		Iat, Exp           int64
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !decodeSegment(parts[0], &header) || !decodeSegment(parts[1], &claims) {
		return "", false
	}
	i.mu.Lock()
	public := i.resourcePublic
	i.mu.Unlock()
	now := time.Now().Unix()
	if header.Alg != "EdDSA" || header.Kid != thumbprintOf(public) ||
		!ed25519.Verify(public, []byte(parts[0]+"."+parts[1]), signature) ||
		claims.Iss != i.resourceID || claims.Sub != claims.Iss || claims.Aud != i.url+"/oauth/token" || claims.JTI == "" ||
		claims.Exp <= now || claims.Exp-claims.Iat > 300 {
		return "", false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.assertions[claims.JTI] {
		return "", false
	}
	i.assertions[claims.JTI] = true
	return claims.Iss, true
}

func decodeSegment(segment string, into any) bool {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	return err == nil && json.Unmarshal(raw, into) == nil
}

func (i *CallTokenIssuer) putSections(w http.ResponseWriter, r *http.Request) {
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var body struct {
		Sections []map[string]string `json:"sections"`
		Contract int                 `json:"contract"`
	}
	decoded := json.Unmarshal([]byte(readBody(r)), &body) == nil && body.Sections != nil
	i.mu.Lock()
	defer i.mu.Unlock()
	clientID, known := i.tokens[bearer]
	switch {
	case !known: // also a refused and an unlinked resource, whose tokens are dropped (S4)
		writeProblem(w, http.StatusUnauthorized, "invalid-resource-token")
	case i.failing:
		i.failures++
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
	case !decoded:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
	default:
		i.published = append(i.published, body.Sections)
		i.publishers = append(i.publishers, clientID)
		i.contracts = append(i.contracts, body.Contract)
		writeJSON(w, http.StatusOK, map[string]any{"id": clientID, "name": i.resourceName, "sections": body.Sections})
	}
}

// Token signs a call token with the claims the registry's STS issues.
func (i *CallTokenIssuer) Token(t *testing.T, c CallTokenClaimsInput) string {
	t.Helper()
	typ := c.Typ
	if typ == "" {
		typ = "at+jwt"
	}
	now := time.Now()
	if !c.IssuedAt.IsZero() {
		now = c.IssuedAt
	}
	exp := now.Add(c.TTL)
	iat := now
	if c.TTL <= 0 {
		iat = exp.Add(-5 * time.Minute)
	}
	jti := c.JTI
	if jti == "" {
		jti = randomToken("jti-")
	}
	client := c.ClientID
	if client == "" {
		client = c.Sub
	}
	claims := map[string]any{
		"iss": i.url, "sub": c.Sub, "client_id": client, "aud": c.Aud,
		"iat": iat.Unix(), "exp": exp.Unix(), "jti": jti,
	}
	if c.Scope != "" {
		claims["scope"] = c.Scope
	}
	if c.Groups != nil {
		claims["groups"] = c.Groups
	}
	if !c.NoCnf {
		jkt := sha256.Sum256([]byte("key of " + client))
		claims["cnf"] = map[string]string{"jkt": b64(jkt[:])}
	}
	if c.SubProfile != "" {
		claims["sub_profile"] = c.SubProfile
	}
	var act map[string]any
	for _, agent := range slices.Backward(c.Act) {
		outer := map[string]any{"iss": i.url, "sub": agent, "sub_profile": "ai_agent"}
		if act != nil {
			outer["act"] = act
		}
		act = outer
	}
	if act != nil {
		claims["act"] = act
	}
	if c.IDP != nil {
		claims["idp"] = map[string]string{"iss": c.IDP[0], "sub": c.IDP[1]}
	}
	if c.Delegation != "" {
		claims["delegation"] = c.Delegation
	}
	if c.Txn != "" {
		claims["txn"] = c.Txn
	}
	signed := b64JSON(t, map[string]any{"alg": "EdDSA", "typ": typ, "kid": i.kid}) + "." + b64JSON(t, claims)
	return signed + "." + b64(ed25519.Sign(i.key, []byte(signed)))
}

func b64JSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b64(raw)
}

// thumbprintOf is the RFC 7638 thumbprint of an Ed25519 public key.
func thumbprintOf(public ed25519.PublicKey) string {
	sum := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + b64(public) + `"}`))
	return b64(sum[:])
}

// feedEvent is one event of the feed, as the registry writes it (contract S5).
type feedEvent struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	AgentID    string `json:"agent_id,omitempty"`
	OccurredAt string `json:"occurred_at"`
	NotBefore  int64  `json:"not_before,omitempty"`
}

var feedCursor = regexp.MustCompile(`^v1\.(0|[1-9][0-9]{0,18})\.(0|[1-9][0-9]{0,18})$`)

// cursorAt is the cursor right after the event of that sequence number.
func cursorAt(sequence int) string { return "v1.1." + strconv.Itoa(sequence) }

// LinkString issues a one-time link code and returns the link string an administrator pastes into
// the gateway. A new code revokes the one before.
func (i *CallTokenIssuer) LinkString() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system random source failing is not recoverable
	}
	code := "rlc_" + b64(b)
	i.mu.Lock()
	defer i.mu.Unlock()
	i.linkCode = code
	return i.url + "/.well-known/oauth-authorization-server#" + code
}

// LinkedJWK is the public_jwk of the last exchanged link code, nil before one.
func (i *CallTokenIssuer) LinkedJWK() map[string]any {
	i.mu.Lock()
	defer i.mu.Unlock()
	return maps.Clone(i.linkedJWK)
}

// PushEvent appends an event to the feed. agentID is "" for resource.access_changed; a notBefore
// of 0 is left out, as agent.resumed has none.
func (i *CallTokenIssuer) PushEvent(eventType, agentID string, notBefore int64) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.events = append(i.events, feedEvent{
		ID: cursorAt(len(i.events) + 1), Type: eventType, AgentID: agentID, NotBefore: notBefore,
		OccurredAt: time.Now().UTC().Format("2006-01-02T15:04:05.000000Z"),
	})
}

// RefuseResource makes the registry stop taking the resource's credentials (or take them again):
// invalid_client for its assertions and invalid-resource-token for the tokens it holds.
func (i *CallTokenIssuer) RefuseResource(refuse bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.refusing = refuse
	if refuse {
		clear(i.tokens)
	}
}

// Unlinked reports whether the resource unlinked itself (DELETE /api/v1/resource/link).
func (i *CallTokenIssuer) Unlinked() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.unlinked
}

// writeProblem is an RFC 9457 error of the registry's API.
func writeProblem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "/problems/" + code, "title": code, "status": status})
}

// discovery is the registry's authorization server metadata with its ecosystem member (S1).
func (i *CallTokenIssuer) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer": i.url, "token_endpoint": i.url + "/oauth/token", "jwks_uri": i.url + "/.well-known/jwks.json",
		"ecosystem": map[string]any{
			"contract_version":            "1",
			"resource_link_endpoint":      i.url + "/api/v1/resource-links",
			"resource_sections_endpoint":  i.url + "/api/v1/resource/sections",
			"resource_events_endpoint":    i.url + "/api/v1/resource/events",
			"resource_link_self_endpoint": i.url + "/api/v1/resource/link",
			"agent_assertion_profiles":    []string{"private_key_jwt", "kubernetes_service_account"},
			"call_token_ttl_seconds":      60,
		},
	})
}

// exchangeLinkCode trades the pending link code for the resource (S2).
func (i *CallTokenIssuer) exchangeLinkCode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string         `json:"code"`
		JWK  map[string]any `json:"public_jwk"`
	}
	if r.Header.Get("Content-Type") != "application/json" || json.Unmarshal([]byte(readBody(r)), &body) != nil {
		writeProblem(w, http.StatusBadRequest, "validation-error")
		return
	}
	x, _ := body.JWK["x"].(string)
	public, err := base64.RawURLEncoding.DecodeString(x)
	_, private := body.JWK["d"]
	if body.JWK["kty"] != "OKP" || body.JWK["crv"] != "Ed25519" || err != nil || len(public) != ed25519.PublicKeySize || private {
		writeProblem(w, http.StatusBadRequest, "validation-error")
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.linkCode == "" || body.Code != i.linkCode {
		writeProblem(w, http.StatusBadRequest, "invalid-link-code")
		return
	}
	i.linkCode, i.unlinked, i.resourcePublic, i.linkedJWK = "", false, public, body.JWK
	clear(i.tokens)
	writeJSON(w, http.StatusCreated, map[string]string{
		"resource_id": i.resourceID, "name": i.resourceName, "audience": "urn:uuid:" + i.resourceID,
		"issuer": i.url, "credential_thumbprint": thumbprintOf(public),
	})
}

// resourceToken reports whether the request carries a resource token the registry still takes.
// The caller holds i.mu.
func (i *CallTokenIssuer) resourceToken(r *http.Request) bool {
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	_, known := i.tokens[bearer]
	return known
}

// feed is the events feed (S5). Without after it answers no events and the head.
func (i *CallTokenIssuer) feed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.resourceToken(r) {
		writeProblem(w, http.StatusUnauthorized, "invalid-resource-token")
		return
	}
	query := r.URL.Query()
	limit := 100
	if query.Has("limit") {
		n, err := strconv.Atoi(query.Get("limit"))
		if err != nil || n < 1 || n > 500 {
			writeProblem(w, http.StatusBadRequest, "validation-error")
			return
		}
		limit = n
	}
	from := len(i.events)
	if query.Has("after") {
		parts := feedCursor.FindStringSubmatch(query.Get("after"))
		if parts == nil {
			writeProblem(w, http.StatusBadRequest, "invalid-cursor")
			return
		}
		sequence, err := strconv.Atoi(parts[2])
		if err != nil || parts[1] != "1" || sequence > len(i.events) {
			writeProblem(w, http.StatusBadRequest, "invalid-cursor")
			return
		}
		from = sequence
	}
	to := min(from+limit, len(i.events))
	writeJSON(w, http.StatusOK, map[string]any{
		"events": append([]feedEvent{}, i.events[from:to]...), "cursor": cursorAt(to), "more": to < len(i.events),
	})
}

// unlinkSelf is the resource giving its link back (S4).
func (i *CallTokenIssuer) unlinkSelf(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.resourceToken(r) {
		writeProblem(w, http.StatusUnauthorized, "invalid-resource-token")
		return
	}
	i.unlinked = true
	clear(i.tokens)
	w.WriteHeader(http.StatusNoContent)
}

// selfSigned is a certificate for containerHost that is its own authority.
func selfSigned(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "compat agents registry"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{containerHost},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
