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
// file without a record would look like the user's own. What was at the path is replaced in one step.
// left is a file of ours that is of no use any more and could not be deleted, "" as a rule.
func Install(dir, slug, ext, text string, m Manifest, e Entry) (left string, err error) {
	if err := checkSlug(slug); err != nil {
		return "", err
	}
	if err := kit.MkdirAll(dir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, slug+ext)
	tmp, ours, err := kit.WriteTemp(path, []byte(text))
	if err != nil {
		return "", err
	}
	old, err := keep(path)
	if err != nil {
		return "", errors.Join(err, kit.Remove(tmp))
	}
	old.ours = ours
	if err := os.Rename(tmp, path); err != nil {
		return "", errors.Join(err, old.back(), kit.Remove(tmp))
	}
	was, had := m.Subagents[slug]
	m.Subagents[slug] = e
	if err := WriteManifest(dir, m); err != nil {
		delete(m.Subagents, slug)
		if had {
			m.Subagents[slug] = was
		}
		return "", errors.Join(err, old.back())
	}
	return old.drop(), nil
}

// Uninstall removes the file of slug, which may be gone already, and its record, from m and from
// dir's manifest: both or neither. left is as for Install.
func Uninstall(dir, slug, ext string, m Manifest) (left string, err error) {
	if err := checkSlug(slug); err != nil {
		return "", err
	}
	was, had := m.Subagents[slug]
	if !had {
		return "", nil
	}
	old := kept{path: filepath.Join(dir, slug+ext)}
	if err := old.move(); err != nil {
		return "", err
	}
	delete(m.Subagents, slug)
	if err := WriteManifest(dir, m); err != nil {
		m.Subagents[slug] = was
		return "", errors.Join(err, old.back())
	}
	return old.drop(), nil
}

// kept is a file or a link that was at path and is kept as name until the change is recorded. It is
// never read: a file nobody can read can be replaced as well.
type kept struct {
	path, name string      // name is "" when nothing was at path
	ours       fs.FileInfo // what we put at path
}

// hardLink is replaced in tests by one of a file system without links.
var hardLink = os.Link

// keep gives what is at path a second name, so that path is never without a file; only where that
// cannot be done is it moved. A directory is refused: nothing replaces it.
func keep(path string) (kept, error) {
	k := kept{path: path}
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return k, err
	}
	if st.IsDir() {
		return k, fmt.Errorf("%s is a directory", path)
	}
	k.name = kit.TempName(path)
	if st.Mode()&fs.ModeSymlink != 0 {
		// Some systems link to the target instead.
		var to string
		if to, err = os.Readlink(path); err == nil {
			err = os.Symlink(to, k.name)
		}
	} else {
		err = hardLink(path, k.name)
	}
	if err != nil {
		err = k.move()
	}
	return k, err
}

// move takes what is at path away from there.
func (k *kept) move() error {
	k.name = kit.TempName(k.path)
	err := os.Rename(k.path, k.name)
	if err != nil {
		k.name = ""
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// back puts at path what was there. What another process has put there in the meantime stays.
func (k *kept) back() error {
	st, err := os.Lstat(k.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if k.name == "" {
			return nil
		}
		return os.Rename(k.name, k.path)
	case err != nil:
		return err
	case k.ours == nil || !os.SameFile(st, k.ours):
		// Not ours: another process's, or the old one, not replaced yet.
		return k.forget()
	case k.name == "":
		return os.Remove(k.path)
	}
	return os.Rename(k.name, k.path)
}

func (k *kept) forget() error {
	if k.name == "" {
		return nil
	}
	return kit.Remove(k.name)
}

// drop deletes what was kept: its name when that fails, as the change itself is made by then.
func (k *kept) drop() string {
	if k.forget() != nil {
		return k.name
	}
	return ""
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
