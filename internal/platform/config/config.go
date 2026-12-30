// Package config loads and validates the process environment. It reads neither os.Environ nor
// files itself: the entry point passes the environment and a file reader.
package config

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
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
	// The longest CALL_TOKEN_AUDIENCE, bytes.
	maxCallTokenAudienceBytes = 512
	defaultCallTokenResource  = "mcp"
	// maxSafeInteger is 2^53-1, JavaScript's Number.MAX_SAFE_INTEGER.
	maxSafeInteger = 1<<53 - 1
)

var (
	// resourceURN is the audience of a resource's call tokens: its id in the registry.
	resourceURN    = regexp.MustCompile(`^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	errResourceKey = errors.New("not a PKCS#8 PEM Ed25519 or P-256 private key")
)

// OIDCClient is the gateway's client at the identity provider.
type OIDCClient struct {
	Issuer, ClientID string
	ClientSecret     Secret
}

// CallTokenTrust is the agents registry whose call tokens /mcp accepts. Issuer and Audience are
// compared byte for byte with a token's iss and aud. ResourceName is the name of this gateway's
// resource in the agents registry, the prefix of the sections in a token's scope.
type CallTokenTrust struct {
	Issuer, Audience, JWKSURL, ResourceName string
	// RegistryURL is where the gateway reaches the registry to publish its sections
	// (CALL_TOKEN_REGISTRY_URL, the Issuer by default).
	RegistryURL string
	// ResourceKey is the private key of the gateway's resource, as PEM (ParseResourceKey); unset:
	// no sections are published.
	ResourceKey Secret
}

// Config is the validated configuration.
type Config struct {
	Port                     int
	MetricsPort              int    // METRICS_PORT: the port of GET /metrics; 0 = no metrics listener
	DatabaseURL              Secret // may carry a password
	DatabaseMigrationURL     Secret // DATABASE_MIGRATION_URL: the address migrations use instead of DatabaseURL; the zero value when unset
	DatabasePassword         Secret // from PGPASSWORD_FILE; the zero value when unset
	DBPoolMax                int32
	DBStatementTimeoutMS     int // 0: no limit
	PublicURL                string
	AllowedHosts             []string
	TrustProxy               bool
	TrustProxyHops           int
	CookieSecure             bool
	SessionIdleHours         int         // a session unused this long ends (default 12)
	SessionMaxDays           int         // a session ends this long after sign-in, however active (default 30)
	SecretsKey               SecretBytes // 32 bytes
	SecretsKeyOld            SecretBytes // the zero value when unset
	OIDC                     *OIDCClient
	OIDCLoginGroup           string
	OIDCAdminGroup           string
	OIDCMaxLoginAgeDays      int // OIDC_MAX_LOGIN_AGE_DAYS: tokens stop working this long after a person's last sign-in; 0 = not set
	OIDCScopes               string
	OIDCGroupsClaim          string
	OIDCSubjectClaim         string          // OIDC_SUBJECT_CLAIM: the ID token claim stored as the person's subject, default sub
	CallTokens               *CallTokenTrust // nil unless CALL_TOKEN_ISSUER and CALL_TOKEN_AUDIENCE are both set
	CallTokenOnBehalf        bool            // CALL_TOKEN_ON_BEHALF: "on" | "off" (default); calls on behalf of a person
	LoginLinks               string          // "auto" | "off"
	MCPOAuth                 string          // MCP_OAUTH: "auto" (the gateway is the OAuth server of its /mcp) | "off"
	MCPOAuthCIMD             string          // MCP_OAUTH_CIMD: "on" (a client_id may be a metadata document URL) | "off"; only with MCP_OAUTH=auto
	AllowEEDowngrade         bool            // ALLOW_EE_DOWNGRADE: start although the database carries the enterprise edition's restrictions
	OAuthMaxSessionDays      int             // OAUTH_MAX_SESSION_DAYS: the longest life of an OAuth chain from consent (default 30)
	SyncIntervalHours        int
	SyncMaxTools             int
	CallLogRetentionDays     int
	AuditRetentionDays       int // 0: the audit log is kept for good
	UpstreamMaxResponseBytes int
	UpstreamDenyPrivate      bool
	// A2AAllowedHosts (A2A_ALLOWED_HOSTS): the hosts of agents an a2a server may be on over http
	// or at a private address; none by default. It has no exported field, so no JSON form.
	A2AAllowedHosts kernel.AgentHosts `json:"-"`
	// BridgePresenceFromIAT (BRIDGE_PRESENCE_FROM_IAT): "on" | "off" (default).
	BridgePresenceFromIAT     bool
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
	scopeSplit   = regexp.MustCompile(`[\s,]+`)
	resourceName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	logLevels    = []string{"fatal", "error", "warn", "info", "debug", "trace", "silent"}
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
	loadCallTokens(set, readFile, &cfg, &c)
	cfg.CallTokenOnBehalf = enumOnOff(set, "CALL_TOKEN_ON_BEHALF", &c)
	cfg.LoginLinks = loginLinksVar(set, cfg.OIDC != nil, &c)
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
	cfg.A2AAllowedHosts = agentHostsVar(set, "A2A_ALLOWED_HOSTS", &c)
	cfg.BridgePresenceFromIAT = enumOnOff(set, "BRIDGE_PRESENCE_FROM_IAT", &c)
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

// loadCallTokens: CALL_TOKEN_ISSUER and CALL_TOKEN_AUDIENCE, both or neither; CALL_TOKEN_JWKS_URL
// only beside the issuer, whose /.well-known/jwks.json it defaults to; CALL_TOKEN_RESOURCE_NAME
// only beside the issuer too, default mcp.
func loadCallTokens(set map[string]string, readFile func(string) (string, error), cfg *Config, c *issues) {
	before := len(c.list)
	_, issuerGiven := set["CALL_TOKEN_ISSUER"]
	audience, audienceGiven := set["CALL_TOKEN_AUDIENCE"]
	audience = kernel.JSTrim(audience)
	keyPath, keyGiven := set["CALL_TOKEN_RESOURCE_KEY_FILE"]

	issuer := callTokenURLVar(set, "CALL_TOKEN_ISSUER", c)
	if !issuerGiven && audienceGiven {
		c.add("CALL_TOKEN_ISSUER", "required when CALL_TOKEN_AUDIENCE is set (both or neither)")
	}
	switch {
	case !audienceGiven:
		if issuerGiven {
			c.add("CALL_TOKEN_AUDIENCE", "required when CALL_TOKEN_ISSUER is set (both or neither)")
		}
	case audience == "" || len(audience) > maxCallTokenAudienceBytes:
		c.add("CALL_TOKEN_AUDIENCE", fmt.Sprintf("must be 1 to %d bytes", maxCallTokenAudienceBytes))
	case audience == issuer:
		c.add("CALL_TOKEN_AUDIENCE", "must not be CALL_TOKEN_ISSUER: that audience is the agents registry's own API")
	case keyGiven && issuerGiven && !resourceURN.MatchString(audience):
		c.add("CALL_TOKEN_AUDIENCE", "must be urn:uuid:<resource id> when CALL_TOKEN_RESOURCE_KEY_FILE is set")
	}
	jwks := callTokenURLVar(set, "CALL_TOKEN_JWKS_URL", c)
	if _, ok := set["CALL_TOKEN_JWKS_URL"]; ok && !issuerGiven {
		c.add("CALL_TOKEN_JWKS_URL", "needs CALL_TOKEN_ISSUER")
	}
	resource, resourceGiven := set["CALL_TOKEN_RESOURCE_NAME"]
	switch {
	case !resourceGiven:
		resource = defaultCallTokenResource
	case !issuerGiven:
		c.add("CALL_TOKEN_RESOURCE_NAME", "needs CALL_TOKEN_ISSUER")
	case !resourceName.MatchString(resource):
		c.add("CALL_TOKEN_RESOURCE_NAME", "must match "+resourceName.String())
	}
	var key Secret
	switch {
	case !keyGiven:
	case !issuerGiven:
		c.add("CALL_TOKEN_RESOURCE_KEY_FILE", "needs CALL_TOKEN_ISSUER")
	default:
		key = resourceKeyVar(keyPath, readFile, c)
	}
	registry := callTokenURLVar(set, "CALL_TOKEN_REGISTRY_URL", c)
	if _, ok := set["CALL_TOKEN_REGISTRY_URL"]; ok && !keyGiven {
		c.add("CALL_TOKEN_REGISTRY_URL", "needs CALL_TOKEN_RESOURCE_KEY_FILE")
	}

	if !issuerGiven || !audienceGiven || len(c.list) > before {
		return
	}
	if jwks == "" {
		jwks = issuer + "/.well-known/jwks.json"
	}
	if registry == "" {
		registry = issuer
	}
	cfg.CallTokens = &CallTokenTrust{
		Issuer: issuer, Audience: audience, JWKSURL: jwks, ResourceName: resource, RegistryURL: registry, ResourceKey: key,
	}
}

// enumOnOff is a switch "on" | "off", off by default. CALL_TOKEN_ON_BEHALF needs no
// CALL_TOKEN_ISSUER: a link made later uses it.
func enumOnOff(set map[string]string, name string, c *issues) bool {
	switch set[name] {
	case "", "off":
		return false
	case "on":
		return true
	}
	c.add(name, "must be on or off")
	return false
}

// agentHostsVar is a list of hosts of agents; the message quotes nothing of the value.
func agentHostsVar(set map[string]string, name string, c *issues) kernel.AgentHosts {
	hosts, err := kernel.ParseAgentHosts(set[name])
	if err != nil {
		c.add(name, "must be a comma-separated list of host or host:port entries")
	}
	return hosts
}

// resourceKeyVar reads CALL_TOKEN_RESOURCE_KEY_FILE. There is no variant without _FILE: a PEM
// does not travel well through a variable, so only the file is read.
func resourceKeyVar(path string, readFile func(string) (string, error), c *issues) Secret {
	text, ok := fromFile(map[string]string{"CALL_TOKEN_RESOURCE_KEY_FILE": path}, "CALL_TOKEN_RESOURCE_KEY", readFile, c)
	if !ok {
		return Secret{}
	}
	key := NewSecret(text)
	if _, err := ParseResourceKey(key); err != nil {
		c.add("CALL_TOKEN_RESOURCE_KEY_FILE", "must be a PKCS#8 PEM Ed25519 or P-256 private key (the file "+path+")")
		return Secret{}
	}
	return key
}

// ReadResourceKey reads the resource's private key from the file at path outside Load, for a
// command that needs nothing else of the configuration. The refusals are Load's: an Issue named
// CALL_TOKEN_RESOURCE_KEY_FILE that names the path, never the content.
func ReadResourceKey(path string, readFile func(string) (string, error)) (Secret, error) {
	var c issues
	key := resourceKeyVar(path, readFile, &c)
	if len(c.list) > 0 {
		return Secret{}, c.list[0]
	}
	return key, nil
}

// ParseResourceKey reads CallTokenTrust.ResourceKey: one PEM block PRIVATE KEY (PKCS#8) holding an
// Ed25519 or ECDSA P-256 key. The error never quotes the value.
func ParseResourceKey(key Secret) (crypto.Signer, error) {
	block, rest := pem.Decode([]byte(key.Reveal()))
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errResourceKey
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errResourceKey
	}
	switch k := parsed.(type) {
	case ed25519.PrivateKey:
		return k, nil
	case *ecdsa.PrivateKey:
		if k.Curve == elliptic.P256() {
			return k, nil
		}
	}
	return nil, errResourceKey
}

// callTokenURLVar is urlVar for an address of the agents registry: https, or http on a loopback
// host, without credentials, query or fragment. The value is kept as given. The issuer is compared
// with iss byte for byte, and the registry trims every trailing slash from its iss, so an issuer
// ending in one is refused.
func callTokenURLVar(set map[string]string, name string, c *issues) string {
	v := urlVar(set, name, false, c)
	if v == "" {
		return ""
	}
	u, err := url.Parse(v)
	ok := err == nil && u.User == nil && !strings.ContainsAny(v, "?#") &&
		(u.Scheme == "https" || u.Scheme == "http" && slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, u.Hostname()))
	if name == "CALL_TOKEN_ISSUER" && strings.HasSuffix(v, "/") {
		ok = false
	}
	if !ok {
		msg := "must be https (http only on a loopback host), without credentials, query or fragment"
		if name == "CALL_TOKEN_ISSUER" {
			msg = "must be the agents registry's PUBLIC_BASE_URL without a trailing slash (the registry's iss claim), https (http only on a loopback host)"
		}
		c.add(name, msg)
		return ""
	}
	return v
}

// loginLinksVar: LOGIN_LINKS is auto (default) or off; off needs OIDC, or nobody could sign in.
func loginLinksVar(set map[string]string, hasOIDC bool, c *issues) string {
	v, ok := set["LOGIN_LINKS"]
	if !ok || v == "auto" {
		return "auto"
	}
	if v != "off" {
		c.add("LOGIN_LINKS", "must be auto or off")
		return "auto"
	}
	if !hasOIDC {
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
