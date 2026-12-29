package subagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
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

// Target is a coding agent subagents are installed for: its agents directory in a project
// (relative to the working directory) and globally (relative to home), with '/', the extension and
// the renderer of its file format. Each agents directory has its own manifest.
type Target struct {
	ID, Name, Project, Global, Ext string
	Render                         func(v View, mcpServer string) (string, error)
	// OwnModel is what the agent does when a subagent names a model, which its file leaves out; ""
	// when the file has it.
	OwnModel string
	// Refusal is why the agent cannot take a subagent, nil when it can.
	Refusal func(v View) error
	// Late: added when scripts already used '*'.
	Late bool
	// ProjectNote is what the user has to know after an install into a project.
	ProjectNote string
}

const configuredModel = "uses its configured model"

// Targets are the coding agents subagents are installed for; the first is the default.
var Targets = []Target{
	{ID: "claude-code", Name: "Claude Code", Project: ".claude/agents", Global: ".claude/agents", Ext: ".md", Render: Render},
	{ID: "opencode", Name: "OpenCode", Project: ".opencode/agents", Global: ".config/opencode/agents", Ext: ".md", Render: RenderOpenCode, OwnModel: configuredModel},
	{
		ID: "codex", Name: "Codex", Project: ".codex/agents", Global: ".codex/agents", Ext: ".toml", Render: RenderCodex, OwnModel: configuredModel,
		Refusal: CodexRefusal, Late: true, ProjectNote: "Codex reads .codex/agents only in a project you trust",
	},
	{
		ID: "cursor", Name: "Cursor", Project: ".cursor/agents", Global: ".cursor/agents", Ext: ".md", Render: RenderCursor, OwnModel: "runs it on the model of the agent that starts it",
		Refusal: CursorRefusal, Late: true,
	},
}

// Dir is the target's agents directory under cwd, or home when global.
func (t Target) Dir(cwd, home string, global bool) string {
	if global {
		return filepath.Join(home, filepath.FromSlash(t.Global))
	}
	return filepath.Join(cwd, filepath.FromSlash(t.Project))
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
	if !kit.IsSlug(slug) {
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
	if v < 1 || v > kit.MaxSafeInteger || v != math.Trunc(v) {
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
	b, err := kit.EncodeJSON(m)
	if err != nil {
		return err
	}
	return writeAtomic(dir, ManifestName, b)
}

// Install writes the file of slug and its record e, in m and in dir's manifest: both or neither. A
// file without a record would look like the user's own.
func Install(dir, slug, ext, text string, m Manifest, e Entry) error {
	if err := checkSlug(slug); err != nil {
		return err
	}
	old, err := setAside(dir, slug+ext)
	if err != nil {
		return err
	}
	if err := WriteFile(dir, slug, ext, text); err != nil {
		return errors.Join(err, old.back())
	}
	was, had := m.Subagents[slug]
	m.Subagents[slug] = e
	if err := WriteManifest(dir, m); err != nil {
		delete(m.Subagents, slug)
		if had {
			m.Subagents[slug] = was
		}
		return errors.Join(err, old.back())
	}
	old.drop()
	return nil
}

// Uninstall removes the file of slug, which may be gone already, and its record, from m and from
// dir's manifest: both or neither.
func Uninstall(dir, slug, ext string, m Manifest) error {
	if err := checkSlug(slug); err != nil {
		return err
	}
	was, had := m.Subagents[slug]
	if !had {
		return nil
	}
	old, err := setAside(dir, slug+ext)
	if err != nil {
		return err
	}
	delete(m.Subagents, slug)
	if err := WriteManifest(dir, m); err != nil {
		m.Subagents[slug] = was
		return errors.Join(err, old.back())
	}
	old.drop()
	return nil
}

// aside is what was at path, moved to kept in a temporary directory next to it; kept is "" when
// nothing was moved. It is moved, not read: a file nobody can read can be replaced as well.
type aside struct{ path, kept string }

// setAside moves dir/name away. A directory stays: nothing replaces it.
func setAside(dir, name string) (aside, error) {
	a := aside{path: filepath.Join(dir, name)}
	st, err := os.Lstat(a.path)
	if errors.Is(err, fs.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if st.IsDir() {
		return a, fmt.Errorf("%s is a directory", a.path)
	}
	tmp, err := kit.MkdirTemp(dir, name)
	if err != nil {
		return a, err
	}
	a.kept = filepath.Join(tmp, name)
	if err := os.Rename(a.path, a.kept); err != nil {
		return a, errors.Join(err, os.Remove(tmp))
	}
	return a, nil
}

// back undoes setAside, and removes what was written in the meantime.
func (a aside) back() error {
	if a.kept == "" {
		if err := os.Remove(a.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.Rename(a.kept, a.path); err != nil {
		return err // names where the file is
	}
	return os.Remove(filepath.Dir(a.kept))
}

// drop deletes what was moved away. The change is made by then, so a failure here is not one of it.
func (a aside) drop() {
	if a.kept != "" {
		_ = os.Remove(a.kept)
		_ = os.Remove(filepath.Dir(a.kept))
	}
}

// WriteFile writes <slug><ext> in dir through a temporary file, creating dir.
func WriteFile(dir, slug, ext, text string) error {
	if err := checkSlug(slug); err != nil {
		return err
	}
	return writeAtomic(dir, slug+ext, []byte(text))
}

// writeAtomic writes dir/name with kit's write policy (a temporary file in dir renamed into place,
// 0666 less the umask, as the TypeScript CLI's writeFile made the subagent file and the manifest),
// creating dir.
func writeAtomic(dir, name string, b []byte) error {
	if err := kit.MkdirAll(dir); err != nil {
		return err
	}
	return kit.WriteFile(filepath.Join(dir, name), b)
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

// Inspect tells whether dir/<slug><ext> is ours: an entry of m from server whose sha256 equals the
// file's. The entry is returned for Ours. A symlink is never followed (it is Foreign).
func Inspect(dir, slug, ext, server string, m Manifest) (State, Entry, error) {
	if err := checkSlug(slug); err != nil {
		return Absent, Entry{}, err
	}
	p := filepath.Join(dir, slug+ext)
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
	b, err := os.ReadFile(p) //nolint:gosec // G304: <checked slug><ext> in the agents directory, a regular file
	if err != nil {
		return Absent, Entry{}, err
	}
	if kit.SHA256Hex(b) != entry.SHA256 {
		return Foreign, Entry{}, nil
	}
	return Ours, entry, nil
}
