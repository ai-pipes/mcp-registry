package subagent

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// ManifestName is the service file in an agents directory (no token in it).
const ManifestName = ".skills-registry.json"

// Entry records one installed subagent: the server it came from, its version, the sha256 of the
// rendered file, the MCP server name it was rendered for and its tools (nil, JSON null = all).
type Entry struct {
	Server    string   `json:"server"`
	Version   int      `json:"version"`
	SHA256    string   `json:"sha256"`
	MCPServer string   `json:"mcpServer"`
	Tools     []string `json:"tools"`
}

// Manifest is the ownership manifest of an agents directory: the TypeScript CLI's format.
type Manifest struct {
	Subagents map[string]Entry `json:"subagents"`
}

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER: the largest version zod accepted.
const maxSafeInteger = 1<<53 - 1

// AgentsDir is <cwd or home>/.claude/agents.
func AgentsDir(cwd, home string, global bool) string {
	base := cwd
	if global {
		base = home
	}
	return filepath.Join(base, ".claude", "agents")
}

// CheckMCPServer refuses a --mcp-server name Claude Code would not accept: a usage error.
func CheckMCPServer(name string) error {
	if !mcpServerName.MatchString(name) {
		return usage.Errorf(`invalid --mcp-server "%s"`, name)
	}
	return nil
}

// checkSlug refuses a slug that is not kebab-case (it becomes a file name): a usage error.
func checkSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return usage.Errorf(`invalid subagent slug "%s"`, slug)
	}
	return nil
}

// ReadManifest is the manifest of dir; empty when the file is missing. A file that is not a valid
// manifest is an error, never read as empty: writing over it would drop every ownership record.
func ReadManifest(dir string) (Manifest, error) {
	p := filepath.Join(dir, ManifestName)
	b, err := os.ReadFile(p) //nolint:gosec // G304: the manifest of the agents directory the command works on
	if errors.Is(err, fs.ErrNotExist) {
		return Manifest{Subagents: map[string]Entry{}}, nil
	}
	if err != nil {
		return Manifest{}, err
	}
	m, ok := parseManifest(b)
	if !ok {
		return Manifest{}, fmt.Errorf("invalid %s; fix or delete it", p)
	}
	return m, nil
}

// parseManifest decodes a manifest as the TypeScript CLI's schema reads it: an object with
// subagents, an object of entries, each with the exactly-named keys server, sha256 and mcpServer
// (strings), version (an integer ≥ 1) and tools (null or a list of strings); other keys are
// ignored. encoding/json matches keys ignoring case, so objects are read as maps.
func parseManifest(b []byte) (Manifest, bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil || top == nil {
		return Manifest{}, false
	}
	var raw map[string]map[string]json.RawMessage
	if json.Unmarshal(top["subagents"], &raw) != nil || raw == nil {
		return Manifest{}, false
	}
	m := Manifest{Subagents: make(map[string]Entry, len(raw))}
	for slug, e := range raw {
		entry, ok := parseEntry(e)
		if !ok {
			return Manifest{}, false
		}
		m.Subagents[slug] = entry
	}
	return m, true
}

func parseEntry(e map[string]json.RawMessage) (Entry, bool) {
	var (
		server, sha, mcp *string
		version          *float64
		tools            []string
	)
	if e == nil || e["tools"] == nil ||
		json.Unmarshal(e["server"], &server) != nil || json.Unmarshal(e["sha256"], &sha) != nil ||
		json.Unmarshal(e["mcpServer"], &mcp) != nil || json.Unmarshal(e["version"], &version) != nil ||
		json.Unmarshal(e["tools"], &tools) != nil {
		return Entry{}, false
	}
	if server == nil || sha == nil || mcp == nil || version == nil {
		return Entry{}, false
	}
	v := *version
	if v < 1 || v > maxSafeInteger || v != math.Trunc(v) {
		return Entry{}, false
	}
	return Entry{Server: *server, Version: int(v), SHA256: *sha, MCPServer: *mcp, Tools: tools}, true
}

// WriteManifest writes m as JSON.stringify(m, null, 2) + "\n" (no HTML escaping) through a
// temporary file, creating dir.
func WriteManifest(dir string, m Manifest) error {
	if m.Subagents == nil {
		m.Subagents = map[string]Entry{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return err
	}
	return writeAtomic(dir, ManifestName, buf.Bytes())
}

// WriteFile writes <slug>.md in dir through a temporary file, creating dir.
func WriteFile(dir, slug, text string) error {
	if err := checkSlug(slug); err != nil {
		return err
	}
	return writeAtomic(dir, slug+".md", []byte(text))
}

// writeAtomic writes dir/name through a temporary file in dir renamed into place; the temporary
// file is removed when anything fails.
func writeAtomic(dir, name string, b []byte) (err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: the agents directory, readable like the project around it (the umask applies)
		return err
	}
	f, err := createTemp(dir, name)
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

// createTemp creates a new file .<name>.<random>.tmp in dir with mode 0666 less the umask, as the
// TypeScript CLI's writeFile made the subagent file and the manifest (os.CreateTemp makes 0600).
func createTemp(dir, name string) (*os.File, error) {
	for range 100 {
		var r [8]byte
		_, _ = rand.Read(r[:]) // never fails (crypto/rand)
		p := filepath.Join(dir, "."+name+"."+hex.EncodeToString(r[:])+".tmp")
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666) //nolint:gosec // G302/G304: a subagent file or the manifest, no secret in either, in the checked agents directory (the umask applies)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
	return nil, fmt.Errorf("cannot create a temporary file in %s", dir)
}

// State is what is at a subagent's path.
type State int

const (
	// Absent means no file is there.
	Absent State = iota
	// Foreign is a file written or edited by hand, recorded for another server, or not a regular file.
	Foreign
	// Ours is a regular file recorded for the server whose sha256 equals the recorded one.
	Ours
)

// Inspect tells whether dir/<slug>.md is ours: an entry of m from server whose sha256 equals the
// file's. The entry is returned for Ours. A symlink is never followed (it is Foreign).
func Inspect(dir, slug, server string, m Manifest) (State, Entry, error) {
	if err := checkSlug(slug); err != nil {
		return Absent, Entry{}, err
	}
	p := filepath.Join(dir, slug+".md")
	st, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Absent, Entry{}, nil
	}
	if err != nil {
		return Absent, Entry{}, err
	}
	if !st.Mode().IsRegular() {
		return Foreign, Entry{}, nil
	}
	entry, ok := m.Subagents[slug]
	if !ok || entry.Server != server {
		return Foreign, Entry{}, nil
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: <checked slug>.md in the agents directory, a regular file
	if err != nil {
		return Absent, Entry{}, err
	}
	if sha256Hex(b) != entry.SHA256 {
		return Foreign, Entry{}, nil
	}
	return Ours, entry, nil
}

// sha256Hex is the lower-case hex SHA-256 of b.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
