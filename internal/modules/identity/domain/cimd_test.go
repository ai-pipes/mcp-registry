package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const cimdURL = "https://app.example.com/oauth/client.json"

// cimdDoc is a valid document for cimdURL with the given fields replaced (a nil value drops the key).
func cimdDoc(over map[string]string) []byte {
	fields := map[string]string{
		"client_id":     `"` + cimdURL + `"`,
		"client_name":   `"Example Client"`,
		"redirect_uris": `["http://localhost:4711/cb","https://app.example.com/cb"]`,
	}
	for k, v := range over {
		if v == "" {
			delete(fields, k)
			continue
		}
		fields[k] = v
	}
	parts := make([]string, 0, len(fields))
	for k, v := range fields {
		parts = append(parts, `"`+k+`":`+v)
	}
	return []byte("{" + strings.Join(parts, ",") + "}")
}

func TestClassifyClientID(t *testing.T) {
	for raw, want := range map[string]domain.ClientIDKind{
		"0b5f3c7e-2a64-4f7e-9a1d-3c2b1a0f9e8d":                 domain.ClientIDRegistered,
		"0B5F3C7E-2A64-4F7E-9A1D-3C2B1A0F9E8D":                 domain.ClientIDRegistered, // as today: Postgres reads it
		cimdURL:                                                domain.ClientIDMetadataURL,
		"https://app.example.com/c.json?x=1":                   domain.ClientIDMetadataURL,
		"https://app.example.com:8443/a":                       domain.ClientIDMetadataURL,
		"https://app.example.com/":                             domain.ClientIDMetadataURL,
		"http://app.example.com/c.json":                        domain.ClientIDUnknown,
		"https://app.example.com":                              domain.ClientIDUnknown,
		"https://app.example.com/a#f":                          domain.ClientIDUnknown,
		"https://app.example.com/a#":                           domain.ClientIDUnknown,
		"https://u:p@app.example.com/a":                        domain.ClientIDUnknown,
		"https://u@app.example.com/a":                          domain.ClientIDUnknown,
		"https://app.example.com/a/../b":                       domain.ClientIDUnknown,
		"https://app.example.com/./a":                          domain.ClientIDUnknown,
		"https://app.example.com/a/..":                         domain.ClientIDUnknown,
		"https://app.example.com/%2e%2e/a":                     domain.ClientIDUnknown,
		"https://app.example.com/%2E/a":                        domain.ClientIDUnknown,
		"https:///a":                                           domain.ClientIDUnknown,
		"https://app.example.com/%zz":                          domain.ClientIDUnknown,
		"https://app.example.com/" + strings.Repeat("a", 1977): domain.ClientIDUnknown, // 2001 bytes
		"":             domain.ClientIDUnknown,
		"not-a-client": domain.ClientIDUnknown,
	} {
		if got := domain.ClassifyClientID(raw); got != want {
			t.Errorf("ClassifyClientID(%q) = %v, want %v", raw, got, want)
		}
	}
	exact := "https://app.example.com/" + strings.Repeat("a", 1976) // exactly 2000 bytes
	if len(exact) != 2000 || domain.ClassifyClientID(exact) != domain.ClientIDMetadataURL {
		t.Errorf("a 2000-byte URL must be a metadata URL (len %d)", len(exact))
	}
}

// A host that is not ASCII could imitate another one on the consent page (a Cyrillic "а" in
// "аpple.com") while net/http fetches its punycode name: such a client_id is not a metadata URL.
// The punycode spelling is allowed and shown as written.
func TestAMetadataURLHostMustBeASCII(t *testing.T) {
	for _, raw := range []string{
		"https://\u0430pple.com/x",
		"https://%D0%B0pple.com/x",
		"https://app.\u00e9xample.com/c.json",
		"https://app.example.com\uff0e/x",
	} {
		if got := domain.ClassifyClientID(raw); got != domain.ClientIDUnknown {
			t.Errorf("ClassifyClientID(%q) = %v, want unknown", raw, got)
		}
		if got := domain.MetadataClientHost(raw); got != "" {
			t.Errorf("MetadataClientHost(%q) = %q, want none", raw, got)
		}
	}
	puny := "https://xn--pple-43d.com/x"
	if got := domain.ClassifyClientID(puny); got != domain.ClientIDMetadataURL {
		t.Errorf("ClassifyClientID(%q) = %v, want metadata URL", puny, got)
	}
	if got := domain.MetadataClientHost(puny); got != "xn--pple-43d.com" {
		t.Errorf("punycode host = %q", got)
	}
}

func TestMetadataClientHost(t *testing.T) {
	if got := domain.MetadataClientHost("https://App.example.com:8443/c.json"); got != "App.example.com:8443" {
		t.Errorf("host = %q", got)
	}
	if got := domain.MetadataClientHost("0b5f3c7e-2a64-4f7e-9a1d-3c2b1a0f9e8d"); got != "" {
		t.Errorf("uuid host = %q", got)
	}
}

func TestNewClientMetadataAcceptsAValidDocument(t *testing.T) {
	reg, err := domain.NewClientMetadata(cimdURL, cimdDoc(map[string]string{
		"client_uri":                 `"https://app.example.com"`,
		"logo_uri":                   `"http://anything"`,
		"token_endpoint_auth_method": `"none"`,
		"grant_types":                `["authorization_code","refresh_token"]`,
		"response_types":             `["code"]`,
		"unknown":                    `{"x":1}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if reg.Name != "Example Client" || len(reg.RedirectURIs) != 2 || reg.ClientURI != "https://app.example.com" || reg.ApplicationType != "native" {
		t.Errorf("reg = %+v", reg)
	}
}

func refusedAsInvalidClient(t *testing.T, what string, body []byte) {
	t.Helper()
	_, err := domain.NewClientMetadata(cimdURL, body)
	if codeOf(err) != domain.CodeInvalidClient {
		t.Errorf("%s: err = %v, want invalid_client", what, err)
		return
	}
	if e, _ := domain.AsError(err); !strings.HasPrefix(e.Message, "client metadata document: ") {
		t.Errorf("%s: message %q", what, e.Message)
	}
}

func TestNewClientMetadataComparesClientIDByteForByte(t *testing.T) {
	for _, id := range []string{
		"https://App.example.com/oauth/client.json", "https://app.example.com/oauth/client.json/",
		"https://app.example.com/oauth/%63lient.json", "https://app.example.com:443/oauth/client.json", "",
	} {
		refusedAsInvalidClient(t, "client_id "+id, cimdDoc(map[string]string{"client_id": `"` + id + `"`}))
	}
	refusedAsInvalidClient(t, "no client_id", cimdDoc(map[string]string{"client_id": ""}))
	refusedAsInvalidClient(t, "client_id a number", cimdDoc(map[string]string{"client_id": `1`}))
}

func TestNewClientMetadataRedirectRules(t *testing.T) {
	for _, ok := range []string{
		`["http://localhost:1/cb"]`, `["http://127.0.0.1:65000/cb"]`, `["http://[::1]/cb"]`,
		`["https://APP.example.com/cb"]`, `["https://app.example.com:443/cb"]`,
	} {
		if _, err := domain.NewClientMetadata(cimdURL, cimdDoc(map[string]string{"redirect_uris": ok})); err != nil {
			t.Errorf("redirect_uris %s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		`["https://app.example.com:8443/cb"]`, `["https://other.example.com/cb"]`, `["http://app.example.com/cb"]`,
		`["https://app.example.com/cb#f"]`, `["myapp:/cb"]`, `[]`, `"https://app.example.com/cb"`, `[1]`,
		// A loopback redirect is http only, as at registration: https on a loopback host is refused.
		`["https://localhost:4711/cb"]`, `["https://127.0.0.1/cb"]`, `["https://[::1]:9/cb"]`,
		`["https://app.example.com/1","https://app.example.com/2","https://app.example.com/3","https://app.example.com/4","https://app.example.com/5","https://app.example.com/6","https://app.example.com/7","https://app.example.com/8","https://app.example.com/9","https://app.example.com/10","https://app.example.com/11"]`,
	} {
		refusedAsInvalidClient(t, "redirect_uris "+bad, cimdDoc(map[string]string{"redirect_uris": bad}))
	}
	refusedAsInvalidClient(t, "no redirect_uris", cimdDoc(map[string]string{"redirect_uris": ""}))
	// A client_id on a non-default port: its callbacks use that port.
	id := "https://app.example.com:8443/c.json"
	body := []byte(`{"client_id":"` + id + `","client_name":"X","redirect_uris":["https://app.example.com:8443/cb"]}`)
	if _, err := domain.NewClientMetadata(id, body); err != nil {
		t.Errorf("same non-default port: %v", err)
	}
	body = []byte(`{"client_id":"` + id + `","client_name":"X","redirect_uris":["https://app.example.com/cb"]}`)
	if _, err := domain.NewClientMetadata(id, body); codeOf(err) != domain.CodeInvalidClient {
		t.Errorf("default port for a client_id on 8443: %v", err)
	}
}

func TestNewClientMetadataMethods(t *testing.T) {
	for key, bad := range map[string]string{
		"token_endpoint_auth_method": `"client_secret_basic"`,
		"grant_types":                `["implicit"]`,
		"response_types":             `["code","token"]`,
		"client_secret":              `"s"`,
		"client_secret_expires_at":   `0`,
		"client_uri":                 `"http://app.example.com"`,
	} {
		refusedAsInvalidClient(t, key, cimdDoc(map[string]string{key: bad}))
	}
	refusedAsInvalidClient(t, "response_types empty", cimdDoc(map[string]string{"response_types": `[]`}))
	refusedAsInvalidClient(t, "auth method a number", cimdDoc(map[string]string{"token_endpoint_auth_method": `1`}))
}

func TestNewClientMetadataName(t *testing.T) {
	refusedAsInvalidClient(t, "no name", cimdDoc(map[string]string{"client_name": ""}))
	refusedAsInvalidClient(t, "blank name", cimdDoc(map[string]string{"client_name": `"  "`}))
	refusedAsInvalidClient(t, "101 characters", cimdDoc(map[string]string{"client_name": `"` + strings.Repeat("é", 101) + `"`}))
	refusedAsInvalidClient(t, "name a list", cimdDoc(map[string]string{"client_name": `["x"]`}))
	reg, err := domain.NewClientMetadata(cimdURL, cimdDoc(map[string]string{"client_name": `" Spaced "`}))
	if err != nil || reg.Name != "Spaced" {
		t.Errorf("trimmed name: %+v %v", reg, err)
	}
}

func TestNewClientMetadataNotAnObject(t *testing.T) {
	for _, body := range []string{`[]`, `"x"`, `{`, ``, `null`, `{"client_id":"` + cimdURL + `"} x`} {
		refusedAsInvalidClient(t, "body "+body, []byte(body))
	}
}

func TestMetadataMaxAge(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"max-age=60":                   5 * time.Minute,
		"max-age=7200":                 2 * time.Hour,
		"max-age=999999":               24 * time.Hour,
		"MAX-AGE=600, public":          10 * time.Minute,
		"public, max-age=600":          10 * time.Minute,
		"no-store":                     5 * time.Minute,
		"no-cache":                     5 * time.Minute,
		"No-Store, max-age=3600":       5 * time.Minute, // no-store wins: the floor
		"":                             time.Hour,
		"max-age=abc":                  time.Hour,
		"max-age=-5":                   time.Hour,
		"max-age=99999999999999999999": 24 * time.Hour,
		"max-age=\"600\"":              10 * time.Minute,
	} {
		if got := domain.MetadataMaxAge(header); got != want {
			t.Errorf("MetadataMaxAge(%q) = %v, want %v", header, got, want)
		}
	}
}

func TestMetadataFreshAndUsable(t *testing.T) {
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	if !domain.MetadataFresh(at, time.Hour, at.Add(time.Hour-time.Nanosecond)) || domain.MetadataFresh(at, time.Hour, at.Add(time.Hour)) {
		t.Error("fresh boundary")
	}
	if !domain.MetadataUsable(at, at.Add(24*time.Hour-time.Nanosecond)) || domain.MetadataUsable(at, at.Add(24*time.Hour)) {
		t.Error("usable boundary")
	}
}

func TestIsLoopbackRedirect(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://localhost:4711/cb": true, "http://127.0.0.1/cb": true, "http://[::1]:9/cb": true,
		"https://localhost/cb": false, "https://app.example.com/cb": false, "nonsense": false,
	} {
		if got := domain.IsLoopbackRedirect(raw); got != want {
			t.Errorf("IsLoopbackRedirect(%q) = %v", raw, got)
		}
	}
}
