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
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"testing"
	"time"
)

// CallTokenIssuer is an agents registry as the gateway sees it: the keys of its STS at
// /.well-known/jwks.json and tokens signed with them. It speaks https, as the gateway asks of an
// issuer that is not on loopback, with a certificate of its own authority (CAPEM): the app
// container trusts it through SSL_CERT_FILE, as an installation with an internal CA does.
type CallTokenIssuer struct {
	key   ed25519.PrivateKey
	kid   string
	url   string
	caPEM []byte
}

// CallTokenClaimsInput is what a test chooses about a call token.
type CallTokenClaimsInput struct {
	Sub, Aud string
	TTL      time.Duration // negative: the token expired that long ago
	Typ      string        // "" = at+jwt
}

// StartCallTokenIssuer starts an issuer that stops with the test.
func StartCallTokenIssuer(t *testing.T) *CallTokenIssuer {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := b64(public)
	// The RFC 7638 thumbprint of the key.
	sum := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + x + `"}`))
	i := &CallTokenIssuer{key: private, kid: b64(sum[:])}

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
	jkt := sha256.Sum256([]byte("key of " + c.Sub))
	signed := b64JSON(t, map[string]any{"alg": "EdDSA", "typ": typ, "kid": i.kid}) + "." + b64JSON(t, map[string]any{
		"iss": i.url, "sub": c.Sub, "client_id": c.Sub, "aud": c.Aud,
		"iat": iat.Unix(), "exp": exp.Unix(), "jti": randomToken("jti-"), "scope": "call",
		"cnf": map[string]string{"jkt": b64(jkt[:])},
	})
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
