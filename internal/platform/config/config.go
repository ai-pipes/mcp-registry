// Package config loads and validates the process environment. It reads neither os.Environ nor
// files itself: the entry point passes the environment and a file reader.
package config

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const (
	secretsKeyBytes                = 32
	defaultUpstreamMaxResponseSize = 20 * 1024 * 1024
	// DefaultMCPMaxBodyBytes: `/mcp` request bodies can carry files (base64), well above the REST 1 MiB.
	defaultMCPMaxBodyBytes = 10 * 1024 * 1024
	// A person's call_tool calls in flight at once; 0 turns the cap off.
	defaultMCPMaxConcurrentPerUser = 8
	maxMCPMaxConcurrentPerUser     = 1000
	// The local embedder's texts at once (EMBED_CONCURRENCY): by default the CPUs Go may use, up to
	// defaultEmbedConcurrencyCap; more runs than cores only queue inside ONNX Runtime and add memory.
	defaultEmbedConcurrencyCap = 4
	maxEmbedConcurrency        = 16
	// DefaultSearchMinSimilarity is the calibrated cosine floor (see
	// internal/modules/search/CLAUDE.md, "Search threshold").
	defaultSearchMinSimilarity = 0.83
	// DefaultSearchSkillsMinSimilarity is the floor of artifact search (skills and subagents), the
	// skills-registry server's (see internal/modules/search/CLAUDE.md, "Search threshold").
	defaultSearchSkillsMinSimilarity = 0.80
	// A year: a longer synchronisation period is a typo.
	maxSyncIntervalHours  = 24 * 365
	maxAuditRetentionDays = 36500
	defaultOIDCScopes     = "openid profile email groups"
	// maxSafeInteger is 2^53-1, JavaScript's Number.MAX_SAFE_INTEGER.
	maxSafeInteger = 1<<53 - 1
)

// OIDCClient is the gateway's client at the identity provider.
type OIDCClient struct {
	Issuer, ClientID string
	ClientSecret     Secret
}

// GoogleClient is the gateway's client at Google and who may sign in with it (lower case).
type GoogleClient struct {
	ClientID       string
	ClientSecret   Secret
	AllowedDomains []string // GOOGLE_ALLOWED_DOMAINS: Google Workspace domains
	AllowedEmails  []string // GOOGLE_ALLOWED_EMAILS
	AdminEmails    []string // GOOGLE_ADMIN_EMAILS; never empty
}

// Config is the validated configuration.
type Config struct {
	Port                      int
	MetricsPort               int    // METRICS_PORT: the port of GET /metrics; 0 = no metrics listener
	DatabaseURL               Secret // may carry a password
	DatabaseMigrationURL      Secret // DATABASE_MIGRATION_URL: the address migrations use instead of DatabaseURL; the zero value when unset
	DatabasePassword          Secret // from PGPASSWORD_FILE; the zero value when unset
	DBPoolMax                 int32
	DBStatementTimeoutMS      int // 0: no limit
	PublicURL                 string
	AllowedHosts              []string
	TrustProxy                bool
	TrustProxyHops            int
	CookieSecure              bool
	SessionIdleHours          int         // a session unused this long ends (default 12)
	SessionMaxDays            int         // a session ends this long after sign-in, however active (default 30)
	SecretsKey                SecretBytes // 32 bytes
	SecretsKeyOld             SecretBytes // the zero value when unset
	OIDC                      *OIDCClient
	Google                    *GoogleClient // never together with OIDC
	OIDCLoginGroup            string
	OIDCAdminGroup            string
	OIDCMaxLoginAgeDays       int // OIDC_MAX_LOGIN_AGE_DAYS: tokens stop working this long after a person's last sign-in; 0 = not set
	OIDCScopes                string
	OIDCGroupsClaim           string
	OIDCSubjectClaim          string // OIDC_SUBJECT_CLAIM: the ID token claim stored as the person's subject, default sub
	LoginLinks                string // "auto" | "off"
	MCPOAuth                  string // MCP_OAUTH: "auto" (the gateway is the OAuth server of its /mcp) | "off"
	MCPOAuthCIMD              string // MCP_OAUTH_CIMD: "on" (a client_id may be a metadata document URL) | "off"; only with MCP_OAUTH=auto
	AllowEEDowngrade          bool   // ALLOW_EE_DOWNGRADE: start although the database carries the enterprise edition's restrictions
	OAuthMaxSessionDays       int    // OAUTH_MAX_SESSION_DAYS: the longest life of an OAuth chain from consent (default 30)
	SyncIntervalHours         int
	SyncMaxTools              int
	CallLogRetentionDays      int
	AuditRetentionDays        int // 0: the audit log is kept for good
	UpstreamMaxResponseBytes  int
	UpstreamDenyPrivate       bool
	UpstreamWatch             bool // UPSTREAM_WATCH: on (default) | off; the leader follows tools.listChanged upstreams
	MCPMaxBodyBytes           int
	MCPMaxConcurrentPerUser   int    // a person's call_tool calls in flight; 0 = no cap
	APITokenMaxDays           int    // the longest (and default) lifetime of a new API token, in days
	Embedder                  string // "local" | "openai-compatible"
	EmbedderURL               string
	EmbedderModel             string
	ModelDir                  string
	EmbedConcurrency          int     // EMBED_CONCURRENCY: texts embedded at once (1-16); default min(GOMAXPROCS, 4)
	EmbedIndexConcurrency     int     // EMBED_INDEX_CONCURRENCY: of them, documents being indexed (1..max(1, EMBED_CONCURRENCY-1)); default 1
	SearchMinSimilarity       float64 // SEARCH_MIN_SIMILARITY: the floor of tool search
	SearchSkillsMinSimilarity float64 // SEARCH_SKILLS_MIN_SIMILARITY: the floor of artifact search (skills, subagents)
	ArtifactContentChecks     string  // ARTIFACT_CONTENT_CHECKS: "warn" (findings are shown) | "block" (a high finding refuses a version)
	ExpectEdition             string  // EXPECT_EDITION: "core" | "ee"; "" = any (judged by the entry point, which knows the edition)
	LogLevel                  string
}

var (
	scopeSplit = regexp.MustCompile(`[\s,]+`)
	logLevels  = []string{"fatal", "error", "warn", "info", "debug", "trace", "silent"}
)

// Load validates env (an empty value counts as unset) and returns the configuration, or an *Error
// naming every bad variable in declaration order. readFile serves the NAME_FILE variables.
func Load(env map[string]string, readFile func(string) (string, error)) (Config, error) {
	set := make(map[string]string, len(env))
	for k, v := range env {
		if v != "" {
			set[k] = v
		}
	}
	var c issues
	var cfg Config

	cfg.Port = portVar(set, &c)
	cfg.MetricsPort = intVar(set, "METRICS_PORT", 0, 1, 65535, &c)
	if cfg.MetricsPort != 0 && cfg.MetricsPort == cfg.Port {
		c.add("METRICS_PORT", "must differ from PORT")
	}
	cfg.DatabaseURL = NewSecret(requiredVar(set, "DATABASE_URL", &c))
	cfg.DatabaseMigrationURL = NewSecret(set["DATABASE_MIGRATION_URL"])
	if pw, ok := fromFile(set, "PGPASSWORD", readFile, &c); ok {
		cfg.DatabasePassword = NewSecret(pw)
	}
	cfg.DBPoolMax = int32(intVar(set, "DB_POOL_MAX", 10, 2, 200, &c)) //nolint:gosec // G115: intVar holds the value to 2..200
	cfg.DBStatementTimeoutMS = intVar(set, "DB_STATEMENT_TIMEOUT_MS", 0, 0, 3600000, &c)
	cfg.PublicURL = urlVar(set, "PUBLIC_URL", true, &c)
	for _, h := range strings.Split(set["ALLOWED_HOSTS"], ",") {
		if h = kernel.JSTrim(h); h != "" {
			cfg.AllowedHosts = append(cfg.AllowedHosts, h)
		}
	}
	cfg.TrustProxy = boolVar(set, "TRUST_PROXY", false, &c)
	cfg.TrustProxyHops = intVar(set, "TRUST_PROXY_HOPS", 1, 1, 5, &c)
	cfg.CookieSecure = boolVar(set, "COOKIE_SECURE", true, &c)
	loadSessionLifetimes(set, &cfg, &c)

	loadKeys(set, readFile, &cfg, &c)
	loadOIDC(set, readFile, &cfg, &c)
	loadGoogle(set, readFile, &cfg, &c)
	cfg.LoginLinks = loginLinksVar(set, cfg.HasSignInProvider(), &c)
	cfg.MCPOAuth = mcpOAuthVar(set, &c)
	cfg.MCPOAuthCIMD = mcpOAuthCIMDVar(set, &c)
	cfg.AllowEEDowngrade = allowEEDowngradeVar(set, &c)
	cfg.OAuthMaxSessionDays = intVar(set, "OAUTH_MAX_SESSION_DAYS", 30, 1, 365, &c)

	cfg.SyncIntervalHours = intVar(set, "SYNC_INTERVAL_HOURS", 6, 1, maxSyncIntervalHours, &c)
	cfg.SyncMaxTools = intVar(set, "SYNC_MAX_TOOLS", 2000, 1, 100000, &c)
	cfg.CallLogRetentionDays = intVar(set, "CALL_LOG_RETENTION_DAYS", 90, 1, 0, &c)
	cfg.AuditRetentionDays = intVar(set, "AUDIT_RETENTION_DAYS", 0, 1, maxAuditRetentionDays, &c)
	cfg.UpstreamMaxResponseBytes = intVar(set, "UPSTREAM_MAX_RESPONSE_BYTES", defaultUpstreamMaxResponseSize, 1, 0, &c)
	cfg.UpstreamDenyPrivate = boolVar(set, "UPSTREAM_DENY_PRIVATE", false, &c)
	cfg.UpstreamWatch = upstreamWatchVar(set, &c)
	cfg.MCPMaxBodyBytes = intVar(set, "MCP_MAX_BODY_BYTES", defaultMCPMaxBodyBytes, 1, 0, &c)
	cfg.MCPMaxConcurrentPerUser = intVar(set, "MCP_MAX_CONCURRENT_PER_USER", defaultMCPMaxConcurrentPerUser, 0, maxMCPMaxConcurrentPerUser, &c)
	cfg.APITokenMaxDays = intVar(set, "API_TOKEN_MAX_DAYS", 90, 1, 3650, &c)

	cfg.Embedder = enumVar(set, "EMBEDDER", "local", []string{"local", "openai-compatible"}, &c)
	cfg.EmbedderURL = urlVar(set, "EMBEDDER_URL", false, &c)
	cfg.EmbedderModel = set["EMBEDDER_MODEL"]
	if cfg.Embedder == "openai-compatible" {
		if cfg.EmbedderURL == "" && set["EMBEDDER_URL"] == "" {
			c.add("EMBEDDER_URL", "required when EMBEDDER is openai-compatible")
		}
		if cfg.EmbedderModel == "" {
			c.add("EMBEDDER_MODEL", "required when EMBEDDER is openai-compatible")
		}
	}
	cfg.ModelDir = stringVar(set, "MODEL_DIR", "/app/models")
	cfg.EmbedConcurrency = intVar(set, "EMBED_CONCURRENCY", min(runtime.GOMAXPROCS(0), defaultEmbedConcurrencyCap), 1, maxEmbedConcurrency, &c)
	// Indexing may take all slots but one, so a search always finds one free; one slot is shared.
	cfg.EmbedIndexConcurrency = intVar(set, "EMBED_INDEX_CONCURRENCY", 1, 1, max(1, cfg.EmbedConcurrency-1), &c)
	cfg.SearchMinSimilarity = floatVar(set, "SEARCH_MIN_SIMILARITY", defaultSearchMinSimilarity, 0, 1, &c)
	cfg.SearchSkillsMinSimilarity = floatVar(set, "SEARCH_SKILLS_MIN_SIMILARITY", defaultSearchSkillsMinSimilarity, 0, 1, &c)
	cfg.ArtifactContentChecks = enumVar(set, "ARTIFACT_CONTENT_CHECKS", "warn", []string{"warn", "block"}, &c)
	cfg.ExpectEdition = enumVar(set, "EXPECT_EDITION", "", []string{"core", "ee"}, &c)
	cfg.LogLevel = enumVar(set, "LOG_LEVEL", "info", logLevels, &c)

	if len(c.list) > 0 {
		return Config{}, &Error{Issues: c.list}
	}
	return cfg, nil
}

// Port is PORT alone, by the rule Load applies (default 3000; an empty value counts as unset), for
// `mcp-registry healthcheck`, which reads no other variable: a container whose other settings are
// broken is reported by the probe failing to connect, not by the probe refusing to run.
func Port(env map[string]string) (int, error) {
	set := map[string]string{}
	if v := env["PORT"]; v != "" {
		set["PORT"] = v
	}
	var c issues
	p := portVar(set, &c)
	if len(c.list) > 0 {
		return 0, &Error{Issues: c.list}
	}
	return p, nil
}

func portVar(set map[string]string, c *issues) int {
	return intVar(set, "PORT", 3000, 1, 65535, c)
}

// loadKeys handles SECRETS_KEY and SECRETS_KEY_OLD, each also through its _FILE variable.
func loadKeys(set map[string]string, readFile func(string) (string, error), cfg *Config, c *issues) {
	name, suffix := "SECRETS_KEY", ""
	raw, fromFileOK := fromFile(set, "SECRETS_KEY", readFile, c)
	_, hasFile := set["SECRETS_KEY_FILE"]
	switch {
	case fromFileOK:
		name, suffix = "SECRETS_KEY_FILE", " (the file "+set["SECRETS_KEY_FILE"]+")"
	case hasFile:
		// The file variable is already reported; do not add a second line about the key.
	default:
		v, ok := set["SECRETS_KEY"]
		if !ok {
			c.add("SECRETS_KEY", "required (or SECRETS_KEY_FILE); base64 of 32 bytes, e.g. openssl rand -base64 32")
		}
		raw = v
	}
	var key []byte
	if raw != "" {
		k, ok := decodeKey(raw)
		if !ok {
			c.add(name, "must be base64 of exactly 32 bytes (openssl rand -base64 32)"+suffix)
		} else {
			key, cfg.SecretsKey = k, NewSecretBytes(k)
		}
	}
	name, suffix = "SECRETS_KEY_OLD", ""
	old, given := fromFile(set, "SECRETS_KEY_OLD", readFile, c)
	if path, hasFile := set["SECRETS_KEY_OLD_FILE"]; hasFile {
		// A file that could not be read is already reported.
		name, suffix = "SECRETS_KEY_OLD_FILE", " (the file "+path+")"
	} else {
		old, given = set["SECRETS_KEY_OLD"]
	}
	if given {
		k, valid := decodeKey(old)
		switch {
		case !valid:
			c.add(name, "must be base64 of exactly 32 bytes (openssl rand -base64 32)"+suffix)
		case key != nil && bytes.Equal(k, key):
			c.add(name, "must differ from SECRETS_KEY"+suffix)
		default:
			cfg.SecretsKeyOld = NewSecretBytes(k)
		}
	}
}

// decodeKey accepts only canonical padded base64 of exactly 32 bytes.
func decodeKey(s string) ([]byte, bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != secretsKeyBytes || base64.StdEncoding.EncodeToString(b) != s {
		return nil, false
	}
	return b, true
}

// loadOIDC: all of OIDC_ISSUER, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET (OIDC_CLIENT_SECRET_FILE counts as
// the secret) or none; the group policy and
// the claim keep their defaults without a provider. OIDC_SCOPES must include openid only when at
// least one OIDC_* client variable is set (so one pass reports everything for a half-set provider).
func loadOIDC(set map[string]string, readFile func(string) (string, error), cfg *Config, c *issues) {
	names := []string{"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET"}
	secret, fileOK := fromFile(set, "OIDC_CLIENT_SECRET", readFile, c)
	_, secretGiven := set["OIDC_CLIENT_SECRET_FILE"]
	if !fileOK && !secretGiven {
		secret = set["OIDC_CLIENT_SECRET"]
	}
	given := 0
	for _, n := range names {
		if _, ok := set[n]; ok || (n == "OIDC_CLIENT_SECRET" && secretGiven) {
			given++
		}
	}
	issuer := urlVar(set, "OIDC_ISSUER", false, c)
	if given > 0 && given < len(names) {
		for _, n := range names {
			if _, ok := set[n]; !ok && (n != "OIDC_CLIENT_SECRET" || !secretGiven) {
				c.add(n, "required when another OIDC_* variable is set (all three or none)")
			}
		}
	}
	if given == len(names) && !hasIssue(c, "OIDC_ISSUER") {
		cfg.OIDC = &OIDCClient{Issuer: issuer, ClientID: set["OIDC_CLIENT_ID"], ClientSecret: NewSecret(secret)}
	}
	cfg.OIDCLoginGroup = stringVar(set, "OIDC_LOGIN_GROUP", "mcp-users")
	cfg.OIDCAdminGroup = stringVar(set, "OIDC_ADMIN_GROUP", "mcp-admins")
	cfg.OIDCMaxLoginAgeDays = intVar(set, "OIDC_MAX_LOGIN_AGE_DAYS", 0, 1, 3650, c)

	var scopes []string
	for _, s := range scopeSplit.Split(stringVar(set, "OIDC_SCOPES", defaultOIDCScopes), -1) {
		if s != "" && !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	if given > 0 && !slices.Contains(scopes, "openid") {
		c.add("OIDC_SCOPES", "must include openid")
	}
	cfg.OIDCScopes = strings.Join(scopes, " ")
	cfg.OIDCGroupsClaim = stringVar(set, "OIDC_GROUPS_CLAIM", "groups")
	cfg.OIDCSubjectClaim = strings.TrimSpace(stringVar(set, "OIDC_SUBJECT_CLAIM", "sub"))
	if cfg.OIDCSubjectClaim == "" {
		cfg.OIDCSubjectClaim = "sub"
	}
}

// HasSignInProvider reports whether people sign in through a provider (OIDC or Google), so that
// one-time links are not the only way in.
func (c Config) HasSignInProvider() bool { return c.OIDC != nil || c.Google != nil }

// googleVars are the variables of the Google sign-in, in the order they are reported.
var googleVars = []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_CLIENT_SECRET_FILE", "GOOGLE_ADMIN_EMAILS", "GOOGLE_ALLOWED_DOMAINS", "GOOGLE_ALLOWED_EMAILS"}

// loadGoogle: with any GOOGLE_* variable the client and GOOGLE_ADMIN_EMAILS are required, so an
// install never starts without an admin or open to every Google account. An identity provider is the
// only source of people (owner decision of 2026-12-23): OIDC_* and GOOGLE_* together are refused.
func loadGoogle(set map[string]string, readFile func(string) (string, error), cfg *Config, c *issues) {
	if !slices.ContainsFunc(googleVars, func(n string) bool { _, ok := set[n]; return ok }) {
		return
	}
	for _, n := range []string{"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_CLIENT_SECRET_FILE"} {
		if _, ok := set[n]; ok {
			c.add("GOOGLE_CLIENT_ID", "cannot be used together with OIDC_*: with an identity provider it is the only way to sign in")
			break
		}
	}
	secret, fileOK := fromFile(set, "GOOGLE_CLIENT_SECRET", readFile, c)
	if _, given := set["GOOGLE_CLIENT_SECRET_FILE"]; !given && !fileOK {
		secret = requiredVar(set, "GOOGLE_CLIENT_SECRET", c)
	}
	google := &GoogleClient{
		ClientID:       requiredVar(set, "GOOGLE_CLIENT_ID", c),
		ClientSecret:   NewSecret(secret),
		AdminEmails:    listVar(set, "GOOGLE_ADMIN_EMAILS", isEmail, "must be email addresses separated by commas", c),
		AllowedDomains: listVar(set, "GOOGLE_ALLOWED_DOMAINS", isWorkspaceDomain, "must be Google Workspace domains separated by commas (company.com); name gmail.com people in GOOGLE_ALLOWED_EMAILS", c),
		AllowedEmails:  listVar(set, "GOOGLE_ALLOWED_EMAILS", isEmail, "must be email addresses separated by commas", c),
	}
	if len(google.AdminEmails) == 0 && !hasIssue(c, "GOOGLE_ADMIN_EMAILS") {
		c.add("GOOGLE_ADMIN_EMAILS", "required with the Google sign-in: the addresses of the admins")
	}
	cfg.Google = google
}

// listVar reads a list separated by commas or spaces, in lower case and without repeats; an entry
// valid refuses is reported once, without its value.
func listVar(set map[string]string, name string, valid func(string) bool, problem string, c *issues) []string {
	var out []string
	for _, s := range scopeSplit.Split(strings.ToLower(set[name]), -1) {
		switch {
		case s == "" || slices.Contains(out, s):
		case !valid(s):
			c.add(name, problem)
			return nil
		default:
			out = append(out, s)
		}
	}
	return out
}

func isEmail(s string) bool {
	user, host, ok := strings.Cut(s, "@")
	return ok && user != "" && isDomain(host)
}

func isDomain(s string) bool {
	return strings.Contains(s, ".") && !strings.ContainsAny(s, "@*/:") && !strings.HasPrefix(s, ".") && !strings.HasSuffix(s, ".")
}

// isWorkspaceDomain also refuses the domains of personal accounts, for which Google states no
// hosted domain: the entry would let nobody in.
func isWorkspaceDomain(s string) bool {
	return isDomain(s) && s != "gmail.com" && s != "googlemail.com"
}

// loginLinksVar: LOGIN_LINKS is auto (default) or off; off needs a provider, or nobody could sign in.
func loginLinksVar(set map[string]string, hasProvider bool, c *issues) string {
	v, ok := set["LOGIN_LINKS"]
	if !ok || v == "auto" {
		return "auto"
	}
	if v != "off" {
		c.add("LOGIN_LINKS", "must be auto or off")
		return "auto"
	}
	if !hasProvider {
		// The text is pinned by the compatibility suite; the Google sign-in serves as well.
		c.add("LOGIN_LINKS", "LOGIN_LINKS=off needs OIDC: nobody could sign in")
	}
	return v
}

// mcpOAuthVar: MCP_OAUTH is auto (default) or off, exactly, as LOGIN_LINKS.
func mcpOAuthVar(set map[string]string, c *issues) string {
	v, ok := set["MCP_OAUTH"]
	if !ok || v == "auto" {
		return "auto"
	}
	if v != "off" {
		c.add("MCP_OAUTH", "must be auto or off")
		return "auto"
	}
	return v
}

// mcpOAuthCIMDVar: MCP_OAUTH_CIMD is on (default) or off, exactly; it means nothing with MCP_OAUTH=off.
func mcpOAuthCIMDVar(set map[string]string, c *issues) string {
	v, ok := set["MCP_OAUTH_CIMD"]
	if !ok || v == "on" {
		return "on"
	}
	if v != "off" {
		c.add("MCP_OAUTH_CIMD", "must be on or off")
		return "on"
	}
	return v
}

// upstreamWatchVar: UPSTREAM_WATCH is on (default) or off, exactly (design Part H).
func upstreamWatchVar(set map[string]string, c *issues) bool {
	switch v, ok := set["UPSTREAM_WATCH"]; {
	case !ok || v == "" || v == "on":
		return true
	case v == "off":
		return false
	}
	c.add("UPSTREAM_WATCH", "must be on or off")
	return true
}

// allowEEDowngradeVar: ALLOW_EE_DOWNGRADE is exactly true or false; empty or not set is false.
func allowEEDowngradeVar(set map[string]string, c *issues) bool {
	switch set["ALLOW_EE_DOWNGRADE"] {
	case "", "false":
		return false
	case "true":
		return true
	}
	c.add("ALLOW_EE_DOWNGRADE", "must be true or false")
	return false
}

func hasIssue(c *issues, name string) bool {
	return slices.ContainsFunc(c.list, func(i Issue) bool { return i.Name == name })
}

func stringVar(set map[string]string, name, fallback string) string {
	if v, ok := set[name]; ok {
		return v
	}
	return fallback
}

func requiredVar(set map[string]string, name string, c *issues) string {
	v, ok := set[name]
	if !ok {
		c.add(name, "required")
	}
	return v
}

// urlVar cleans the value as zod's z.url() does (JavaScript trim, then tab, CR and LF removed
// anywhere), stores the cleaned value, and requires a scheme, a host and a port of at most 65535.
// Requiring a host is deliberately stricter than the TypeScript server, which also accepts
// hostless forms (mailto:a@b, file:///x, http:example.com): they cannot give a working gateway.
// An unset optional variable yields "".
func urlVar(set map[string]string, name string, required bool, c *issues) string {
	v, ok := set[name]
	if !ok {
		if required {
			c.add(name, "required; an absolute URL such as https://example.com")
		}
		return ""
	}
	v = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(kernel.JSTrim(v))
	u, err := url.Parse(v)
	if err == nil && u.Scheme != "" && u.Hostname() != "" {
		if p := u.Port(); p == "" {
			return v
		} else if n, perr := strconv.Atoi(p); perr == nil && n <= 65535 {
			return v
		}
	}
	c.add(name, "must be an absolute URL with a scheme, a host and a port of at most 65535, such as https://example.com")
	return ""
}

func boolVar(set map[string]string, name string, fallback bool, c *issues) bool {
	switch set[name] {
	case "":
		return fallback
	case "true":
		return true
	case "false":
		return false
	}
	c.add(name, "must be true or false")
	return fallback
}

func enumVar(set map[string]string, name, fallback string, allowed []string, c *issues) string {
	v, ok := set[name]
	if !ok {
		return fallback
	}
	if !slices.Contains(allowed, v) {
		c.add(name, "must be one of: "+strings.Join(allowed, ", "))
		return fallback
	}
	return v
}

// loadSessionLifetimes handles SESSION_IDLE_HOURS and SESSION_MAX_DAYS; the idle time may not exceed
// the absolute limit (the idle limit would then never apply).
func loadSessionLifetimes(set map[string]string, cfg *Config, c *issues) {
	before := len(c.list)
	cfg.SessionIdleHours = intVar(set, "SESSION_IDLE_HOURS", 12, 1, 720, c)
	cfg.SessionMaxDays = intVar(set, "SESSION_MAX_DAYS", 30, 1, 365, c)
	if len(c.list) == before && cfg.SessionIdleHours > cfg.SessionMaxDays*24 {
		c.add("SESSION_IDLE_HOURS", fmt.Sprintf("must not exceed SESSION_MAX_DAYS (%d days = %d hours)", cfg.SessionMaxDays, cfg.SessionMaxDays*24))
	}
}

// intVar parses like z.coerce.number().int(): JavaScript Number() syntax, finite, a safe integer,
// then the bounds. maximum <= 0 means no upper bound.
func intVar(set map[string]string, name string, fallback, minimum, maximum int, c *issues) int {
	v, ok := set[name]
	if !ok {
		return fallback
	}
	f, valid := kernel.JSNumber(v)
	if !valid || f != math.Trunc(f) || math.Abs(f) > maxSafeInteger || f < float64(minimum) || (maximum > 0 && f > float64(maximum)) {
		if maximum > 0 {
			c.add(name, fmt.Sprintf("must be an integer from %d to %d", minimum, maximum))
		} else {
			c.add(name, fmt.Sprintf("must be an integer of at least %d", minimum))
		}
		return fallback
	}
	return int(f)
}

func floatVar(set map[string]string, name string, fallback, minimum, maximum float64, c *issues) float64 {
	v, ok := set[name]
	if !ok {
		return fallback
	}
	f, valid := kernel.JSNumber(v)
	if !valid || math.IsInf(f, 0) || f < minimum || f > maximum {
		c.add(name, fmt.Sprintf("must be a number from %g to %g", minimum, maximum))
		return fallback
	}
	return f
}
