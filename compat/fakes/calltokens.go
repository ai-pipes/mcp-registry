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
	"math/big"
	"net/http"
	"net/url"
	"slices"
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
type CallTokenIssuer struct {
	key   ed25519.PrivateKey
	kid   string
	url   string
	caPEM []byte

	resourceID     string // the client id of the gateway's resource
	resourceName   string
	resourcePublic ed25519.PublicKey
	resourceKeyPEM []byte

	mu         sync.Mutex
	assertions map[string]bool   // jti of the accepted assertions
	tokens     map[string]string // access token -> client id
	published  [][]map[string]string
	publishers []string // client id of each accepted publication
	failing    bool
	failures   int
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
	thumbprint := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + b64(i.resourcePublic) + `"}`))
	now := time.Now().Unix()
	if header.Alg != "EdDSA" || header.Kid != b64(thumbprint[:]) ||
		!ed25519.Verify(i.resourcePublic, []byte(parts[0]+"."+parts[1]), signature) ||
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
	}
	decoded := json.Unmarshal([]byte(readBody(r)), &body) == nil && body.Sections != nil
	i.mu.Lock()
	defer i.mu.Unlock()
	clientID, known := i.tokens[bearer]
	switch {
	case !known:
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
	case i.failing:
		i.failures++
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
	case !decoded:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
	default:
		i.published = append(i.published, body.Sections)
		i.publishers = append(i.publishers, clientID)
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
	exp := now.Add(c.TTL)
	iat := now
	if c.TTL <= 0 {
		iat = exp.Add(-5 * time.Minute)
	}
	jti := c.JTI
	if jti == "" {
		jti = randomToken("jti-")
	}
	claims := map[string]any{
		"iss": i.url, "sub": c.Sub, "client_id": c.Sub, "aud": c.Aud,
		"iat": iat.Unix(), "exp": exp.Unix(), "jti": jti,
	}
	if c.Scope != "" {
		claims["scope"] = c.Scope
	}
	if c.Groups != nil {
		claims["groups"] = c.Groups
	}
	if !c.NoCnf {
		jkt := sha256.Sum256([]byte("key of " + c.Sub))
		claims["cnf"] = map[string]string{"jkt": b64(jkt[:])}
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
