package config_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func b64(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

type env map[string]string

func (e env) with(pairs ...string) env {
	out := env{}
	for k, v := range e {
		out[k] = v
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = pairs[i+1]
	}
	return out
}

func (e env) without(names ...string) env {
	out := env{}
	for k, v := range e {
		if !slices.Contains(names, k) {
			out[k] = v
		}
	}
	return out
}

func files(m map[string]string) func(string) (string, error) {
	return func(p string) (string, error) {
		if s, ok := m[p]; ok {
			return s, nil
		}
		return "", fmt.Errorf("ENOENT %s", p)
	}
}

func noFiles(string) (string, error) { return "", errors.New("must not read") }

func baseEnv(t *testing.T) env {
	return env{
		"DATABASE_URL":       "postgres://u@h/db",
		"PUBLIC_URL":         "http://localhost:3000",
		"SECRETS_KEY":        b64(t, 32),
		"OIDC_ISSUER":        "https://id.example.com",
		"OIDC_CLIENT_ID":     "mcp-gateway",
		"OIDC_CLIENT_SECRET": "client-secret",
	}
}

func issueOf(err error) []config.Issue {
	var ce *config.Error
	if errors.As(err, &ce) {
		return ce.Issues
	}
	return nil
}

func TestLoadDefaults(t *testing.T) {
	e := baseEnv(t)
	c, err := config.Load(e, noFiles)
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 3000 || c.TrustProxy || c.TrustProxyHops != 1 || !c.CookieSecure || c.Embedder != "local" ||
		c.ModelDir != "/app/models" || c.LogLevel != "info" || len(c.AllowedHosts) != 0 ||
		c.SearchMinSimilarity != 0.83 || c.SearchSkillsMinSimilarity != 0.80 || c.SyncIntervalHours != 6 || c.CallLogRetentionDays != 90 ||
		c.UpstreamMaxResponseBytes != 20*1024*1024 || c.MCPMaxBodyBytes != 10*1024*1024 ||
		c.OIDCLoginGroup != "mcp-users" || c.OIDCAdminGroup != "mcp-admins" ||
		c.OIDCScopes != "openid profile email groups" || c.OIDCGroupsClaim != "groups" || c.ArtifactContentChecks != "warn" || c.SyncMaxTools != 2000 {
		t.Fatalf("defaults: %+v", c)
	}
	if c.OIDC == nil || c.OIDC.Issuer != "https://id.example.com" || c.OIDC.ClientID != "mcp-gateway" || c.OIDC.ClientSecret.Reveal() != "client-secret" {
		t.Fatalf("oidc: %+v", c.OIDC)
	}
	if base64.StdEncoding.EncodeToString(c.SecretsKey.Reveal()) != e["SECRETS_KEY"] || c.SecretsKeyOld.IsSet() || c.DatabasePassword.IsSet() {
		t.Fatal("keys or password")
	}
}

func TestLoadMinimalWithoutOIDC(t *testing.T) {
	e := baseEnv(t).without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET")
	c, err := config.Load(e, noFiles)
	if err != nil {
		t.Fatal(err)
	}
	if c.OIDC != nil || c.OIDCLoginGroup != "mcp-users" || c.OIDCAdminGroup != "mcp-admins" {
		t.Fatalf("%+v", c)
	}
	// An empty value is unset, for the three OIDC variables too.
	c, err = config.Load(baseEnv(t).with("OIDC_ISSUER", "", "OIDC_CLIENT_ID", "", "OIDC_CLIENT_SECRET", ""), noFiles)
	if err != nil || c.OIDC != nil {
		t.Fatalf("empty OIDC: %v %+v", err, c.OIDC)
	}
}

func TestLoadOverrides(t *testing.T) {
	e := baseEnv(t).with(
		"PORT", "8080", "ALLOWED_HOSTS", "a.com, b.com,", "TRUST_PROXY", "true", "TRUST_PROXY_HOPS", "2",
		"COOKIE_SECURE", "false", "SEARCH_MIN_SIMILARITY", "0.5", "SEARCH_SKILLS_MIN_SIMILARITY", "0.7", "OIDC_LOGIN_GROUP", "staff",
		"OIDC_ADMIN_GROUP", "owners", "OIDC_SCOPES", "openid, profile  roles openid",
		"OIDC_GROUPS_CLAIM", "urn:zitadel:iam:org:project:roles", "SYNC_INTERVAL_HOURS", "12",
		"CALL_LOG_RETENTION_DAYS", "30", "UPSTREAM_MAX_RESPONSE_BYTES", "1048576", "MCP_MAX_BODY_BYTES", "2097152",
		"EMBEDDER", "openai-compatible", "EMBEDDER_URL", "http://e/v1", "EMBEDDER_MODEL", "m", "LOG_LEVEL", "debug",
		"MODEL_DIR", "/m",
	)
	c, err := config.Load(e, noFiles)
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || !slices.Equal(c.AllowedHosts, []string{"a.com", "b.com"}) || !c.TrustProxy || c.TrustProxyHops != 2 ||
		c.CookieSecure || c.SearchMinSimilarity != 0.5 || c.SearchSkillsMinSimilarity != 0.7 || c.OIDCLoginGroup != "staff" || c.OIDCAdminGroup != "owners" ||
		c.OIDCScopes != "openid profile roles" || c.OIDCGroupsClaim != "urn:zitadel:iam:org:project:roles" ||
		c.SyncIntervalHours != 12 || c.CallLogRetentionDays != 30 || c.UpstreamMaxResponseBytes != 1048576 ||
		c.MCPMaxBodyBytes != 2097152 || c.Embedder != "openai-compatible" || c.EmbedderURL != "http://e/v1" ||
		c.EmbedderModel != "m" || c.LogLevel != "debug" || c.ModelDir != "/m" {
		t.Fatalf("%+v", c)
	}
	if _, err := config.Load(baseEnv(t).with("SYNC_INTERVAL_HOURS", "8760"), noFiles); err != nil {
		t.Fatal(err)
	}
}

func TestLoadEmptyMeansUnset(t *testing.T) {
	c, err := config.Load(baseEnv(t).with(
		"EMBEDDER_URL", "", "EMBEDDER_MODEL", "", "ALLOWED_HOSTS", "", "TRUST_PROXY", "", "PORT", "",
		"OIDC_LOGIN_GROUP", "", "SYNC_INTERVAL_HOURS", "", "OIDC_SCOPES", "",
		"SECRETS_KEY_FILE", "", "PGPASSWORD_FILE", "", "SECRETS_KEY_OLD", "", "PGPASSWORD", "",
	), noFiles)
	if err != nil {
		t.Fatal(err)
	}
	if c.EmbedderURL != "" || c.EmbedderModel != "" || c.TrustProxy || c.Port != 3000 || c.OIDCLoginGroup != "mcp-users" ||
		c.SyncIntervalHours != 6 || c.OIDCScopes != "openid profile email groups" || c.DatabasePassword.IsSet() || c.SecretsKeyOld.IsSet() {
		t.Fatalf("%+v", c)
	}
}

// DATABASE_MIGRATION_URL and EXPECT_EDITION change nothing until they are set.
func TestLoadMigrationURLAndExpectedEdition(t *testing.T) {
	c, err := config.Load(baseEnv(t).with("DATABASE_MIGRATION_URL", "", "EXPECT_EDITION", ""), noFiles)
	if err != nil || c.DatabaseMigrationURL.IsSet() || c.ExpectEdition != "" {
		t.Fatalf("unset: %v %q %v", c.DatabaseMigrationURL.IsSet(), c.ExpectEdition, err)
	}
	c, err = config.Load(baseEnv(t).with("DATABASE_MIGRATION_URL", "postgres://u@direct/db", "EXPECT_EDITION", "ee"), noFiles)
	if err != nil || c.DatabaseMigrationURL.Reveal() != "postgres://u@direct/db" || c.ExpectEdition != "ee" {
		t.Fatalf("set: %q %v", c.ExpectEdition, err)
	}
}

func TestLoadFiles(t *testing.T) {
	key := b64(t, 32)
	noKey := baseEnv(t).without("SECRETS_KEY")
	c, err := config.Load(noKey.with("SECRETS_KEY_FILE", "/k"), files(map[string]string{"/k": key + "\n"}))
	if err != nil || base64.StdEncoding.EncodeToString(c.SecretsKey.Reveal()) != key {
		t.Fatalf("key from file: %v", err)
	}
	c, err = config.Load(baseEnv(t).with("PGPASSWORD_FILE", "/p"), files(map[string]string{"/p": "pw\n"}))
	if err != nil || c.DatabasePassword.Reveal() != "pw" {
		t.Fatalf("password from file: %v", err)
	}
	old := b64(t, 32)
	c, err = config.Load(baseEnv(t).with("SECRETS_KEY_OLD_FILE", "/o"), files(map[string]string{"/o": old + "\n"}))
	if err != nil || base64.StdEncoding.EncodeToString(c.SecretsKeyOld.Reveal()) != old {
		t.Fatalf("old key from file: %v", err)
	}
	// PGPASSWORD alone is the client's business: Config does not carry it.
	c, err = config.Load(baseEnv(t).with("PGPASSWORD", "x"), noFiles)
	if err != nil || c.DatabasePassword.IsSet() {
		t.Fatalf("PGPASSWORD alone: %v", err)
	}
}

// refusal is one rejected configuration: the variables that must be named with a reason, paths that
// must appear, and values that must not.
type refusal struct {
	name   string
	env    func(e env) env
	files  map[string]string
	vars   []string
	paths  []string
	values []string
}

func TestLoadRefused(t *testing.T) {
	key := b64(t, 32)
	short := b64(t, 16)
	long := b64(t, 33)
	other := b64(t, 32)
	// 32 zero bytes are 43 'A's and "="; a last character other than 'A' sets padding bits.
	trailingBits := strings.Repeat("A", 42) + "B="
	for _, s := range []string{trailingBits, key[:20] + "\n" + key[20:]} {
		if b, err := base64.StdEncoding.DecodeString(s); err != nil || len(b) != 32 {
			t.Fatalf("test bug: Go's decoder must accept %q (%d bytes, %v)", s, len(b), err)
		}
	}
	idp := "https://id.example.com"
	set := func(pairs ...string) func(env) env { return func(e env) env { return e.with(pairs...) } }
	noKey := func(pairs ...string) func(env) env {
		return func(e env) env { return e.without("SECRETS_KEY").with(pairs...) }
	}
	noOIDC := func(pairs ...string) func(env) env {
		return func(e env) env {
			return e.without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET").with(pairs...)
		}
	}
	cases := []refusal{
		{name: "OIDC_ISSUER alone", env: noOIDC("OIDC_ISSUER", idp), vars: []string{"OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET"}},
		{name: "OIDC_ISSUER missing", env: noOIDC("OIDC_CLIENT_ID", "cid", "OIDC_CLIENT_SECRET", "ZZ-oidc-secret-1"), vars: []string{"OIDC_ISSUER"}, values: []string{"ZZ-oidc-secret-1"}},
		{name: "OIDC_CLIENT_ID missing", env: noOIDC("OIDC_ISSUER", idp, "OIDC_CLIENT_SECRET", "ZZ-oidc-secret-2"), vars: []string{"OIDC_CLIENT_ID"}, values: []string{"ZZ-oidc-secret-2"}},
		{name: "OIDC_CLIENT_SECRET missing", env: noOIDC("OIDC_ISSUER", idp, "OIDC_CLIENT_ID", "cid"), vars: []string{"OIDC_CLIENT_SECRET"}},
		{name: "one set, two empty", env: set("OIDC_CLIENT_ID", "", "OIDC_CLIENT_SECRET", ""), vars: []string{"OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET"}},
		{name: "OIDC_ISSUER empty with the others set", env: set("OIDC_ISSUER", ""), vars: []string{"OIDC_ISSUER"}},
		{name: "OIDC_ISSUER is not a URL", env: set("OIDC_ISSUER", "ZZ-not-a-url", "OIDC_CLIENT_SECRET", "ZZ-oidc-secret-3"), vars: []string{"OIDC_ISSUER"}, values: []string{"ZZ-not-a-url", "ZZ-oidc-secret-3"}},
		{name: "OIDC_SCOPES without openid, OIDC configured", env: set("OIDC_SCOPES", "profile,ZZ-scope", "OIDC_CLIENT_SECRET", "ZZ-oidc-secret-4"), vars: []string{"OIDC_SCOPES"}, values: []string{"ZZ-scope", "ZZ-oidc-secret-4"}},
		{name: "OIDC_SCOPES without openid, OIDC half set", env: noOIDC("OIDC_ISSUER", idp, "OIDC_SCOPES", "profile"), vars: []string{"OIDC_SCOPES", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET"}},

		{name: "SECRETS_KEY together with SECRETS_KEY_FILE", env: set("SECRETS_KEY", key, "SECRETS_KEY_FILE", "/k"), files: map[string]string{"/k": key}, vars: []string{"SECRETS_KEY_FILE"}, paths: []string{"/k"}, values: []string{key}},
		{name: "PGPASSWORD together with PGPASSWORD_FILE", env: set("PGPASSWORD", "ZZ-pg-secret", "PGPASSWORD_FILE", "/p"), files: map[string]string{"/p": "pw"}, vars: []string{"PGPASSWORD_FILE"}, paths: []string{"/p"}, values: []string{"ZZ-pg-secret"}},
		{name: "unreadable files", env: noKey("SECRETS_KEY_FILE", "/run/ZZ-missing/key", "PGPASSWORD_FILE", "/run/ZZ-missing/pw"), vars: []string{"SECRETS_KEY_FILE", "PGPASSWORD_FILE"}, paths: []string{"/run/ZZ-missing/key", "/run/ZZ-missing/pw"}},
		{name: "empty files", env: noKey("SECRETS_KEY_FILE", "/k", "PGPASSWORD_FILE", "/p"), files: map[string]string{"/k": "", "/p": "  \n\t\n"}, vars: []string{"SECRETS_KEY_FILE", "PGPASSWORD_FILE"}, paths: []string{"/k", "/p"}},
		{name: "a key file that holds no key", env: noKey("SECRETS_KEY_FILE", "/k"), files: map[string]string{"/k": "ZZ-key-file-content\n"}, vars: []string{"SECRETS_KEY_FILE"}, paths: []string{"/k"}, values: []string{"ZZ-key-file-content"}},
		{name: "a 16-byte key file", env: noKey("SECRETS_KEY_FILE", "/k"), files: map[string]string{"/k": short + "\n"}, vars: []string{"SECRETS_KEY_FILE"}, paths: []string{"/k"}, values: []string{short}},

		{name: "SECRETS_KEY unset", env: func(e env) env { return e.without("SECRETS_KEY") }, vars: []string{"SECRETS_KEY"}},
		{name: "SECRETS_KEY empty", env: set("SECRETS_KEY", ""), vars: []string{"SECRETS_KEY"}},
		{name: "SECRETS_KEY is not base64", env: set("SECRETS_KEY", "ZZ-not-base64!"), vars: []string{"SECRETS_KEY"}, values: []string{"ZZ-not-base64!"}},
		{name: "SECRETS_KEY is 16 bytes", env: set("SECRETS_KEY", short), vars: []string{"SECRETS_KEY"}, values: []string{short}},
		{name: "SECRETS_KEY is 33 bytes", env: set("SECRETS_KEY", long), vars: []string{"SECRETS_KEY"}, values: []string{long}},
		{name: "SECRETS_KEY is not canonical base64", env: set("SECRETS_KEY", strings.TrimRight(key, "=")), vars: []string{"SECRETS_KEY"}},
		// Go's decoder accepts both of these and yields 32 bytes; only the re-encoding check refuses them.
		{name: "SECRETS_KEY with non-zero trailing bits", env: set("SECRETS_KEY", trailingBits), vars: []string{"SECRETS_KEY"}, values: []string{trailingBits}},
		{name: "SECRETS_KEY with an embedded newline", env: set("SECRETS_KEY", key[:20]+"\n"+key[20:]), vars: []string{"SECRETS_KEY"}, values: []string{key[:20]}},
		{name: "SECRETS_KEY with an embedded carriage return", env: set("SECRETS_KEY", key[:20]+"\r\n"+key[20:]), vars: []string{"SECRETS_KEY"}, values: []string{key[:20]}},
		{name: "SECRETS_KEY_OLD with non-zero trailing bits", env: set("SECRETS_KEY_OLD", trailingBits), vars: []string{"SECRETS_KEY_OLD"}, values: []string{trailingBits}},
		{name: "SECRETS_KEY_OLD with an embedded newline", env: set("SECRETS_KEY_OLD", other[:20]+"\n"+other[20:]), vars: []string{"SECRETS_KEY_OLD"}, values: []string{other[:20]}},
		{name: "SECRETS_KEY_OLD equals SECRETS_KEY", env: set("SECRETS_KEY", key, "SECRETS_KEY_OLD", key), vars: []string{"SECRETS_KEY_OLD"}, values: []string{key}},
		{name: "SECRETS_KEY_OLD together with SECRETS_KEY_OLD_FILE", env: set("SECRETS_KEY_OLD", other, "SECRETS_KEY_OLD_FILE", "/o"), files: map[string]string{"/o": other}, vars: []string{"SECRETS_KEY_OLD_FILE"}, paths: []string{"/o"}, values: []string{other}},
		{name: "SECRETS_KEY_OLD_FILE unreadable", env: set("SECRETS_KEY_OLD_FILE", "/run/ZZ-missing/old"), vars: []string{"SECRETS_KEY_OLD_FILE"}, paths: []string{"/run/ZZ-missing/old"}},
		{name: "SECRETS_KEY_OLD_FILE empty", env: set("SECRETS_KEY_OLD_FILE", "/o"), files: map[string]string{"/o": " \n"}, vars: []string{"SECRETS_KEY_OLD_FILE"}, paths: []string{"/o"}},
		{name: "SECRETS_KEY_OLD_FILE is not a key", env: set("SECRETS_KEY_OLD_FILE", "/o"), files: map[string]string{"/o": "ZZ-old-key"}, vars: []string{"SECRETS_KEY_OLD_FILE"}, paths: []string{"/o"}, values: []string{"ZZ-old-key"}},
		{name: "SECRETS_KEY_OLD_FILE equals SECRETS_KEY", env: set("SECRETS_KEY", key, "SECRETS_KEY_OLD_FILE", "/o"), files: map[string]string{"/o": key + "\n"}, vars: []string{"SECRETS_KEY_OLD_FILE"}, paths: []string{"/o"}, values: []string{key}},
		{name: "EXPECT_EDITION is not an edition", env: set("EXPECT_EDITION", "ZZ-pro"), vars: []string{"EXPECT_EDITION"}, values: []string{"ZZ-pro"}},
		{name: "SECRETS_KEY_OLD is not a key", env: set("SECRETS_KEY_OLD", "ZZ-old-key"), vars: []string{"SECRETS_KEY_OLD"}, values: []string{"ZZ-old-key"}},

		// URLs: not a url, relative, scheme without host, and the accepted https://ok.example below.
		{name: "PUBLIC_URL is not a URL", env: set("PUBLIC_URL", "not a url"), vars: []string{"PUBLIC_URL"}, values: []string{"not a url"}},
		{name: "PUBLIC_URL is relative", env: set("PUBLIC_URL", "/relative"), vars: []string{"PUBLIC_URL"}},
		{name: "PUBLIC_URL has no host", env: set("PUBLIC_URL", "http://"), vars: []string{"PUBLIC_URL"}},
		{name: "PUBLIC_URL unset", env: func(e env) env { return e.without("PUBLIC_URL") }, vars: []string{"PUBLIC_URL"}},
		{name: "DATABASE_URL is unset", env: set("DATABASE_URL", ""), vars: []string{"DATABASE_URL"}},
		{name: "EMBEDDER is not a known one", env: set("EMBEDDER", "ZZ-embedder"), vars: []string{"EMBEDDER"}, values: []string{"ZZ-embedder"}},
		{name: "EMBEDDER_URL is not a URL", env: set("EMBEDDER", "openai-compatible", "EMBEDDER_MODEL", "m", "EMBEDDER_URL", "ZZ-embedder-url"), vars: []string{"EMBEDDER_URL"}, values: []string{"ZZ-embedder-url"}},
		{name: "TRUST_PROXY is not true or false", env: set("TRUST_PROXY", "ZZ-yes"), vars: []string{"TRUST_PROXY"}, values: []string{"ZZ-yes"}},
		{name: "COOKIE_SECURE is 1", env: set("COOKIE_SECURE", "1"), vars: []string{"COOKIE_SECURE"}},
		{name: "LOG_LEVEL is not a level", env: set("LOG_LEVEL", "ZZ-loud"), vars: []string{"LOG_LEVEL"}, values: []string{"ZZ-loud"}},

		{name: "PORT is 0", env: set("PORT", "0"), vars: []string{"PORT"}},
		{name: "PORT is not a number", env: set("PORT", "ZZ99"), vars: []string{"PORT"}, values: []string{"ZZ99"}},
		{name: "PORT is above 65535", env: set("PORT", "65536"), vars: []string{"PORT"}},
		{name: "PORT is fractional", env: set("PORT", "3000.5"), vars: []string{"PORT"}},
		{name: "PORT is whitespace only", env: set("PORT", "  "), vars: []string{"PORT"}},
		{name: "PORT is 2^53+1", env: set("PORT", "9007199254740993"), vars: []string{"PORT"}},
		{name: "PORT is Infinity", env: set("PORT", "Infinity"), vars: []string{"PORT"}},
		{name: "PORT has a digit separator", env: set("PORT", "1_000"), vars: []string{"PORT"}},
		{name: "PORT is a bare 0x", env: set("PORT", "0x"), vars: []string{"PORT"}},
		{name: "PORT is -1", env: set("PORT", "-1"), vars: []string{"PORT"}},
		{name: "PORT has a NEL, which JavaScript does not trim", env: set("PORT", "\u00853000"), vars: []string{"PORT"}},
		{name: "SEARCH_MIN_SIMILARITY is Infinity", env: set("SEARCH_MIN_SIMILARITY", "Infinity"), vars: []string{"SEARCH_MIN_SIMILARITY"}},
		{name: "SEARCH_MIN_SIMILARITY is a bare dot", env: set("SEARCH_MIN_SIMILARITY", "."), vars: []string{"SEARCH_MIN_SIMILARITY"}},
		{name: "PUBLIC_URL is mailto (deliberately stricter than TypeScript)", env: set("PUBLIC_URL", "mailto:a@b"), vars: []string{"PUBLIC_URL"}},
		{name: "PUBLIC_URL is file:///x (deliberately stricter than TypeScript)", env: set("PUBLIC_URL", "file:///x"), vars: []string{"PUBLIC_URL"}},
		{name: "PUBLIC_URL is http:example.com (deliberately stricter than TypeScript)", env: set("PUBLIC_URL", "http:example.com"), vars: []string{"PUBLIC_URL"}},
		{name: "PUBLIC_URL port above 65535", env: set("PUBLIC_URL", "http://x.example:70000"), vars: []string{"PUBLIC_URL"}},
		{name: "SECRETS_KEY with a trailing space", env: set("SECRETS_KEY", " "+key), vars: []string{"SECRETS_KEY"}, values: []string{key}},
		{name: "PORT overflows", env: set("PORT", "99999999999999999999999"), vars: []string{"PORT"}},
		{name: "TRUST_PROXY_HOPS is 9", env: set("TRUST_PROXY_HOPS", "9"), vars: []string{"TRUST_PROXY_HOPS"}},
		{name: "TRUST_PROXY_HOPS is 0", env: set("TRUST_PROXY_HOPS", "0"), vars: []string{"TRUST_PROXY_HOPS"}},
		{name: "TRUST_PROXY_HOPS is 1.5", env: set("TRUST_PROXY_HOPS", "1.5"), vars: []string{"TRUST_PROXY_HOPS"}},
		{name: "SEARCH_MIN_SIMILARITY is 2", env: set("SEARCH_MIN_SIMILARITY", "2"), vars: []string{"SEARCH_MIN_SIMILARITY"}},
		{name: "SEARCH_MIN_SIMILARITY is negative", env: set("SEARCH_MIN_SIMILARITY", "-0.5"), vars: []string{"SEARCH_MIN_SIMILARITY"}},
		{name: "SEARCH_MIN_SIMILARITY is NaN", env: set("SEARCH_MIN_SIMILARITY", "NaN"), vars: []string{"SEARCH_MIN_SIMILARITY"}},
		{name: "SEARCH_SKILLS_MIN_SIMILARITY is 1.5", env: set("SEARCH_SKILLS_MIN_SIMILARITY", "1.5"), vars: []string{"SEARCH_SKILLS_MIN_SIMILARITY"}},
		{name: "SEARCH_SKILLS_MIN_SIMILARITY is negative", env: set("SEARCH_SKILLS_MIN_SIMILARITY", "-0.1"), vars: []string{"SEARCH_SKILLS_MIN_SIMILARITY"}},
		{name: "SEARCH_SKILLS_MIN_SIMILARITY is NaN", env: set("SEARCH_SKILLS_MIN_SIMILARITY", "NaN"), vars: []string{"SEARCH_SKILLS_MIN_SIMILARITY"}},
		{name: "SEARCH_SKILLS_MIN_SIMILARITY is not a number", env: set("SEARCH_SKILLS_MIN_SIMILARITY", "ZZhigh"), vars: []string{"SEARCH_SKILLS_MIN_SIMILARITY"}, values: []string{"ZZhigh"}},
		{name: "both floors out of range are both named", env: set("SEARCH_MIN_SIMILARITY", "2", "SEARCH_SKILLS_MIN_SIMILARITY", "2"), vars: []string{"SEARCH_MIN_SIMILARITY", "SEARCH_SKILLS_MIN_SIMILARITY"}},
		{name: "CALL_LOG_RETENTION_DAYS is 0", env: set("CALL_LOG_RETENTION_DAYS", "0"), vars: []string{"CALL_LOG_RETENTION_DAYS"}},
		{name: "AUDIT_RETENTION_DAYS is 0", env: set("AUDIT_RETENTION_DAYS", "0"), vars: []string{"AUDIT_RETENTION_DAYS"}},
		{name: "AUDIT_RETENTION_DAYS is 36501", env: set("AUDIT_RETENTION_DAYS", "36501"), vars: []string{"AUDIT_RETENTION_DAYS"}},
		{name: "UPSTREAM_MAX_RESPONSE_BYTES is 0", env: set("UPSTREAM_MAX_RESPONSE_BYTES", "0"), vars: []string{"UPSTREAM_MAX_RESPONSE_BYTES"}},
		{name: "MCP_MAX_BODY_BYTES is 0", env: set("MCP_MAX_BODY_BYTES", "0"), vars: []string{"MCP_MAX_BODY_BYTES"}},
		{name: "SYNC_INTERVAL_HOURS is 0", env: set("SYNC_INTERVAL_HOURS", "0"), vars: []string{"SYNC_INTERVAL_HOURS"}},
		{name: "SYNC_INTERVAL_HOURS is 8761", env: set("SYNC_INTERVAL_HOURS", "8761"), vars: []string{"SYNC_INTERVAL_HOURS"}},
		{name: "SYNC_MAX_TOOLS is 0", env: set("SYNC_MAX_TOOLS", "0"), vars: []string{"SYNC_MAX_TOOLS"}},
		{name: "SYNC_MAX_TOOLS is 100001", env: set("SYNC_MAX_TOOLS", "100001"), vars: []string{"SYNC_MAX_TOOLS"}},
		{name: "SYNC_INTERVAL_HOURS is not a number", env: set("SYNC_INTERVAL_HOURS", "ZZ6h"), vars: []string{"SYNC_INTERVAL_HOURS"}, values: []string{"ZZ6h"}},
		{name: "several at once", env: set("PORT", "0", "TRUST_PROXY_HOPS", "9", "SEARCH_MIN_SIMILARITY", "2"), vars: []string{"PORT", "TRUST_PROXY_HOPS", "SEARCH_MIN_SIMILARITY"}},

		// Owner decision (config-errors): an ordinary configuration error naming each missing variable.
		{name: "openai-compatible without URL and model", env: set("EMBEDDER", "openai-compatible"), vars: []string{"EMBEDDER_URL", "EMBEDDER_MODEL"}},
		{name: "openai-compatible without a model", env: set("EMBEDDER", "openai-compatible", "EMBEDDER_URL", "http://embedder.compat.test/v1"), vars: []string{"EMBEDDER_MODEL"}},
		{name: "openai-compatible without a URL", env: set("EMBEDDER", "openai-compatible", "EMBEDDER_MODEL", "m"), vars: []string{"EMBEDDER_URL"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(tc.env(baseEnv(t).with("SECRETS_KEY", key)), files(tc.files))
			if err == nil {
				t.Fatal("no error")
			}
			msg := err.Error()
			if !strings.HasPrefix(msg, "Invalid configuration:\n") {
				t.Fatalf("prefix: %q", msg)
			}
			lines := strings.Split(msg, "\n")[1:]
			for _, l := range lines {
				if !strings.HasPrefix(l, "  ") || !strings.Contains(l, ": ") {
					t.Errorf("line is not `  NAME: reason`: %q", l)
				}
			}
			for _, v := range tc.vars {
				if !slices.ContainsFunc(lines, func(l string) bool {
					rest, ok := strings.CutPrefix(l, "  "+v+": ")
					return ok && rest != ""
				}) {
					t.Errorf("%s is not named with a reason:\n%s", v, msg)
				}
			}
			if len(lines) != len(tc.vars) {
				t.Errorf("want %d lines, got %d:\n%s", len(tc.vars), len(lines), msg)
			}
			for _, p := range tc.paths {
				if !strings.Contains(msg, p) {
					t.Errorf("path %s is not named:\n%s", p, msg)
				}
			}
			for _, v := range append(slices.Clone(tc.values), "client-secret", "postgres://u@h/db") {
				if strings.Contains(msg, v) {
					t.Errorf("the message contains %q:\n%s", v, msg)
				}
			}
		})
	}
}

func TestLoadKeyFromFileIsReportedAgainstTheFileVariable(t *testing.T) {
	_, err := config.Load(baseEnv(t).without("SECRETS_KEY").with("SECRETS_KEY_FILE", "/k"), files(map[string]string{"/k": b64(t, 16)}))
	is := issueOf(err)
	if len(is) != 1 || is[0].Name != "SECRETS_KEY_FILE" || !strings.Contains(is[0].Message, "32 bytes") {
		t.Fatalf("%+v", is)
	}
}

func TestLoadOIDCScopesWithoutOpenidWithoutOIDC(t *testing.T) {
	// Owner decision (config-errors): validated only when OIDC is configured.
	e := baseEnv(t).without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET").with("OIDC_SCOPES", "profile,ZZ-scope")
	if _, err := config.Load(e, noFiles); err != nil {
		t.Fatal(err)
	}
}

func TestLoadURLs(t *testing.T) {
	for _, tc := range []struct {
		url  string
		ok   bool
		want string
	}{
		{"not a url", false, ""},
		{"/relative", false, ""},
		{"http://", false, ""},
		{"https://ok.example", true, "https://ok.example"},
		{"http://localhost:3000", true, "http://localhost:3000"},
		{"example.com", false, ""},
		{"http://:80", false, ""},
		// zod's z.url() trims (JavaScript set) and drops tab, CR and LF anywhere; the cleaned value is stored.
		{" https://x.example ", true, "https://x.example"},
		{"\u00a0https://x.example\ufeff", true, "https://x.example"},
		{"https://exa\tmple.com", true, "https://example.com"},
		{"https://x\r\n.example/pa\tth\n", true, "https://x.example/path"},
		{"HTTP://X.example", true, "HTTP://X.example"},
		{"http://x.example:65535", true, "http://x.example:65535"},
		{"http://x.example:70000", false, ""},
		// Deliberately stricter than the TypeScript server: zod accepts these, but they cannot
		// give a working gateway.
		{"mailto:a@b", false, ""},
		{"file:///x", false, ""},
		{"http:example.com", false, ""},
	} {
		c, err := config.Load(baseEnv(t).with("PUBLIC_URL", tc.url), noFiles)
		if (err == nil) != tc.ok || (tc.ok && c.PublicURL != tc.want) {
			t.Errorf("%q: ok=%v err=%v got=%q", tc.url, tc.ok, err, c.PublicURL)
		}
	}
	c, err := config.Load(baseEnv(t).with("OIDC_ISSUER", " https://id.example\t.com\n", "EMBEDDER", "openai-compatible", "EMBEDDER_MODEL", "m", "EMBEDDER_URL", "\thttp://e/v1 "), noFiles)
	if err != nil || c.OIDC.Issuer != "https://id.example.com" || c.EmbedderURL != "http://e/v1" {
		t.Fatalf("cleaned issuer/embedder url: %v %+v", err, c)
	}
}

// Numbers follow JavaScript Number() as z.coerce.number() does; every row was checked against
// the real zod schema with a one-off probe (see the report).
func TestLoadNumbersFollowJavaScript(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want int
	}{
		{" 3000 ", 3000},
		{"3e3", 3000},
		{"0x10", 16},
		{"0X10", 16},
		{"0b11", 3},
		{"0o17", 15},
		{"3000.0", 3000},
		{"3000.", 3000},
		{".5e4", 5000},
		{"+3000", 3000},
		{"\u00a03000\ufeff", 3000},
		{"\u20283000\u2029", 3000},
	} {
		c, err := config.Load(baseEnv(t).with("PORT", tc.v), noFiles)
		if err != nil || c.Port != tc.want {
			t.Errorf("PORT=%q: %v %d, want %d", tc.v, err, c.Port, tc.want)
		}
	}
	c, err := config.Load(baseEnv(t).with("PORT", ""), noFiles)
	if err != nil || c.Port != 3000 {
		t.Errorf("empty PORT: %v %d", err, c.Port)
	}
	c, err = config.Load(baseEnv(t).with("UPSTREAM_MAX_RESPONSE_BYTES", "2e7"), noFiles)
	if err != nil || c.UpstreamMaxResponseBytes != 20000000 {
		t.Errorf("2e7: %v %d", err, c.UpstreamMaxResponseBytes)
	}
	for _, tc := range []struct {
		v    string
		want float64
	}{
		{"8e-1", 0.8}, {" .83", 0.83}, {"  ", 0}, {"-0", 0}, {"1.0000", 1}, {"0x1", 1}, {"+.5", 0.5},
	} {
		c, err := config.Load(baseEnv(t).with("SEARCH_MIN_SIMILARITY", tc.v), noFiles)
		if err != nil || c.SearchMinSimilarity != tc.want {
			t.Errorf("SEARCH_MIN_SIMILARITY=%q: %v %v, want %v", tc.v, err, c.SearchMinSimilarity, tc.want)
		}
		c, err = config.Load(baseEnv(t).with("SEARCH_SKILLS_MIN_SIMILARITY", tc.v), noFiles)
		if err != nil || c.SearchSkillsMinSimilarity != tc.want || c.SearchMinSimilarity != 0.83 {
			t.Errorf("SEARCH_SKILLS_MIN_SIMILARITY=%q: %v %v (tools %v), want %v", tc.v, err, c.SearchSkillsMinSimilarity, c.SearchMinSimilarity, tc.want)
		}
	}
}

// JavaScript's String.prototype.trim set, not Go's: a BOM is trimmed, NEL is not.
func TestLoadTrimsWithTheJavaScriptSet(t *testing.T) {
	key := b64(t, 32)
	c, err := config.Load(baseEnv(t).without("SECRETS_KEY").with("SECRETS_KEY_FILE", "/k", "PGPASSWORD_FILE", "/p"),
		files(map[string]string{"/k": "\ufeff" + key + "\n", "/p": "\ufeffpw\u00a0\n"}))
	if err != nil || base64.StdEncoding.EncodeToString(c.SecretsKey.Reveal()) != key || c.DatabasePassword.Reveal() != "pw" {
		t.Fatalf("BOM files: %v", err)
	}
	c, err = config.Load(baseEnv(t).with("PGPASSWORD_FILE", "/p"), files(map[string]string{"/p": "\u0085pw\u0085\u180e"}))
	if err != nil || c.DatabasePassword.Reveal() != "\u0085pw\u0085\u180e" {
		t.Fatalf("NEL and U+180E are not JavaScript whitespace: %v", err)
	}
	c, err = config.Load(baseEnv(t).with("ALLOWED_HOSTS", "\u00a0a.com\ufeff,\u2003b.com\u2028, \u0085c.com"), noFiles)
	if err != nil || !slices.Equal(c.AllowedHosts, []string{"a.com", "b.com", "\u0085c.com"}) {
		t.Fatalf("allowed hosts: %v %q", err, c.AllowedHosts)
	}
}

// The shipped .env.example, filled in exactly as the TypeScript test does.
func TestLoadAcceptsTheShippedEnvExample(t *testing.T) {
	text, err := os.ReadFile("../../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	e := env{}
	for _, raw := range strings.Split(string(text), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("not a KEY=value line: %q", line)
		}
		e[strings.TrimSpace(name)] = strings.TrimSpace(value)
	}
	e = e.with(
		"DATABASE_URL", "postgres://mcp@db:5432/mcp", "SECRETS_KEY", b64(t, 32),
		"OIDC_ISSUER", "https://id.example.com", "OIDC_CLIENT_ID", "id", "OIDC_CLIENT_SECRET", "secret",
	)
	c, err := config.Load(e, noFiles)
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 3000 || c.OIDCLoginGroup != "mcp-users" {
		t.Fatalf("%+v", c)
	}
}

func TestMetricsPortIsOptional(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  env
		want int
	}{
		{"unset means no metrics listener", baseEnv(t), 0},
		{"empty counts as unset", baseEnv(t).with("METRICS_PORT", ""), 0},
		{"the lower bound", baseEnv(t).with("METRICS_PORT", "1"), 1},
		{"the usual port", baseEnv(t).with("METRICS_PORT", "9464"), 9464},
		{"the upper bound", baseEnv(t).with("METRICS_PORT", "65535"), 65535},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := config.Load(tc.env, noFiles)
			if err != nil {
				t.Fatal(err)
			}
			if c.MetricsPort != tc.want {
				t.Fatalf("MetricsPort = %d, want %d", c.MetricsPort, tc.want)
			}
		})
	}
}

func TestMetricsPortIsRefusedOutOfRangeOrEqualToPort(t *testing.T) {
	for _, tc := range []struct {
		name, msg string
		env       env
	}{
		{"0", "must be an integer from 1 to 65535", baseEnv(t).with("METRICS_PORT", "0")},
		{"65536", "must be an integer from 1 to 65535", baseEnv(t).with("METRICS_PORT", "65536")},
		{"not a number", "must be an integer from 1 to 65535", baseEnv(t).with("METRICS_PORT", "metrics")},
		{"the default PORT", "must differ from PORT", baseEnv(t).with("METRICS_PORT", "3000")},
		{"an explicit PORT", "must differ from PORT", baseEnv(t).with("PORT", "8080", "METRICS_PORT", "8080")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(tc.env, noFiles)
			issues := issueOf(err)
			if len(issues) != 1 || issues[0].Name != "METRICS_PORT" || issues[0].Message != tc.msg {
				t.Fatalf("issues = %+v, want one METRICS_PORT: %s", issues, tc.msg)
			}
		})
	}
}

func TestAuditRetentionDaysIsOptional(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  env
		want int
	}{
		{"unset keeps everything", baseEnv(t), 0},
		{"empty counts as unset", baseEnv(t).with("AUDIT_RETENTION_DAYS", ""), 0},
		{"one day", baseEnv(t).with("AUDIT_RETENTION_DAYS", "1"), 1},
		{"the upper bound", baseEnv(t).with("AUDIT_RETENTION_DAYS", "36500"), 36500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := config.Load(tc.env, noFiles)
			if err != nil {
				t.Fatal(err)
			}
			if c.AuditRetentionDays != tc.want {
				t.Fatalf("AuditRetentionDays = %d, want %d", c.AuditRetentionDays, tc.want)
			}
		})
	}
}

func TestLoadIssueOrderIsDeclarationOrder(t *testing.T) {
	_, err := config.Load(env{"PGPASSWORD_FILE": "/nope", "LOG_LEVEL": "x", "PORT": "x", "PUBLIC_URL": "x"}, files(nil))
	var names []string
	for _, i := range issueOf(err) {
		names = append(names, i.Name)
	}
	want := []string{"PORT", "DATABASE_URL", "PGPASSWORD_FILE", "PUBLIC_URL", "SECRETS_KEY", "LOG_LEVEL"}
	if !slices.Equal(names, want) {
		t.Fatalf("got %v want %v", names, want)
	}
}

// Port is the one variable `mcp-registry healthcheck` reads: the rule of Load (default 3000, an
// integer from 1 to 65535, JavaScript Number syntax), whatever else the environment holds.
func TestPortReadsOnlyPORTWithTheRuleOfLoad(t *testing.T) {
	for _, e := range []map[string]string{nil, {}, {"PORT": ""}, {"DATABASE_URL": "", "SECRETS_KEY": "short"}} {
		if p, err := config.Port(e); err != nil || p != 3000 {
			t.Errorf("Port(%v) = %d, %v; want 3000", e, p, err)
		}
	}
	for _, v := range []string{"8080", "0x10", "3e3", "+3000", "\u00a03000\ufeff", "0", "65536", "ZZ99", "3000.5", "  ", "-1"} {
		c, loadErr := config.Load(baseEnv(t).with("PORT", v), noFiles)
		p, err := config.Port(map[string]string{"PORT": v, "SECRETS_KEY": "not a key"})
		if (loadErr == nil) != (err == nil) || (err == nil && p != c.Port) {
			t.Errorf("PORT=%q: Load %d %v, Port %d %v", v, c.Port, loadErr, p, err)
		}
		if err != nil && (!strings.Contains(err.Error(), "  PORT: ") || strings.Contains(err.Error(), "SECRETS_KEY")) {
			t.Errorf("PORT=%q: the error names more or less than PORT: %v", v, err)
		}
	}
}

func oidcFileEnv(t *testing.T, pairs ...string) env {
	return baseEnv(t).without("OIDC_CLIENT_SECRET").with(pairs...)
}

func TestOIDCClientSecretFromFile(t *testing.T) {
	c, err := config.Load(oidcFileEnv(t, "OIDC_CLIENT_SECRET_FILE", "/run/secrets/oidc"),
		files(map[string]string{"/run/secrets/oidc": "  s3cret\n"}))
	if err != nil || c.OIDC == nil || c.OIDC.ClientSecret.Reveal() != "s3cret" {
		t.Fatalf("secret from file: %v %+v", err, c.OIDC)
	}
}

func TestOIDCClientSecretAndItsFileTogetherIsAnError(t *testing.T) {
	fileText := "ZZ-oidc-file"
	_, err := config.Load(oidcFileEnv(t, "OIDC_CLIENT_SECRET", "ZZ-oidc-both", "OIDC_CLIENT_SECRET_FILE", "/run/secrets/oidc"),
		files(map[string]string{"/run/secrets/oidc": fileText}))
	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "OIDC_CLIENT_SECRET_FILE") || !strings.Contains(msg, "/run/secrets/oidc") ||
		strings.Contains(msg, "ZZ-oidc-both") || strings.Contains(msg, fileText) {
		t.Fatalf("message: %s", msg)
	}
}

func TestOIDCClientSecretFileUnreadable(t *testing.T) {
	_, err := config.Load(oidcFileEnv(t, "OIDC_CLIENT_SECRET_FILE", "/run/ZZ-missing/oidc"), files(nil))
	if err == nil || !strings.Contains(err.Error(), "OIDC_CLIENT_SECRET_FILE") || !strings.Contains(err.Error(), "/run/ZZ-missing/oidc") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), "all three or none") {
		t.Fatalf("an unreadable file must not also be reported as missing: %v", err)
	}
}

func TestOIDCClientSecretFileEmpty(t *testing.T) {
	_, err := config.Load(oidcFileEnv(t, "OIDC_CLIENT_SECRET_FILE", "/o"), files(map[string]string{"/o": " \n"}))
	if err == nil || !strings.Contains(err.Error(), "OIDC_CLIENT_SECRET_FILE") || !strings.Contains(err.Error(), "/o") {
		t.Fatalf("%v", err)
	}
}

func TestOIDCFileCountsForAllThreeOrNone(t *testing.T) {
	_, err := config.Load(baseEnv(t).without("OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET").with("OIDC_CLIENT_SECRET_FILE", "/o"),
		files(map[string]string{"/o": "s"}))
	if err == nil || !strings.Contains(err.Error(), "OIDC_CLIENT_ID") {
		t.Fatalf("%v", err)
	}
	// The file alone, with no issuer and no client ID, is a half-set provider too.
	_, err = config.Load(baseEnv(t).without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET").with("OIDC_CLIENT_SECRET_FILE", "/o"),
		files(map[string]string{"/o": "s"}))
	if err == nil || !strings.Contains(err.Error(), "OIDC_ISSUER") || !strings.Contains(err.Error(), "OIDC_CLIENT_ID") {
		t.Fatalf("%v", err)
	}
}

func TestSyncMaxToolsRange(t *testing.T) {
	for _, v := range []string{"1", "100000"} {
		c, err := config.Load(baseEnv(t).with("SYNC_MAX_TOOLS", v), noFiles)
		if err != nil || fmt.Sprint(c.SyncMaxTools) != v {
			t.Fatalf("SYNC_MAX_TOOLS=%s: %d, %v", v, c.SyncMaxTools, err)
		}
	}
}

func TestMCPMaxConcurrentPerUser(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{{"", 8}, {"0", 0}, {"1", 1}, {"2", 2}, {"1000", 1000}} {
		c, err := config.Load(baseEnv(t).with("MCP_MAX_CONCURRENT_PER_USER", tc.value), noFiles)
		if err != nil {
			t.Fatalf("%q: %v", tc.value, err)
		}
		if c.MCPMaxConcurrentPerUser != tc.want {
			t.Errorf("%q: got %d, want %d", tc.value, c.MCPMaxConcurrentPerUser, tc.want)
		}
	}
	for _, bad := range []string{"-1", "1001", "1.5", "eight"} {
		_, err := config.Load(baseEnv(t).with("MCP_MAX_CONCURRENT_PER_USER", bad), noFiles)
		issues := issueOf(err)
		if len(issues) != 1 || issues[0].Name != "MCP_MAX_CONCURRENT_PER_USER" || issues[0].Message != "must be an integer from 0 to 1000" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestAPITokenMaxDays(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{{"", 90}, {"1", 1}, {"30", 30}, {"3650", 3650}} {
		c, err := config.Load(baseEnv(t).with("API_TOKEN_MAX_DAYS", tc.value), noFiles)
		if err != nil || c.APITokenMaxDays != tc.want {
			t.Errorf("%q: got %d, %v; want %d", tc.value, c.APITokenMaxDays, err, tc.want)
		}
	}
	for _, bad := range []string{"0", "3651", "-1", "1.5", "ninety"} {
		_, err := config.Load(baseEnv(t).with("API_TOKEN_MAX_DAYS", bad), noFiles)
		issues := issueOf(err)
		if len(issues) != 1 || issues[0].Name != "API_TOKEN_MAX_DAYS" || issues[0].Message != "must be an integer from 1 to 3650" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestLoadArtifactContentChecks(t *testing.T) {
	for value, want := range map[string]string{"": "warn", "warn": "warn", "block": "block"} {
		c, err := config.Load(baseEnv(t).with("ARTIFACT_CONTENT_CHECKS", value), noFiles)
		if err != nil || c.ArtifactContentChecks != want {
			t.Errorf("%q: %q %v", value, c.ArtifactContentChecks, err)
		}
	}
	_, err := config.Load(baseEnv(t).with("ARTIFACT_CONTENT_CHECKS", "off"), noFiles)
	if is := issueOf(err); len(is) != 1 || is[0].Name != "ARTIFACT_CONTENT_CHECKS" || is[0].Message != "must be one of: warn, block" {
		t.Fatalf("off: %v", err)
	}
}

func TestLoadUpstreamDenyPrivate(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{{"", false}, {"false", false}, {"true", true}} {
		c, err := config.Load(baseEnv(t).with("UPSTREAM_DENY_PRIVATE", tc.value), noFiles)
		if err != nil || c.UpstreamDenyPrivate != tc.want {
			t.Fatalf("%q: %v %v", tc.value, c.UpstreamDenyPrivate, err)
		}
	}
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil || c.UpstreamDenyPrivate {
		t.Fatalf("unset: %v %v", c.UpstreamDenyPrivate, err)
	}
	_, err = config.Load(baseEnv(t).with("UPSTREAM_DENY_PRIVATE", "yes"), noFiles)
	if is := issueOf(err); len(is) != 1 || is[0].Name != "UPSTREAM_DENY_PRIVATE" || is[0].Message != "must be true or false" {
		t.Fatalf("yes: %v", err)
	}
}

func TestOIDCMaxLoginAgeDays(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{{"", 0}, {"1", 1}, {"30", 30}, {"3650", 3650}} {
		c, err := config.Load(baseEnv(t).with("OIDC_MAX_LOGIN_AGE_DAYS", tc.value), noFiles)
		if err != nil || c.OIDCMaxLoginAgeDays != tc.want {
			t.Errorf("%q: got %d, %v; want %d", tc.value, c.OIDCMaxLoginAgeDays, err, tc.want)
		}
	}
	for _, bad := range []string{"0", "3651", "-1", "1.5", "week"} {
		_, err := config.Load(baseEnv(t).with("OIDC_MAX_LOGIN_AGE_DAYS", bad), noFiles)
		issues := issueOf(err)
		if len(issues) != 1 || issues[0].Name != "OIDC_MAX_LOGIN_AGE_DAYS" || issues[0].Message != "must be an integer from 1 to 3650" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// Without OIDC the setting is not an error: it is carried and the composition ignores it.
func TestOIDCMaxLoginAgeDaysWithoutOIDCIsNotAnError(t *testing.T) {
	e := baseEnv(t).without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET").with("OIDC_MAX_LOGIN_AGE_DAYS", "7")
	c, err := config.Load(e, noFiles)
	if err != nil || c.OIDC != nil || c.OIDCMaxLoginAgeDays != 7 {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestLoginLinksSetting(t *testing.T) {
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil || c.LoginLinks != "auto" {
		t.Fatalf("default: %v %q", err, c.LoginLinks)
	}
	c, err = config.Load(baseEnv(t).with("LOGIN_LINKS", "off"), noFiles)
	if err != nil || c.LoginLinks != "off" {
		t.Fatalf("off with OIDC: %v %q", err, c.LoginLinks)
	}
	_, err = config.Load(baseEnv(t).with("LOGIN_LINKS", "on"), noFiles)
	if err == nil || !strings.Contains(err.Error(), "LOGIN_LINKS") || !strings.Contains(err.Error(), "must be auto or off") {
		t.Fatalf("on: %v", err)
	}
	noOIDC := baseEnv(t).without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET")
	_, err = config.Load(noOIDC.with("LOGIN_LINKS", "off"), noFiles)
	if err == nil || !strings.Contains(err.Error(), "LOGIN_LINKS=off needs OIDC: nobody could sign in") {
		t.Fatalf("off without OIDC: %v", err)
	}
	if _, err = config.Load(noOIDC.with("LOGIN_LINKS", "auto"), noFiles); err != nil {
		t.Fatal(err)
	}
}

func TestMCPOAuthSetting(t *testing.T) {
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil || c.MCPOAuth != "auto" || c.OAuthMaxSessionDays != 30 {
		t.Fatalf("default: %v %q %d", err, c.MCPOAuth, c.OAuthMaxSessionDays)
	}
	noOIDC := baseEnv(t).without("OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET")
	for _, e := range []env{baseEnv(t), noOIDC} {
		c, err = config.Load(e.with("MCP_OAUTH", "off"), noFiles)
		if err != nil || c.MCPOAuth != "off" {
			t.Fatalf("off: %v %q", err, c.MCPOAuth)
		}
		if c, err = config.Load(e.with("MCP_OAUTH", "auto"), noFiles); err != nil || c.MCPOAuth != "auto" {
			t.Fatalf("auto: %v %q", err, c.MCPOAuth)
		}
	}
	for _, v := range []string{"on", "Auto", "OFF", "true"} {
		_, err = config.Load(baseEnv(t).with("MCP_OAUTH", v), noFiles)
		if err == nil || !strings.Contains(err.Error(), "MCP_OAUTH") || !strings.Contains(err.Error(), "must be auto or off") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestMCPOAuthCIMD(t *testing.T) {
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil || c.MCPOAuthCIMD != "on" {
		t.Fatalf("default: %v %q", err, c.MCPOAuthCIMD)
	}
	for _, v := range []string{"on", "off"} {
		if c, err = config.Load(baseEnv(t).with("MCP_OAUTH_CIMD", v), noFiles); err != nil || c.MCPOAuthCIMD != v {
			t.Fatalf("%s: %v %q", v, err, c.MCPOAuthCIMD)
		}
	}
	// It means nothing while MCP_OAUTH is off, and is no error then.
	if _, err = config.Load(baseEnv(t).with("MCP_OAUTH", "off").with("MCP_OAUTH_CIMD", "on"), noFiles); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"On", "auto", "true", " on"} {
		_, err = config.Load(baseEnv(t).with("MCP_OAUTH_CIMD", v), noFiles)
		if err == nil || !strings.Contains(err.Error(), "MCP_OAUTH_CIMD: must be on or off") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

// UPSTREAM_WATCH (design Part H) is exactly on or off; unset or empty is on.
func TestUpstreamWatch(t *testing.T) {
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil || !c.UpstreamWatch {
		t.Fatalf("default: %v %v", err, c.UpstreamWatch)
	}
	for v, want := range map[string]bool{"": true, "on": true, "off": false} {
		if c, err = config.Load(baseEnv(t).with("UPSTREAM_WATCH", v), noFiles); err != nil || c.UpstreamWatch != want {
			t.Fatalf("%q: %v %v", v, err, c.UpstreamWatch)
		}
	}
	for _, v := range []string{"On", "OFF", "true", "auto", " on"} {
		_, err = config.Load(baseEnv(t).with("UPSTREAM_WATCH", v), noFiles)
		if err == nil || !strings.Contains(err.Error(), "UPSTREAM_WATCH: must be on or off") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestOIDCSubjectClaim(t *testing.T) {
	for _, tc := range []struct{ value, want string }{{"", "sub"}, {"  ", "sub"}, {"oid", "oid"}, {" oid ", "oid"}} {
		e := baseEnv(t)
		if tc.value != "" {
			e = e.with("OIDC_SUBJECT_CLAIM", tc.value)
		}
		c, err := config.Load(e, noFiles)
		if err != nil || c.OIDCSubjectClaim != tc.want {
			t.Errorf("%q: %v %q", tc.value, err, c.OIDCSubjectClaim)
		}
	}
	c, err := config.Load(baseEnv(t).with("OIDC_SUBJECT_CLAIM", ""), noFiles)
	if err != nil || c.OIDCSubjectClaim != "sub" {
		t.Errorf("set empty: %v %q", err, c.OIDCSubjectClaim)
	}
}

func TestOAuthMaxSessionDays(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{{"1", 1}, {"365", 365}, {"90", 90}, {"", 30}} {
		c, err := config.Load(baseEnv(t).with("OAUTH_MAX_SESSION_DAYS", tc.value), noFiles)
		if err != nil || c.OAuthMaxSessionDays != tc.want {
			t.Errorf("%q: got %d, %v; want %d", tc.value, c.OAuthMaxSessionDays, err, tc.want)
		}
	}
	for _, v := range []string{"0", "366", "x", "1.5", "-1"} {
		if _, err := config.Load(baseEnv(t).with("OAUTH_MAX_SESSION_DAYS", v), noFiles); err == nil || !strings.Contains(err.Error(), "OAUTH_MAX_SESSION_DAYS") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestAllowEEDowngradeIsStrict(t *testing.T) {
	for _, c := range []struct {
		set  bool
		val  string
		want bool
	}{{false, "", false}, {true, "", false}, {true, "false", false}, {true, "true", true}} {
		e := baseEnv(t)
		if c.set {
			e = e.with("ALLOW_EE_DOWNGRADE", c.val)
		}
		got, err := config.Load(e, noFiles)
		if err != nil || got.AllowEEDowngrade != c.want {
			t.Fatalf("%+v: %v %v", c, err, got.AllowEEDowngrade)
		}
	}
	for _, bad := range []string{"yes", "TRUE", "1", " true"} {
		_, err := config.Load(baseEnv(t).with("ALLOW_EE_DOWNGRADE", bad), noFiles)
		if err == nil || !strings.Contains(err.Error(), "ALLOW_EE_DOWNGRADE: must be true or false") {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

func TestCallTokenConfig(t *testing.T) {
	const (
		issuer  = "https://reg.example"
		aud     = "urn:uuid:7b0c1f2a-3d4e-4f50-8a9b-0c1d2e3f4a5b"
		jwks    = issuer + "/.well-known/jwks.json"
		badURL  = "must be the agents registry's PUBLIC_BASE_URL without a trailing slash (the registry's iss claim), https (http only on a loopback host)"
		badJWKS = "must be https (http only on a loopback host), without credentials, query or fragment"
	)
	both := func(t *testing.T, iss string) env {
		return baseEnv(t).with("CALL_TOKEN_ISSUER", iss, "CALL_TOKEN_AUDIENCE", aud)
	}
	for _, tc := range []struct {
		name string
		env  env
		want *config.CallTokenTrust
	}{
		{"none set", baseEnv(t), nil},
		{"empty counts as unset", both(t, "").with("CALL_TOKEN_AUDIENCE", "", "CALL_TOKEN_JWKS_URL", ""), nil},
		{"the default JWKS URL", both(t, issuer), &config.CallTokenTrust{Issuer: issuer, Audience: aud, JWKSURL: jwks, ResourceName: "mcp"}},
		{"an issuer with a path", both(t, issuer+"/agents"), &config.CallTokenTrust{Issuer: issuer + "/agents", Audience: aud, JWKSURL: issuer + "/agents/.well-known/jwks.json", ResourceName: "mcp"}},
		{
			"an explicit JWKS URL wins", both(t, issuer).with("CALL_TOKEN_JWKS_URL", "https://keys.internal/jwks"),
			&config.CallTokenTrust{Issuer: issuer, Audience: aud, JWKSURL: "https://keys.internal/jwks", ResourceName: "mcp"},
		},
		{
			"http on localhost", both(t, "http://localhost:8080"),
			&config.CallTokenTrust{Issuer: "http://localhost:8080", Audience: aud, JWKSURL: "http://localhost:8080/.well-known/jwks.json", ResourceName: "mcp"},
		},
		{
			"http on the IPv4 loopback", both(t, "http://127.0.0.1:8080"),
			&config.CallTokenTrust{Issuer: "http://127.0.0.1:8080", Audience: aud, JWKSURL: "http://127.0.0.1:8080/.well-known/jwks.json", ResourceName: "mcp"},
		},
		{
			"http on the IPv6 loopback", both(t, "http://[::1]:8080"),
			&config.CallTokenTrust{Issuer: "http://[::1]:8080", Audience: aud, JWKSURL: "http://[::1]:8080/.well-known/jwks.json", ResourceName: "mcp"},
		},
		{
			"the audience is trimmed", both(t, issuer).with("CALL_TOKEN_AUDIENCE", " "+aud+"\n"),
			&config.CallTokenTrust{Issuer: issuer, Audience: aud, JWKSURL: jwks, ResourceName: "mcp"},
		},
		{
			"an audience of 512 bytes", both(t, issuer).with("CALL_TOKEN_AUDIENCE", strings.Repeat("a", 512)),
			&config.CallTokenTrust{Issuer: issuer, Audience: strings.Repeat("a", 512), JWKSURL: jwks, ResourceName: "mcp"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := config.Load(tc.env, noFiles)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.want == nil && c.CallTokens != nil:
				t.Fatalf("CallTokens = %+v, want nil", *c.CallTokens)
			case tc.want != nil && c.CallTokens == nil:
				t.Fatalf("CallTokens = nil, want %+v", *tc.want)
			case tc.want != nil:
				want := *tc.want
				want.RegistryURL = want.Issuer
				if got := *c.CallTokens; got.ResourceKey.IsSet() || got.Issuer != want.Issuer || got.Audience != want.Audience ||
					got.JWKSURL != want.JWKSURL || got.ResourceName != want.ResourceName || got.RegistryURL != want.RegistryURL {
					t.Fatalf("CallTokens = %+v, want %+v", got, want)
				}
			}
		})
	}

	for _, tc := range []struct {
		name, variable, msg string
		env                 env
	}{
		{
			"only the issuer", "CALL_TOKEN_AUDIENCE", "required when CALL_TOKEN_ISSUER is set (both or neither)",
			baseEnv(t).with("CALL_TOKEN_ISSUER", issuer),
		},
		{
			"only the audience", "CALL_TOKEN_ISSUER", "required when CALL_TOKEN_AUDIENCE is set (both or neither)",
			baseEnv(t).with("CALL_TOKEN_AUDIENCE", aud),
		},
		{"a trailing slash", "CALL_TOKEN_ISSUER", badURL, both(t, issuer+"/")},
		{"a path with a trailing slash", "CALL_TOKEN_ISSUER", badURL, both(t, issuer+"/agents/")},
		{"http on another host", "CALL_TOKEN_ISSUER", badURL, both(t, "http://reg.example")},
		{"another scheme", "CALL_TOKEN_ISSUER", badURL, both(t, "ftp://reg.example")},
		{"a query", "CALL_TOKEN_ISSUER", badURL, both(t, issuer+"?a=1")},
		{"an empty query", "CALL_TOKEN_ISSUER", badURL, both(t, issuer+"?")},
		{"a fragment", "CALL_TOKEN_ISSUER", badURL, both(t, issuer+"#x")},
		{"an empty fragment", "CALL_TOKEN_ISSUER", badURL, both(t, issuer+"#")},
		{"credentials", "CALL_TOKEN_ISSUER", badURL, both(t, "https://u:p@reg.example")},
		{"a blank audience", "CALL_TOKEN_AUDIENCE", "must be 1 to 512 bytes", both(t, issuer).with("CALL_TOKEN_AUDIENCE", "  ")},
		{"a long audience", "CALL_TOKEN_AUDIENCE", "must be 1 to 512 bytes", both(t, issuer).with("CALL_TOKEN_AUDIENCE", strings.Repeat("a", 513))},
		{"a JWKS URL over http", "CALL_TOKEN_JWKS_URL", badJWKS, both(t, issuer).with("CALL_TOKEN_JWKS_URL", "http://keys.internal/jwks")},
		{"a JWKS URL with a query", "CALL_TOKEN_JWKS_URL", badJWKS, both(t, issuer).with("CALL_TOKEN_JWKS_URL", issuer+"/jwks?a=1")},
		{
			"a JWKS URL without the issuer", "CALL_TOKEN_JWKS_URL", "needs CALL_TOKEN_ISSUER",
			baseEnv(t).with("CALL_TOKEN_JWKS_URL", jwks),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(tc.env, noFiles)
			got := issueOf(err)
			if len(got) != 1 || got[0].Name != tc.variable || got[0].Message != tc.msg {
				t.Fatalf("issues = %+v, want one %s: %s", got, tc.variable, tc.msg)
			}
		})
	}

	t.Run("a value that is no URL is reported once", func(t *testing.T) {
		_, err := config.Load(both(t, "reg.example"), noFiles)
		if got := issueOf(err); len(got) != 1 || got[0].Name != "CALL_TOKEN_ISSUER" {
			t.Fatalf("issues = %+v", got)
		}
	})
}

func TestCallTokenAudienceMustNotBeTheIssuer(t *testing.T) {
	_, err := config.Load(baseEnv(t).with("CALL_TOKEN_ISSUER", "https://reg.example", "CALL_TOKEN_AUDIENCE", "https://reg.example"), noFiles)
	got := issueOf(err)
	want := config.Issue{Name: "CALL_TOKEN_AUDIENCE", Message: "must not be CALL_TOKEN_ISSUER: that audience is the agents registry's own API"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("issues = %+v, want %+v", got, want)
	}
}

func TestCallTokenResourceName(t *testing.T) {
	const badName = "must match ^[a-z][a-z0-9-]{0,62}$"
	configured := func(t *testing.T) env {
		return baseEnv(t).with("CALL_TOKEN_ISSUER", "https://reg.example", "CALL_TOKEN_AUDIENCE", "urn:uuid:gw")
	}
	longest := "a" + strings.Repeat("-", 62)
	for _, tc := range []struct{ given, want string }{{"", "mcp"}, {"gateway-2", "gateway-2"}, {longest, longest}} {
		c, err := config.Load(configured(t).with("CALL_TOKEN_RESOURCE_NAME", tc.given), noFiles)
		if err != nil {
			t.Fatalf("%q: %v", tc.given, err)
		}
		if c.CallTokens.ResourceName != tc.want {
			t.Fatalf("%q: ResourceName = %q, want %q", tc.given, c.CallTokens.ResourceName, tc.want)
		}
	}
	for _, bad := range []string{"Mcp", "1mcp", "-mcp", "m:cp", "mcp ", longest + "a"} {
		_, err := config.Load(configured(t).with("CALL_TOKEN_RESOURCE_NAME", bad), noFiles)
		got := issueOf(err)
		want := config.Issue{Name: "CALL_TOKEN_RESOURCE_NAME", Message: badName}
		if len(got) != 1 || got[0] != want {
			t.Fatalf("%q: issues = %+v, want %+v", bad, got, want)
		}
	}
	_, err := config.Load(baseEnv(t).with("CALL_TOKEN_RESOURCE_NAME", "mcp"), noFiles)
	got := issueOf(err)
	want := config.Issue{Name: "CALL_TOKEN_RESOURCE_NAME", Message: "needs CALL_TOKEN_ISSUER"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("issues = %+v, want %+v", got, want)
	}
}

// resourceKeyPEM is a PKCS#8 PEM of key.
func resourceKeyPEM(t *testing.T, blockType string, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}

const resourceAudience = "urn:uuid:0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"

func resourceEnv(t *testing.T) env {
	return baseEnv(t).with("CALL_TOKEN_ISSUER", "https://reg.example", "CALL_TOKEN_AUDIENCE", resourceAudience,
		"CALL_TOKEN_RESOURCE_KEY_FILE", "/run/key.pem")
}

func keyFile(content string) func(string) (string, error) {
	return func(path string) (string, error) {
		if path != "/run/key.pem" {
			return "", errors.New("no such file")
		}
		return content, nil
	}
}

func TestCallTokenResourceKey(t *testing.T) {
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]crypto.Signer{"Ed25519": edKey, "P-256": ecKey} {
		t.Run(name, func(t *testing.T) {
			text := resourceKeyPEM(t, "PRIVATE KEY", key)
			c, err := config.Load(resourceEnv(t), keyFile(text))
			if err != nil {
				t.Fatal(err)
			}
			if c.CallTokens.ResourceKey.Reveal() != strings.TrimSpace(text) || c.CallTokens.RegistryURL != "https://reg.example" {
				t.Fatalf("CallTokens = %+v", *c.CallTokens)
			}
			signer, err := config.ParseResourceKey(c.CallTokens.ResourceKey)
			if err != nil || !signer.Public().(interface{ Equal(crypto.PublicKey) bool }).Equal(key.Public()) {
				t.Fatalf("ParseResourceKey: %v", err)
			}
			if dump := fmt.Sprintf("%v %+v %s", c, *c.CallTokens, c.CallTokens.ResourceKey); strings.Contains(dump, "PRIVATE") {
				t.Fatalf("the key is printed: %s", dump)
			}
		})
	}

	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	good := resourceKeyPEM(t, "PRIVATE KEY", edKey)
	const bad = "must be a PKCS#8 PEM Ed25519 or P-256 private key (the file /run/key.pem)"
	const badAud = "must be urn:uuid:<resource id> when CALL_TOKEN_RESOURCE_KEY_FILE is set"
	for _, tc := range []struct {
		name, variable, msg, content string
		env                          env
	}{
		{"not a PEM", "CALL_TOKEN_RESOURCE_KEY_FILE", bad, "hello", resourceEnv(t)},
		{"another block type", "CALL_TOKEN_RESOURCE_KEY_FILE", bad, resourceKeyPEM(t, "EC PRIVATE KEY", ecKey), resourceEnv(t)},
		{"two blocks", "CALL_TOKEN_RESOURCE_KEY_FILE", bad, good + good, resourceEnv(t)},
		{"P-384", "CALL_TOKEN_RESOURCE_KEY_FILE", bad, resourceKeyPEM(t, "PRIVATE KEY", p384), resourceEnv(t)},
		{"RSA", "CALL_TOKEN_RESOURCE_KEY_FILE", bad, resourceKeyPEM(t, "PRIVATE KEY", rsaKey), resourceEnv(t)},
		{"an empty file", "CALL_TOKEN_RESOURCE_KEY_FILE", "the file /run/key.pem is empty", "\n", resourceEnv(t)},
		{
			"an unreadable file", "CALL_TOKEN_RESOURCE_KEY_FILE", "cannot read the file /nope", good,
			resourceEnv(t).with("CALL_TOKEN_RESOURCE_KEY_FILE", "/nope"),
		},
		{
			"without the issuer", "CALL_TOKEN_RESOURCE_KEY_FILE", "needs CALL_TOKEN_ISSUER", good,
			baseEnv(t).with("CALL_TOKEN_RESOURCE_KEY_FILE", "/run/key.pem"),
		},
		{"an audience that is no URN", "CALL_TOKEN_AUDIENCE", badAud, good, resourceEnv(t).with("CALL_TOKEN_AUDIENCE", "gateway")},
		{
			"an upper-case UUID", "CALL_TOKEN_AUDIENCE", badAud, good,
			resourceEnv(t).with("CALL_TOKEN_AUDIENCE", "urn:uuid:0D6E3F9A-1B2C-4D3E-8F4A-5B6C7D8E9F01"),
		},
		{"a UUID that is not canonical", "CALL_TOKEN_AUDIENCE", badAud, good, resourceEnv(t).with("CALL_TOKEN_AUDIENCE", "urn:uuid:0d6e3f9a1b2c4d3e8f4a5b6c7d8e9f01")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(tc.env, keyFile(tc.content))
			got := issueOf(err)
			want := config.Issue{Name: tc.variable, Message: tc.msg}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("issues = %+v, want %+v", got, want)
			}
		})
	}

	t.Run("there is no variant without _FILE", func(t *testing.T) {
		c, err := config.Load(baseEnv(t).with("CALL_TOKEN_ISSUER", "https://reg.example", "CALL_TOKEN_AUDIENCE", "gateway",
			"CALL_TOKEN_RESOURCE_KEY", good), noFiles)
		if err != nil || c.CallTokens.ResourceKey.IsSet() {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestCallTokenRegistryURL(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	file := keyFile(resourceKeyPEM(t, "PRIVATE KEY", key))
	for _, given := range []string{"https://agents.internal", "http://localhost:8080"} {
		c, err := config.Load(resourceEnv(t).with("CALL_TOKEN_REGISTRY_URL", given), file)
		if err != nil || c.CallTokens.RegistryURL != given || c.CallTokens.Issuer != "https://reg.example" {
			t.Fatalf("%q: err=%v", given, err)
		}
	}
	const badURL = "must be https (http only on a loopback host), without credentials, query or fragment"
	for _, tc := range []struct {
		name, msg string
		env       env
	}{
		{"http on another host", badURL, resourceEnv(t).with("CALL_TOKEN_REGISTRY_URL", "http://agents.internal")},
		{"a query", badURL, resourceEnv(t).with("CALL_TOKEN_REGISTRY_URL", "https://agents.internal?a=1")},
		{
			"without the key", "needs CALL_TOKEN_RESOURCE_KEY_FILE",
			baseEnv(t).with("CALL_TOKEN_ISSUER", "https://reg.example", "CALL_TOKEN_AUDIENCE", resourceAudience, "CALL_TOKEN_REGISTRY_URL", "https://agents.internal"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(tc.env, file)
			got := issueOf(err)
			want := config.Issue{Name: "CALL_TOKEN_REGISTRY_URL", Message: tc.msg}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("issues = %+v, want %+v", got, want)
			}
		})
	}
}

func TestCallTokenOnBehalf(t *testing.T) {
	for value, want := range map[string]bool{"": false, "on": true, "off": false} {
		c, err := config.Load(baseEnv(t).with("CALL_TOKEN_ON_BEHALF", value), noFiles)
		if err != nil || c.CallTokenOnBehalf != want {
			t.Fatalf("%q: on behalf = %v, err %v, want %v", value, c.CallTokenOnBehalf, err, want)
		}
	}
	_, err := config.Load(baseEnv(t).with("CALL_TOKEN_ON_BEHALF", "yes"), noFiles)
	want := []config.Issue{{Name: "CALL_TOKEN_ON_BEHALF", Message: "must be on or off"}}
	if got := issueOf(err); !slices.Equal(got, want) {
		t.Fatalf("issues = %+v, want %+v", got, want)
	}
}

func TestA2AAllowedHosts(t *testing.T) {
	endpoint := func(url string) kernel.AgentEndpoint {
		e, ok := kernel.ParseAgentEndpoint(url)
		if !ok {
			t.Fatalf("endpoint %s", url)
		}
		return e
	}
	agent := endpoint("http://pilot-extractor:8000/a2a")
	c, err := config.Load(baseEnv(t), noFiles)
	if err != nil || c.A2AAllowedHosts.Allows(agent) {
		t.Fatalf("by default no host is allowed: %v", err)
	}
	c, err = config.Load(baseEnv(t).with("A2A_ALLOWED_HOSTS", "other.test, pilot-extractor:8000"), noFiles)
	if err != nil || !c.A2AAllowedHosts.Allows(agent) || c.A2AAllowedHosts.Allows(endpoint("http://pilot-extractor:9000/")) {
		t.Fatalf("A2A_ALLOWED_HOSTS: %v", err)
	}
	_, err = config.Load(baseEnv(t).with("A2A_ALLOWED_HOSTS", "http://pilot-extractor:8000"), noFiles)
	want := []config.Issue{{Name: "A2A_ALLOWED_HOSTS", Message: "must be a comma-separated list of host or host:port entries"}}
	if got := issueOf(err); !slices.Equal(got, want) {
		t.Errorf("issues = %+v, want %+v", got, want)
	}
}

func TestBridgePresenceFromIAT(t *testing.T) {
	for value, want := range map[string]bool{"": false, "off": false, "on": true} {
		c, err := config.Load(baseEnv(t).with("BRIDGE_PRESENCE_FROM_IAT", value), noFiles)
		if err != nil || c.BridgePresenceFromIAT != want {
			t.Errorf("%q: %v %v", value, c.BridgePresenceFromIAT, err)
		}
	}
	_, err := config.Load(baseEnv(t).with("BRIDGE_PRESENCE_FROM_IAT", "true"), noFiles)
	want := []config.Issue{{Name: "BRIDGE_PRESENCE_FROM_IAT", Message: "must be on or off"}}
	if got := issueOf(err); !slices.Equal(got, want) {
		t.Errorf("issues = %+v, want %+v", got, want)
	}
}
