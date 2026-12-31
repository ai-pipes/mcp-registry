package infra_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel/secrettest"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
)

const (
	rcIssuer   = "https://registry.test"
	rcResource = "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"
)

// rcRegistry is a fake agents registry: the token endpoint and the sections endpoint.
type rcRegistry struct {
	*httptest.Server
	mu                        sync.Mutex
	tokenStatus, publishStat  int
	publishBody, tokenBody    string
	forms                     []map[string][]string
	bearers, types, documents []string
}

func newRCRegistry(t *testing.T) *rcRegistry {
	t.Helper()
	r := &rcRegistry{
		tokenStatus: 200, publishStat: 200, publishBody: `{"id":"x","name":"mcp"}`,
		tokenBody: `{"access_token":"SECRET-ACCESS-TOKEN","token_type":"Bearer","expires_in":60}`,
	}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "POST /oauth/token":
			if err := req.ParseForm(); err != nil {
				t.Error(err)
			}
			r.forms = append(r.forms, req.PostForm)
			if r.tokenStatus != 200 {
				w.WriteHeader(r.tokenStatus)
				_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
				return
			}
			_, _ = io.WriteString(w, r.tokenBody)
		case "PUT /api/v1/resource/sections":
			r.bearers = append(r.bearers, req.Header.Get("Authorization"))
			r.types = append(r.types, req.Header.Get("Content-Type"))
			b, _ := io.ReadAll(req.Body)
			r.documents = append(r.documents, string(b))
			if r.publishStat == 302 {
				w.Header().Set("Location", "/elsewhere")
			}
			w.WriteHeader(r.publishStat)
			_, _ = io.WriteString(w, r.publishBody)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(r.Close)
	return r
}

type rcLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *rcLog) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }

func (l *rcLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func rcClient(t *testing.T, reg *rcRegistry, key crypto.Signer, log *rcLog) *infra.ResourceClient {
	t.Helper()
	return infra.NewResourceClient(infra.ResourceClientConfig{
		Issuer: rcIssuer, RegistryURL: reg.URL, ResourceID: rcResource, ResourceName: "mcp", Key: infra.NewResourceKey(key),
		Logger: slog.New(slog.NewTextHandler(log, nil)), Clock: &ctClock{t: ctStart},
	})
}

func rcEdKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

var gitSection = []app.Section{{Name: "git", Title: "Git"}}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func thumbprint(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return b64(sum[:])
}

// checkAssertion checks the form of one token request and returns the assertion's jti.
func checkAssertion(t *testing.T, form map[string][]string, alg, kid string, verify func(signed, sig []byte) bool) string {
	t.Helper()
	one := func(name string) string {
		if len(form[name]) != 1 {
			t.Fatalf("form %s = %v", name, form[name])
		}
		return form[name][0]
	}
	if one("grant_type") != "client_credentials" ||
		one("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" ||
		one("resource") != rcIssuer {
		t.Fatalf("form = %v", form)
	}
	parts := strings.Split(one("client_assertion"), ".")
	if len(parts) != 3 {
		t.Fatalf("assertion has %d parts", len(parts))
	}
	decode := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var header struct{ Alg, Kid string }
	var claims struct {
		Iss, Sub, Aud, Jti string
		Iat, Exp           int64
	}
	if err := json.Unmarshal(decode(parts[0]), &header); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(decode(parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if header.Alg != alg || header.Kid != kid {
		t.Fatalf("header = %+v, want alg %s kid %s", header, alg, kid)
	}
	if claims.Iss != rcResource || claims.Sub != rcResource || claims.Aud != rcIssuer+"/oauth/token" ||
		claims.Iat != ctStart.Unix() || claims.Exp-claims.Iat != 60 || claims.Jti == "" {
		t.Fatalf("claims = %+v", claims)
	}
	if !verify([]byte(parts[0]+"."+parts[1]), decode(parts[2])) {
		t.Fatal("the signature does not verify")
	}
	return claims.Jti
}

func TestResourceClientPublishesWithItsOwnToken(t *testing.T) {
	edKey := rcEdKey(t)
	edPub := edKey.Public().(ed25519.PublicKey) //nolint:forcetypeassert // an ed25519 key
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	point, err := ecKey.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, alg, kid string
		key            crypto.Signer
		verify         func(signed, sig []byte) bool
	}{
		{
			"Ed25519", "EdDSA", thumbprint(fmt.Sprintf(`{"crv":"Ed25519","kty":"OKP","x":%q}`, b64(edPub))), edKey,
			func(signed, sig []byte) bool { return ed25519.Verify(edPub, signed, sig) },
		},
		{
			"P-256", "ES256", thumbprint(fmt.Sprintf(`{"crv":"P-256","kty":"EC","x":%q,"y":%q}`, b64(point[1:33]), b64(point[33:]))), ecKey,
			func(signed, sig []byte) bool {
				if len(sig) != 64 {
					return false
				}
				sum := sha256.Sum256(signed)
				return ecdsa.Verify(&ecKey.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, log := newRCRegistry(t), &rcLog{}
			c := rcClient(t, reg, tc.key, log)
			for range 2 {
				if err := c.PublishSections(context.Background(), gitSection); err != nil {
					t.Fatal(err)
				}
			}
			if len(reg.forms) != 2 || len(reg.documents) != 2 {
				t.Fatalf("forms=%d puts=%d", len(reg.forms), len(reg.documents))
			}
			first := checkAssertion(t, reg.forms[0], tc.alg, tc.kid, tc.verify)
			if second := checkAssertion(t, reg.forms[1], tc.alg, tc.kid, tc.verify); first == second {
				t.Fatal("the jti is not one-time")
			}
			if reg.bearers[0] != "Bearer SECRET-ACCESS-TOKEN" || reg.types[0] != "application/json" ||
				reg.documents[0] != `{"sections":[{"name":"git","title":"Git"}]}` {
				t.Fatalf("PUT: %q %q %s", reg.bearers[0], reg.types[0], reg.documents[0])
			}
			if !strings.Contains(log.String(), `msg="ecosystem sections published" count=1`) || strings.Contains(log.String(), "level=WARN") {
				t.Fatalf("log: %s", log.String())
			}
		})
	}
}

func TestResourceClientSendsAnEmptyListAsAList(t *testing.T) {
	reg, log := newRCRegistry(t), &rcLog{}
	if err := rcClient(t, reg, rcEdKey(t), log).PublishSections(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if reg.documents[0] != `{"sections":[]}` {
		t.Fatalf("PUT: %s", reg.documents[0])
	}
}

func TestResourceClientReportsNeutralReasons(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		arrange      func(*rcRegistry)
	}{
		{"token refused", "token_status_401", func(r *rcRegistry) { r.tokenStatus = 401 }},
		{"publish failed", "publish_status_500", func(r *rcRegistry) { r.publishStat = 500 }},
		{"a redirect is not followed", "publish_status_302", func(r *rcRegistry) { r.publishStat = 302 }},
		{"not the answer", "malformed_answer", func(r *rcRegistry) { r.publishBody = `<html>` }},
		{"an answer over 1 MiB", "malformed_answer", func(r *rcRegistry) {
			r.publishBody = `{"name":"mcp","pad":"` + strings.Repeat("a", 1<<20) + `"}`
		}},
		{"no access token", "malformed_answer", func(r *rcRegistry) { r.tokenBody = `{"token_type":"Bearer"}` }},
		{"no token type", "malformed_answer", func(r *rcRegistry) { r.tokenBody = `{"access_token":"SECRET-ACCESS-TOKEN"}` }},
		{"another token type", "malformed_answer", func(r *rcRegistry) {
			r.tokenBody = `{"access_token":"SECRET-ACCESS-TOKEN","token_type":"DPoP"}`
		}},
		{"closed", "unreachable", func(r *rcRegistry) { r.Close() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, log := newRCRegistry(t), &rcLog{}
			tc.arrange(reg)
			key := rcEdKey(t)
			err := rcClient(t, reg, key, log).PublishSections(context.Background(), gitSection)
			if err == nil {
				t.Fatal("no error")
			}
			if !strings.Contains(log.String(), `level=WARN msg="ecosystem sections not published" reason=`+tc.reason+"\n") {
				t.Fatalf("log: %s", log.String())
			}
			der, derr := x509.MarshalPKCS8PrivateKey(key)
			if derr != nil {
				t.Fatal(derr)
			}
			secrets := []string{"SECRET-ACCESS-TOKEN", "PRIVATE KEY", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}
			for _, f := range reg.forms {
				secrets = append(secrets, f["client_assertion"]...)
			}
			for _, s := range secrets {
				if strings.Contains(err.Error(), s) || strings.Contains(log.String(), s) {
					t.Fatalf("a secret leaked: err=%v log=%s", err, log.String())
				}
			}
		})
	}
}

func TestResourceClientTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	log := &rcLog{}
	c := infra.NewResourceClient(infra.ResourceClientConfig{
		Issuer: rcIssuer, RegistryURL: srv.URL, ResourceID: rcResource, ResourceName: "mcp", Key: infra.NewResourceKey(rcEdKey(t)),
		Logger: slog.New(slog.NewTextHandler(log, nil)), HTTPClient: &http.Client{Timeout: 50 * time.Millisecond},
	})
	if err := c.PublishSections(context.Background(), gitSection); err == nil || !strings.Contains(log.String(), "reason=unreachable") {
		t.Fatalf("err=%v log=%s", err, log.String())
	}
}

func TestResourceClientCutsAt256(t *testing.T) {
	reg, log := newRCRegistry(t), &rcLog{}
	var sections []app.Section
	for i := 299; i >= 0; i-- {
		sections = append(sections, app.Section{Name: fmt.Sprintf("s%03d", i), Title: "T"})
	}
	given := slices.Clone(sections)
	if err := rcClient(t, reg, rcEdKey(t), log).PublishSections(context.Background(), sections); err != nil {
		t.Fatal(err)
	}
	var doc struct{ Sections []struct{ Name string } }
	if err := json.Unmarshal([]byte(reg.documents[0]), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Sections) != 256 || doc.Sections[0].Name != "s000" || doc.Sections[255].Name != "s255" {
		t.Fatalf("%d sections, first %q, last %q", len(doc.Sections), doc.Sections[0].Name, doc.Sections[len(doc.Sections)-1].Name)
	}
	if !strings.Contains(log.String(), `msg="ecosystem sections over the limit" count=300 limit=256`) {
		t.Fatalf("log: %s", log.String())
	}
	if !slices.Equal(sections, given) {
		t.Fatal("the caller's list was reordered")
	}
}

// The registry takes a body of at most 64 KiB, which long titles reach before the 256 sections.
func TestResourceClientCutsTheBodyAt64KiB(t *testing.T) {
	const limit = 64 << 10
	reg, log := newRCRegistry(t), &rcLog{}
	var sections []app.Section
	for i := range 100 {
		sections = append(sections, app.Section{Name: fmt.Sprintf("s%03d", i), Title: strings.Repeat("Ж", 500)})
	}
	if err := rcClient(t, reg, rcEdKey(t), log).PublishSections(context.Background(), sections); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Sections []struct{ Name, Title string }
	}
	if err := json.Unmarshal([]byte(reg.documents[0]), &doc); err != nil {
		t.Fatal(err)
	}
	n := len(doc.Sections)
	if n == 0 || n >= len(sections) || doc.Sections[0].Name != "s000" || doc.Sections[n-1].Name != fmt.Sprintf("s%03d", n-1) {
		t.Fatalf("%d sections sent", n)
	}
	one, err := json.Marshal(map[string]string{"name": "s000", "title": sections[0].Title})
	if err != nil {
		t.Fatal(err)
	}
	if size := len(reg.documents[0]); size > limit || size+len(",")+len(one) <= limit {
		t.Fatalf("body of %d bytes with %d sections", size, n)
	}
	want := fmt.Sprintf(`level=WARN msg="ecosystem sections over the limit" count=100 sent=%d limit_bytes=65536`, n)
	if !strings.Contains(log.String(), want) || !strings.Contains(log.String(), fmt.Sprintf(`msg="ecosystem sections published" count=%d`, n)) {
		t.Fatalf("log: %s", log.String())
	}
}

// Neither the configuration nor the client prints the resource's private key, however it is held.
func TestResourceClientNeverPrintsItsKey(t *testing.T) {
	key := rcEdKey(t)
	forbidden := secrettest.Forbidden(t, key.Seed(), []byte(key))
	cfg := infra.ResourceClientConfig{Issuer: rcIssuer, ResourceID: rcResource, ResourceName: "mcp", Key: infra.NewResourceKey(key)}
	secrettest.AssertUnprintable(t, "ResourceClientConfig", cfg, forbidden)
	secrettest.AssertUnprintable(t, "ResourceClient", infra.NewResourceClient(cfg), forbidden)
}

func TestResourceClientWarnsOnAnotherName(t *testing.T) {
	reg, log := newRCRegistry(t), &rcLog{}
	reg.publishBody = `{"name":"tools"}`
	if err := rcClient(t, reg, rcEdKey(t), log).PublishSections(context.Background(), gitSection); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), `level=WARN msg="ecosystem resource name differs" configured=mcp registry=another_name`) ||
		strings.Contains(log.String(), "tools") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestResourceClientTakesTheTokenTypeInAnyCase(t *testing.T) {
	reg, log := newRCRegistry(t), &rcLog{}
	reg.tokenBody = `{"access_token":"T","token_type":"bearer"}`
	if err := rcClient(t, reg, rcEdKey(t), log).PublishSections(context.Background(), gitSection); err != nil {
		t.Fatal(err)
	}
}

func TestResourceClientPublicJWK(t *testing.T) {
	key := rcEdKey(t)
	jwk, kid, err := infra.PublicJWK(key)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`{"crv":"Ed25519","kty":"OKP","x":%q}`, b64(key.Public().(ed25519.PublicKey))) //nolint:forcetypeassert // an ed25519 key
	if string(jwk) != want || kid != thumbprint(want) {
		t.Fatalf("jwk=%s kid=%s", jwk, kid)
	}
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := infra.PublicJWK(p384); err == nil {
		t.Fatal("a P-384 key was accepted")
	}
}

func TestPublishSectionsDeclaresContract2WhenOnBehalf(t *testing.T) {
	reg, log := newRCRegistry(t), &rcLog{}
	p := infra.NewResourcePublisher(infra.ResourcePublisherConfig{OnBehalf: true, Logger: slog.New(slog.NewTextHandler(log, nil))})
	err := p.PublishSections(context.Background(), app.ResourceCredentials{
		ID: rcResource, Name: "mcp", Issuer: rcIssuer, Key: infra.NewResourceKey(rcEdKey(t)),
		Endpoints: domain.RegistryEndpoints{Issuer: rcIssuer, Token: reg.URL + "/oauth/token", Sections: reg.URL + "/api/v1/resource/sections"},
	}, gitSection)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"contract":2,"sections":[{"name":"git","title":"Git"}]}`; len(reg.documents) != 1 || reg.documents[0] != want {
		t.Fatalf("PUT: %v, want %s", reg.documents, want)
	}
}

func TestPublishSectionsOmitsContractByDefault(t *testing.T) {
	reg, log := newRCRegistry(t), &rcLog{}
	if err := rcClient(t, reg, rcEdKey(t), log).PublishSections(context.Background(), gitSection); err != nil {
		t.Fatal(err)
	}
	if want := `{"sections":[{"name":"git","title":"Git"}]}`; len(reg.documents) != 1 || reg.documents[0] != want {
		t.Fatalf("PUT: %v, want %s", reg.documents, want)
	}
}
