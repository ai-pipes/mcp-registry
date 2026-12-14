package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// Connection is where and how the CLI talks to a registry. The token is a secret: never printed.
type Connection struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// configPath is ${XDG_CONFIG_HOME:-<home>/.config}/skills-registry/config.json, on every OS (the
// TypeScript CLI's path).
func configPath(env *Env) (string, error) {
	base := env.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := env.homeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "skills-registry", "config.json"), nil
}

// loadConnection is SKILLS_REGISTRY_URL + SKILLS_REGISTRY_TOKEN when both are set (only one of
// them is a usage error), else the config file; nil, nil when there is neither (not logged in).
func loadConnection(env *Env) (*Connection, error) {
	u, token := env.Getenv("SKILLS_REGISTRY_URL"), env.Getenv("SKILLS_REGISTRY_TOKEN")
	if u != "" && token != "" {
		return &Connection{URL: u, Token: token}, nil
	}
	if u != "" || token != "" {
		return nil, usage.Errorf("set both SKILLS_REGISTRY_URL and SKILLS_REGISTRY_TOKEN, or neither")
	}
	path, err := configPath(env)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the user's own config file, at the fixed path under their config directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c, ok := parseConfig(b)
	if !ok {
		return nil, fmt.Errorf("invalid config file %s; run login again", path)
	}
	return c, nil
}

// parseConfig reads the keys url and token, both strings, as the TypeScript CLI's schema does.
// encoding/json matches field names (tags included) ignoring case, so the object is read as a map
// and only the exact keys count: {"URL": …} is not a config file.
func parseConfig(b []byte) (*Connection, bool) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return nil, false
	}
	var file struct {
		URL   *string `json:"url"`
		Token *string `json:"token"`
	}
	if json.Unmarshal(raw["url"], &file.URL) != nil || json.Unmarshal(raw["token"], &file.Token) != nil ||
		file.URL == nil || file.Token == nil {
		return nil, false
	}
	return &Connection{URL: *file.URL, Token: *file.Token}, true
}

// saveConnection writes the config as the TypeScript CLI did (2-space JSON and a newline):
// directory 0700, file 0600, also when they already existed.
func saveConnection(env *Env, c Connection) error {
	path, err := configPath(env)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: a directory needs its search bit; 0700 is owner-only
		return err
	}
	b, err := marshalIndent(c)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// marshalIndent is JSON.stringify(v, null, 2) + "\n": 2-space indent, no HTML escaping.
func marshalIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// deleteConnection removes the config file; false when there was none.
func deleteConnection(env *Env) (bool, error) {
	path, err := configPath(env)
	if err != nil {
		return false, err
	}
	err = os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// requireConnection is loadConnection, with "not logged in" a usage error.
func requireConnection(env *Env) (Connection, error) {
	c, err := loadConnection(env)
	if err != nil {
		return Connection{}, err
	}
	if c == nil {
		return Connection{}, usage.Errorf("not logged in: run skills-registry login <url>")
	}
	return *c, nil
}

// defaultPorts are the ports URL.href drops.
var defaultPorts = map[string]string{"http": "80", "https": "443"}

// normalizeServerURL checks a server URL given to login and normalises it as the TypeScript CLI's
// URL.href did, then drops trailing slashes: scheme and host lower-case, the scheme's default port
// dropped. Only http and https are accepted.
func normalizeServerURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme == "" && u.Host == "") {
		return "", usage.Errorf("invalid server URL %q", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", usage.Errorf("invalid server URL %q: use http:// or https://", raw)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", usage.Errorf("invalid server URL %q", raw)
	}
	if port := u.Port(); port != "" && port != defaultPorts[u.Scheme] {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// client is the registry client of a connection: the URL without its trailing slashes (C8), the
// token, this CLI's user agent and the environment's HTTP client.
func (e *Env) client(c Connection) *registry.Client {
	return registry.New(c.URL, c.Token, "skills-registry/"+e.Version, e.HTTP)
}
