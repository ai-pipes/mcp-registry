package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// failingUsers is a user repository whose List fails with a text that quotes secrets.
type failingUsers struct {
	idapp.UserRepository
	called int
}

const leakyError = "secret-db-detail #link=ll_abc"

func (f *failingUsers) List(context.Context) ([]domain.User, error) {
	f.called++
	return nil, errors.New(leakyError)
}

func records(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		out = append(out, r)
	}
	return out
}

// v1.0.1:apps/server/src/platform/bootstrap.ts: a failure is one error record with a fixed message and the neutral error fields;
// the text of the error (it may quote values) and any code never reach the log.
func TestFirstStartFailureIsOneErrorRecordWithoutTheErrorText(t *testing.T) {
	var buf bytes.Buffer
	users := &failingUsers{}
	w := identityWiring{
		rt:   Runtime{Config: config.Config{PublicURL: "http://localhost:3000"}, Logger: logging.New("info", &buf)},
		deps: idapp.Deps{Users: users},
	}
	w.firstStart(context.Background())

	recs := records(t, &buf)
	if len(recs) != 1 || recs[0]["msg"] != "first start: could not issue the sign-in link" || recs[0]["level"] != float64(50) {
		t.Fatalf("records: %v", recs)
	}
	if _, ok := recs[0]["err"]; !ok {
		t.Errorf("no err field: %v", recs[0])
	}
	if strings.Contains(buf.String(), "secret-db-detail") || strings.Contains(buf.String(), "ll_") || strings.Contains(buf.String(), "#link=") {
		t.Errorf("the record quotes the error text: %s", buf.String())
	}
}

// localAdminUsers answers FindBySub for local-admin only; the other calls are not expected.
type localAdminUsers struct {
	idapp.UserRepository
	user *domain.User
	err  error
}

func (u localAdminUsers) FindBySub(_ context.Context, sub string) (*domain.User, error) {
	if sub != idapp.LocalAdminSub {
		return nil, nil
	}
	return u.user, u.err
}

const localAdminWarning = "local-admin is enabled while OIDC is configured: disable it once an OIDC admin can sign in"

func oidcWiring(buf *bytes.Buffer, users idapp.UserRepository) identityWiring {
	cfg := config.Config{PublicURL: "http://localhost:3000", OIDC: &config.OIDCClient{Issuer: "https://idp.example"}}
	return identityWiring{rt: Runtime{Config: cfg, Logger: logging.New("info", buf)}, deps: idapp.Deps{Users: users}}
}

// With OIDC configured nobody is created and no link is printed; an enabled local-admin gets
// exactly one warning.
func TestFirstStartWithOIDCWarnsWhileLocalAdminIsEnabled(t *testing.T) {
	var buf bytes.Buffer
	w := oidcWiring(&buf, localAdminUsers{user: &domain.User{OIDCSub: idapp.LocalAdminSub}})
	w.firstStart(context.Background())
	recs := records(t, &buf)
	if len(recs) != 1 || recs[0]["msg"] != localAdminWarning || recs[0]["level"] != float64(40) {
		t.Fatalf("records: %v", recs)
	}
}

func TestFirstStartWithOIDCIsSilentWithoutAnEnabledLocalAdmin(t *testing.T) {
	for name, user := range map[string]*domain.User{
		"absent":   nil,
		"disabled": {OIDCSub: idapp.LocalAdminSub, Disabled: true},
	} {
		var buf bytes.Buffer
		w := oidcWiring(&buf, localAdminUsers{user: user})
		w.firstStart(context.Background())
		if buf.Len() != 0 {
			t.Errorf("%s: log %q", name, buf.String())
		}
	}
}

func TestFirstStartWithOIDCStoreFailureIsOneErrorRecordWithoutTheText(t *testing.T) {
	var buf bytes.Buffer
	w := oidcWiring(&buf, localAdminUsers{err: errors.New(leakyError)})
	w.firstStart(context.Background())
	recs := records(t, &buf)
	if len(recs) != 1 || recs[0]["level"] != float64(50) || strings.Contains(buf.String(), "secret-db-detail") {
		t.Fatalf("records: %s", buf.String())
	}
}

// v1.0.1:apps/server/src/platform/container.ts unconfiguredOidc: a plain error, not the identity module's idp_unavailable.
func TestUnconfiguredOIDCFailsWithAPlainError(t *testing.T) {
	p := unconfiguredOIDC{}
	_, err := p.AuthorizationURL(context.Background(), idapp.OIDCAuthorizationInput{})
	if err == nil || err.Error() != "OIDC provider is not configured" {
		t.Fatalf("AuthorizationURL: %v", err)
	}
	_, err = p.Exchange(context.Background(), idapp.OIDCExchangeInput{})
	if err == nil || err.Error() != "OIDC provider is not configured" {
		t.Fatalf("Exchange: %v", err)
	}
	if _, ok := domain.AsError(err); ok {
		t.Errorf("a domain error: %v", err)
	}
	if _, ok := kernel.AsDomainError(err); ok {
		t.Errorf("a kernel domain error: %v", err)
	}
}

// new URL(path, publicUrl).toString(): the path replaces any path of PUBLIC_URL; the host is
// lower-cased and converted to ASCII (punycode), a default port (read as a number) is dropped.
// Every expectation is the output of Node 22.21: new URL(path, base).toString().
func TestResolveURLMatchesTheURLConstructor(t *testing.T) {
	const cb = "/api/auth/callback"
	for _, tc := range []struct{ base, path, want string }{
		{"http://localhost:3000", cb, "http://localhost:3000/api/auth/callback"},
		{"http://localhost:3000/", "/mcp", "http://localhost:3000/mcp"},
		{"https://gw.example.com/registry/", "/mcp", "https://gw.example.com/mcp"},
		{"https://GW.Example.com:443/a/b?x=1#f", "/mcp", "https://gw.example.com/mcp"},
		{"http://gw.example.com:80", "/mcp", "http://gw.example.com/mcp"},
		{"http://gw.example.com:8080", "/mcp", "http://gw.example.com:8080/mcp"},
		{"https://gw.example.com:80", "/mcp", "https://gw.example.com:80/mcp"},
		{"http://[::1]:3000/x", "/mcp", "http://[::1]:3000/mcp"},
		{"https://gw.example.com:0443/x", cb, "https://gw.example.com/api/auth/callback"},
		{"http://gw.example.com:00080", cb, "http://gw.example.com/api/auth/callback"},
		{"http://gw.example.com:008080", cb, "http://gw.example.com:8080/api/auth/callback"},
		{"https://Bücher.example:443", cb, "https://xn--bcher-kva.example/api/auth/callback"},
		{"http://münchen.de:8080/a?b#c", cb, "http://xn--mnchen-3ya.de:8080/api/auth/callback"},
		{"http://[::1]:80", cb, "http://[::1]/api/auth/callback"},
		{"https://EXAMPLE.com.", cb, "https://example.com./api/auth/callback"},
		{"http://user:pw@host:80/p", cb, "http://user:pw@host/api/auth/callback"},
		{"https://xn--bcher-kva.example", cb, "https://xn--bcher-kva.example/api/auth/callback"},
	} {
		if got := resolveURL(tc.base, tc.path); got != tc.want {
			t.Errorf("resolveURL(%q, %q) = %q, want %q", tc.base, tc.path, got, tc.want)
		}
	}
}

// The rotation warning names the command as it is invoked in this image (plan decision: not the
// 1.x invocation).
func TestKeyRotationWarningNamesTheCommandOfThisImage(t *testing.T) {
	const want = "SECRETS_KEY_OLD is set: key rotation in progress. Run `mcp-registry rotate-secrets-key`, then remove SECRETS_KEY_OLD and restart"
	if msgKeyOldSet != want {
		t.Fatalf("%q", msgKeyOldSet)
	}
}

// The use cases get API_TOKEN_MAX_DAYS and the tokens page that refusals name.
func TestIdentityWiringPassesTheTokenSettings(t *testing.T) {
	rt := Runtime{Config: config.Config{PublicURL: "https://gw.example.com/base/", APITokenMaxDays: 30}, Logger: logging.New("info", &bytes.Buffer{})}
	w := identityWiringOver(rt, idinfra.NewPg(nil, kernel.FixedClock{}), unconfiguredOIDC{})
	if w.deps.TokenMaxDays != 30 || w.deps.TokensURL != "https://gw.example.com/tokens" {
		t.Fatalf("TokenMaxDays %d, TokensURL %q", w.deps.TokenMaxDays, w.deps.TokensURL)
	}
}

// The provider gets the redirect URI, scopes and groups claim of the configuration.
func TestOIDCConfigComesFromTheConfiguration(t *testing.T) {
	cfg := config.Config{
		PublicURL:  "https://gw.example.com:443/base/",
		OIDC:       &config.OIDCClient{Issuer: "https://idp.example", ClientID: "cid", ClientSecret: config.NewSecret("csecret")},
		OIDCScopes: "openid profile roles", OIDCGroupsClaim: "roles",
	}
	got := oidcConfigFor(cfg, nil)
	if got.Issuer != "https://idp.example" || got.ClientID != "cid" || got.ClientSecret.Reveal() != "csecret" ||
		got.RedirectURI != "https://gw.example.com/api/auth/callback" || got.Scopes != "openid profile roles" || got.GroupsClaim != "roles" {
		t.Errorf("%+v", got)
	}
}

// OIDC_MAX_LOGIN_AGE_DAYS counts only with OIDC configured; without it the server starts and one
// warning says the setting is ignored (the sign-in link record that follows is not this test's).
func TestMaxLoginAgeIsOffWithoutOIDCAndWarnsOnce(t *testing.T) {
	cfg := config.Config{PublicURL: "http://localhost:3000", OIDCMaxLoginAgeDays: 7}
	if got := maxLoginAge(cfg); got != 0 {
		t.Fatalf("maxLoginAge without OIDC = %v", got)
	}
	var buf bytes.Buffer
	w := identityWiring{rt: Runtime{Config: cfg, Logger: logging.New("info", &buf)}, deps: idapp.Deps{Users: &failingUsers{}}}
	w.firstStart(context.Background())
	n := 0
	for _, r := range records(t, &buf) {
		if r["msg"] == msgMaxLoginAgeIgnored {
			n++
			if r["level"] != float64(40) {
				t.Errorf("level = %v, want warn", r["level"])
			}
		}
	}
	if n != 1 {
		t.Fatalf("warnings = %d, want 1; log: %s", n, buf.String())
	}
}

func TestMaxLoginAgeWithOIDCIsInDaysAndSilent(t *testing.T) {
	var buf bytes.Buffer
	w := oidcWiring(&buf, localAdminUsers{})
	w.rt.Config.OIDCMaxLoginAgeDays = 3
	if got := maxLoginAge(w.rt.Config); got != 72*time.Hour {
		t.Fatalf("maxLoginAge = %v", got)
	}
	w.firstStart(context.Background())
	if strings.Contains(buf.String(), msgMaxLoginAgeIgnored) {
		t.Fatalf("warned with OIDC configured: %s", buf.String())
	}
	if got := maxLoginAge(config.Config{OIDC: w.rt.Config.OIDC}); got != 0 {
		t.Fatalf("not set = %v", got)
	}
}

// The variables and a link at once stop the start; the variables alone are stored as the env row.
func TestBeforeServingCheckStoresEnv(t *testing.T) {
	const conflict = "CALL_TOKEN_ISSUER is set but the gateway is linked to an agents registry: " +
		"unset CALL_TOKEN_* or run mcp-registry ecosystem unlink"
	trust := &config.CallTokenTrust{
		Issuer: "https://reg.example", Audience: "urn:uuid:0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01",
		JWKSURL: "https://reg.example/jwks", ResourceName: "mcp", RegistryURL: "https://reg.internal",
	}
	check := func(links *memEcosystemLinks, t2 *config.CallTokenTrust) error {
		rt := Runtime{Config: config.Config{PublicURL: wiringOrigin, CallTokens: t2}, Clock: kernel.SystemClock{}}
		m := identityWiringOver(rt, idinfra.Adapters{EcosystemLinks: links}, rejectingOIDC{}).module()
		if m.BeforeServingCheck == nil {
			t.Fatal("no BeforeServingCheck")
		}
		return m.BeforeServingCheck(context.Background())
	}

	links := &memEcosystemLinks{}
	if err := check(links, trust); err != nil {
		t.Fatal(err)
	}
	if len(links.synced) != 1 || links.synced[0].Source != idapp.EcosystemSourceEnv ||
		links.synced[0].Issuer != trust.Issuer || links.synced[0].ResourceID != "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01" ||
		links.synced[0].Endpoints.Events != "https://reg.internal/api/v1/resource/events" || links.synced[0].KeySealed.IsSet() {
		t.Fatalf("synced = %+v", links.synced)
	}
	if err := check(&memEcosystemLinks{conflict: true}, trust); err == nil || err.Error() != conflict {
		t.Fatalf("err = %v, want %q", err, conflict)
	}
	boom := errors.New("boom")
	if err := check(&memEcosystemLinks{err: boom}, trust); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	off := &memEcosystemLinks{conflict: true}
	if err := check(off, nil); err != nil || len(off.synced) != 0 {
		t.Fatalf("without the variables: %v, synced %v", err, off.synced)
	}
}
