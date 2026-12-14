package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// fakeMCP is the MCPService the meta-tools call; it records what they ask.
type fakeMCP struct {
	mu       sync.Mutex
	searches []artifacts.SearchQuery
	result   artifacts.SearchResult
	served   map[string]*artifacts.ArtifactView // by slug; absent: nil
	folders  []artifacts.FolderListing
	statuses []string
	files    map[string]fakeFile // by path
	gets     []string            // "<kind> <slug> <version> <path>" of every GetFile
	set      []artifacts.SkillSetEntry
	asked    []string // the slug of every ServedSkill
	err      error
}

type fakeFile struct {
	data  []byte
	entry artifacts.ManifestEntry
	err   error
}

func (f *fakeMCP) SearchArtifacts(_ context.Context, q artifacts.SearchQuery) (artifacts.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, q)
	return f.result, f.err
}

func (f *fakeMCP) ServedSkill(_ context.Context, _ artifacts.Principal, slug string) (*artifacts.ArtifactView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, slug)
	return f.served[slug], f.err
}

func (f *fakeMCP) SkillSetFor(_ context.Context, _ artifacts.Principal) ([]artifacts.SkillSetEntry, error) {
	return f.set, f.err
}

func (f *fakeMCP) ListFolders(_ context.Context, _ artifacts.Principal, status string) ([]artifacts.FolderListing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses = append(f.statuses, status)
	return f.folders, f.err
}

func (f *fakeMCP) GetFile(_ context.Context, _ artifacts.Principal, kind artifacts.Kind, slug string, version int, path string) ([]byte, artifacts.ManifestEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets = append(f.gets, string(kind)+" "+slug+" "+itoa(version)+" "+path)
	file, ok := f.files[path]
	if !ok {
		return nil, artifacts.ManifestEntry{}, kernel.NewDomainError(artifacts.CodeNotFound, `file "`+path+`" not found`)
	}
	return file.data, file.entry, file.err
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

var mcpAlice = identity.Principal{UserID: "alice"}

// call runs tools/call of name with the JSON arguments and returns the result (handled must be true).
func call(t *testing.T, m *arthttp.MCP, name, args string) string {
	t.Helper()
	var a map[string]json.RawMessage
	if args != "" {
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			t.Fatal(err)
		}
	}
	res, handled, err := m.MCPCallTool(context.Background(), mcpAlice, name, a)
	if err != nil || !handled {
		t.Fatalf("%s: handled %v, err %v", name, handled, err)
	}
	return string(res)
}

// failureText is the one text block of an isError result ("" when res is not one).
func failureText(t *testing.T, res string) string {
	t.Helper()
	var r struct {
		Content []struct{ Type, Text string } `json:"content"`
		IsError bool                          `json:"isError"`
	}
	if err := json.Unmarshal([]byte(res), &r); err != nil || !r.IsError || len(r.Content) != 1 {
		return ""
	}
	return r.Content[0].Text
}

// structured is structuredContent of a result, checked to equal its one text block.
func structured(t *testing.T, res string) string {
	t.Helper()
	var r struct {
		Content []struct{ Type, Text string } `json:"content"`
		SC      json.RawMessage               `json:"structuredContent"`
	}
	if err := json.Unmarshal([]byte(res), &r); err != nil || len(r.Content) != 1 || r.Content[0].Text != string(r.SC) {
		t.Fatalf("not a structured result: %s", res)
	}
	return string(r.SC)
}

func publishedSkill(slug string, version int, files ...artifacts.ManifestEntry) *artifacts.ArtifactView {
	return &artifacts.ArtifactView{
		Kind: artifacts.KindSkill, Slug: slug, FolderSlug: "team", FolderName: "Team",
		Name: slug, Description: "Does " + slug + ".", Status: artifacts.StatusActive,
		Current: &artifacts.VersionView{Number: version, State: artifacts.StatePublished, Name: slug, Description: "Does " + slug + ".", Files: files},
	}
}

func TestSearchSkillsRendersHits(t *testing.T) {
	svc := &fakeMCP{result: artifacts.SearchResult{Hits: []artifacts.ArtifactHit{
		{Artifact: *publishedSkill("pdf", 2), Score: 0.9},
		{Artifact: *publishedSkill("docx", 1), Score: 0.5},
	}}}
	// A pending version the search carries for REST is never shown over MCP.
	svc.result.Hits[0].Artifact.Pending = &artifacts.VersionView{Name: "pending name", Description: "pending <b>"}
	m := arthttp.NewMCP(svc, slog.Default())
	got := structured(t, call(t, m, "search_skills", `{"query":"pdf"}`))
	want := `{"results":[{"slug":"pdf","name":"pdf","description":"Does pdf.","folder":"team","score":0.9},{"slug":"docx","name":"docx","description":"Does docx.","folder":"team","score":0.5}]}`
	if got != want {
		t.Fatalf("results %s\nwant %s", got, want)
	}
	if len(svc.searches) != 1 || svc.searches[0].Limit != 10 || svc.searches[0].Query != "pdf" || svc.searches[0].FolderSlugs != nil || svc.searches[0].UserID != "alice" {
		t.Fatalf("searches %+v", svc.searches)
	}
	call(t, m, "search_skills", `{"query":"pdf","limit":3,"folders":["team","ops"]}`)
	if q := svc.searches[1]; q.Limit != 3 || strings.Join(q.FolderSlugs, ",") != "team,ops" {
		t.Fatalf("second search %+v", q)
	}
	res := call(t, m, "search_skills", `{"query":"pdf","limit":26}`)
	if text := failureText(t, res); !strings.HasPrefix(text, "Input validation error: Invalid arguments for tool search_skills: limit:") {
		t.Fatalf("limit 26: %s", res)
	}
	for _, bad := range []string{`{}`, `{"query":""}`, `{"query":"x","folders":[]}`, `{"query":"x","limit":0}`, `{"query":"x","folders":[""]}`} {
		if text := failureText(t, call(t, m, "search_skills", bad)); !strings.HasPrefix(text, "Input validation error: Invalid arguments for tool search_skills: ") {
			t.Errorf("%s: %q", bad, text)
		}
	}
	if len(svc.searches) != 2 {
		t.Fatalf("a refused input searched: %d", len(svc.searches))
	}
}

func TestSearchSkillsUnknownFolder(t *testing.T) {
	svc := &fakeMCP{result: artifacts.SearchResult{Hits: []artifacts.ArtifactHit{}, UnknownFolder: "h"}}
	m := arthttp.NewMCP(svc, slog.Default())
	res := call(t, m, "search_skills", `{"query":"pdf","folders":["team","h"]}`)
	if text := failureText(t, res); text != `Unknown folder "h". Call list_folders.` {
		t.Fatalf("%s", res)
	}
	// list_folders shows no archived folder, so to the agent an archived one is unknown too
	svc.result = artifacts.SearchResult{Hits: []artifacts.ArtifactHit{}, ArchivedFolder: "old"}
	res = call(t, m, "search_skills", `{"query":"pdf","folders":["old"]}`)
	if text := failureText(t, res); text != `Unknown folder "old". Call list_folders.` {
		t.Fatalf("%s", res)
	}
}

func TestGetSkillHiddenLooksMissing(t *testing.T) {
	m := arthttp.NewMCP(&fakeMCP{}, slog.Default()) // ServedSkill nil for every slug
	hidden := call(t, m, "get_skill", `{"slug":"hidden"}`)
	nope := call(t, m, "get_skill", `{"slug":"nope"}`)
	if nope != `{"content":[{"type":"text","text":"Skill \"nope\" not found."}],"isError":true}` {
		t.Fatalf("nope %s", nope)
	}
	if strings.ReplaceAll(hidden, "hidden", "nope") != nope {
		t.Fatalf("hidden %s differs from nope %s", hidden, nope)
	}
	// With a path, too, and without reading any file.
	svc := &fakeMCP{}
	m = arthttp.NewMCP(svc, slog.Default())
	if got := call(t, m, "get_skill", `{"slug":"nope","path":"a.md"}`); got != nope || len(svc.gets) != 0 {
		t.Fatalf("with path %s, gets %q", got, svc.gets)
	}
}

func TestGetSkillWithoutPath(t *testing.T) {
	svc := &fakeMCP{
		served: map[string]*artifacts.ArtifactView{"pdf": publishedSkill("pdf", 3,
			artifacts.ManifestEntry{Path: "SKILL.md", Size: 30},
			artifacts.ManifestEntry{Path: "ref/a.md", Size: 5},
			artifacts.ManifestEntry{Path: "logo.png", Size: 9, Binary: true},
		)},
		files: map[string]fakeFile{"SKILL.md": {data: []byte("---\nname: pdf\n---\n<b>Use</b> \u2028")}},
	}
	svc.served["pdf"].Pending = &artifacts.VersionView{Name: "draft"}
	m := arthttp.NewMCP(svc, slog.Default())
	res := call(t, m, "get_skill", `{"slug":"pdf"}`)
	want := `{"slug":"pdf","version":3,"name":"pdf","description":"Does pdf.","folder":"team","skillMd":"---\nname: pdf\n---\n<b>Use</b> ` + "\u2028" + `","files":[{"path":"ref/a.md","size":5},{"path":"logo.png","size":9}]}`
	if got := structured(t, res); got != want {
		t.Fatalf("get_skill %s\nwant %s", got, want)
	}
	if strings.Join(svc.gets, ";") != "skill pdf 3 SKILL.md" {
		t.Fatalf("gets %q", svc.gets)
	}
}

func TestGetSkillFile(t *testing.T) {
	svc := &fakeMCP{
		served: map[string]*artifacts.ArtifactView{"pdf": publishedSkill("pdf", 4,
			artifacts.ManifestEntry{Path: "SKILL.md"}, artifacts.ManifestEntry{Path: "ref/a.md"}, artifacts.ManifestEntry{Path: "logo.png"},
		)},
		files: map[string]fakeFile{
			"ref/a.md": {data: []byte("text <&> \u2028"), entry: artifacts.ManifestEntry{Path: "ref/a.md", Size: 12}},
			"logo.png": {data: []byte{0, 1}, entry: artifacts.ManifestEntry{Path: "logo.png", Size: 2048, Binary: true}},
			"../x":     {err: kernel.NewDomainError("invalid_path", `path contains "." or ".." segment`)},
		},
	}
	m := arthttp.NewMCP(svc, slog.Default())
	text := call(t, m, "get_skill", `{"slug":"pdf","path":"ref/a.md"}`)
	if text != `{"content":[{"type":"text","text":"text <&> `+"\u2028"+`"}]}` {
		t.Errorf("text %s", text)
	}
	for _, c := range []struct{ path, want string }{
		{"logo.png", "Binary file, 2048 bytes. Available only in the web UI."},
		{"../x", `Invalid path "../x": path contains "." or ".." segment.`},
		{"missing.md", `File "missing.md" not found in skill "pdf".`},
	} {
		if got := failureText(t, call(t, m, "get_skill", `{"slug":"pdf","path":"`+c.path+`"}`)); got != c.want {
			t.Errorf("%s: %q, want %q", c.path, got, c.want)
		}
	}
	if got := strings.Join(svc.gets, ";"); got != "skill pdf 4 ref/a.md;skill pdf 4 logo.png;skill pdf 4 ../x;skill pdf 4 missing.md" {
		t.Errorf("gets %q", got)
	}
	// A file of the version vanishing with its skill (not found for a path the version lists) is
	// the skill not found.
	svc.served["pdf"].Current.Files = append(svc.served["pdf"].Current.Files, artifacts.ManifestEntry{Path: "gone.md"})
	if got := failureText(t, call(t, m, "get_skill", `{"slug":"pdf","path":"gone.md"}`)); got != `Skill "pdf" not found.` {
		t.Errorf("gone %q", got)
	}
}

func TestListFoldersCountsSkills(t *testing.T) {
	svc := &fakeMCP{folders: []artifacts.FolderListing{{
		FolderView: artifacts.FolderView{Slug: "team", Name: "Team", Description: "Our <team>."},
		Counts: map[artifacts.Kind]artifacts.FolderCounts{
			artifacts.KindSkill:    {Active: 3, Archived: 7},
			artifacts.KindSubagent: {Active: 5},
		},
	}}}
	m := arthttp.NewMCP(svc, slog.Default())
	got := structured(t, call(t, m, "list_folders", ``))
	if got != `{"folders":[{"slug":"team","name":"Team","description":"Our <team>.","skills":3}]}` {
		t.Fatalf("%s", got)
	}
	if strings.Join(svc.statuses, ",") != "active" {
		t.Fatalf("statuses %q", svc.statuses)
	}
	svc.folders = nil
	if got := structured(t, call(t, m, "list_folders", `{}`)); got != `{"folders":[]}` {
		t.Fatalf("empty %s", got)
	}
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func TestMCPSurfaceShare(t *testing.T) {
	m := arthttp.NewMCP(&fakeMCP{}, slog.Default())
	var names []string
	units := 0
	for _, def := range m.MCPTools() {
		var b bytes.Buffer
		if err := json.Compact(&b, def); err != nil {
			t.Fatal(err)
		}
		var head struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(def, &head)
		names = append(names, head.Name)
		units += utf16Len(b.String())
	}
	if strings.Join(names, ",") != "search_skills,list_folders,get_skill" {
		t.Fatalf("names %v", names)
	}
	if units >= 2800 {
		t.Errorf("tool definitions take %d UTF-16 units", units)
	}
	if n := utf16Len(m.MCPInstructions()); n >= 400 {
		t.Errorf("instructions take %d UTF-16 units", n)
	}
	if m.MCPInstructions() != "Skills: before a task that needs specialized knowledge, a project convention or a repeatable process, call search_skills with a short description of the task; if a result fits, call get_skill with its slug and follow its SKILL.md (load other files only when SKILL.md says so, with get_skill(slug, path)). list_folders gives folder slugs to narrow search_skills." {
		t.Errorf("instructions %q", m.MCPInstructions())
	}
	// A name that is not one of its tools is not handled.
	if _, handled, err := m.MCPCallTool(context.Background(), mcpAlice, "call_tool", nil); handled || err != nil {
		t.Errorf("call_tool handled %v %v", handled, err)
	}
}

// TestMCPToolDefinitions pins the definitions: the texts of skills-registry's tools.ts and the
// schemas as zod 4 renders them, in the gateway's key order.
func TestMCPToolDefinitions(t *testing.T) {
	m := arthttp.NewMCP(&fakeMCP{}, slog.Default())
	const schema = `"$schema":"https://json-schema.org/draft/2020-12/schema"`
	want := []string{
		`{"name":"search_skills","description":"Search the user's skill library. Returns only skills that passed a relevance threshold, best first, with slug, name, description, folder and a score from 0 to 1 (1 = top match by both keyword and meaning, up to 0.5 = matched by one of them). An empty list means no skill fits. Optional folders (slugs from list_folders) limits the search to those folders.",` +
			`"inputSchema":{"type":"object",` + schema + `,"properties":{"query":{"type":"string","minLength":1,"maxLength":500},"limit":{"default":10,"type":"integer","minimum":1,"maximum":25},"folders":{"minItems":1,"maxItems":20,"type":"array","items":{"type":"string","minLength":1,"maxLength":64}}},"required":["query"]},` +
			`"annotations":{"readOnlyHint":true},` +
			`"outputSchema":{` + schema + `,"type":"object","properties":{"results":{"type":"array","items":{"type":"object","properties":{"slug":{"type":"string"},"name":{"type":"string"},"description":{"type":"string"},"folder":{"type":"string"},"score":{"type":"number"}},"required":["slug","name","description","folder","score"],"additionalProperties":false}}},"required":["results"],"additionalProperties":false}}`,
		`{"name":"list_folders","description":"List the active folders that group the user's skills by topic or project: slug, name, description and number of skills. Use the slugs as search_skills folders when the task clearly belongs to some of them.",` +
			`"inputSchema":{"type":"object",` + schema + `,"properties":{}},` +
			`"annotations":{"readOnlyHint":true},` +
			`"outputSchema":{` + schema + `,"type":"object","properties":{"folders":{"type":"array","items":{"type":"object","properties":{"slug":{"type":"string"},"name":{"type":"string"},"description":{"type":"string"},"skills":{"type":"number"}},"required":["slug","name","description","skills"],"additionalProperties":false}}},"required":["folders"],"additionalProperties":false}}`,
		`{"name":"get_skill","description":"Get the latest version of a skill. Without path returns SKILL.md and the list of other files. With path returns that text file.",` +
			`"inputSchema":{"type":"object",` + schema + `,"properties":{"slug":{"type":"string"},"path":{"type":"string"}},"required":["slug"]},` +
			`"annotations":{"readOnlyHint":true}}`,
	}
	defs := m.MCPTools()
	if len(defs) != len(want) {
		t.Fatalf("%d definitions", len(defs))
	}
	for i, def := range defs {
		var b bytes.Buffer
		if err := json.Compact(&b, def); err != nil {
			t.Fatal(err)
		}
		if b.String() != want[i] {
			t.Errorf("definition %d:\n%s\nwant\n%s", i, b.String(), want[i])
		}
	}
}

func TestToolsAskOnlyForSkills(t *testing.T) {
	svc := &fakeMCP{result: artifacts.SearchResult{Hits: []artifacts.ArtifactHit{}}}
	m := arthttp.NewMCP(svc, slog.Default())
	for _, args := range []string{`{"query":"a"}`, `{"query":"b","limit":25}`, `{"query":"c","folders":["team"]}`} {
		call(t, m, "search_skills", args)
	}
	call(t, m, "list_folders", `{}`)
	call(t, m, "get_skill", `{"slug":"pdf"}`)
	if len(svc.searches) != 3 {
		t.Fatalf("searches %d", len(svc.searches))
	}
	for _, q := range svc.searches {
		if q.Kind != artifacts.KindSkill {
			t.Errorf("search of kind %q", q.Kind)
		}
	}
}

// TestToolErrorsAreReturned: an unexpected error is the gateway's to answer ("Internal error." and
// the mcp tool failed record), so the tools return it as it is.
func TestToolErrorsAreReturned(t *testing.T) {
	boom := errors.New("db down")
	svc := &fakeMCP{err: boom}
	m := arthttp.NewMCP(svc, slog.Default())
	for _, c := range []struct{ name, args string }{
		{"search_skills", `{"query":"a"}`}, {"list_folders", `{}`}, {"get_skill", `{"slug":"pdf"}`},
	} {
		var a map[string]json.RawMessage
		_ = json.Unmarshal([]byte(c.args), &a)
		if _, handled, err := m.MCPCallTool(context.Background(), mcpAlice, c.name, a); !handled || !errors.Is(err, boom) {
			t.Errorf("%s: handled %v err %v", c.name, handled, err)
		}
	}
	// A file read that fails unexpectedly, too.
	svc = &fakeMCP{
		served: map[string]*artifacts.ArtifactView{"pdf": publishedSkill("pdf", 1, artifacts.ManifestEntry{Path: "SKILL.md"})},
		files:  map[string]fakeFile{"SKILL.md": {err: boom}, "a.md": {err: boom}},
	}
	m = arthttp.NewMCP(svc, slog.Default())
	for _, args := range []string{`{"slug":"pdf"}`, `{"slug":"pdf","path":"a.md"}`} {
		var a map[string]json.RawMessage
		_ = json.Unmarshal([]byte(args), &a)
		if _, _, err := m.MCPCallTool(context.Background(), mcpAlice, "get_skill", a); !errors.Is(err, boom) {
			t.Errorf("%s: err %v", args, err)
		}
	}
}

// A served view whose Current is nil (nothing published) is answered as a missing skill, with the
// same literal and without reading a file.
func TestGetSkillWithoutCurrentLooksMissing(t *testing.T) {
	unpublished := publishedSkill("draft", 1)
	unpublished.Current = nil
	unpublished.Pending = &artifacts.VersionView{Number: 1, State: artifacts.StatePending, Name: "draft"}
	svc := &fakeMCP{served: map[string]*artifacts.ArtifactView{"draft": unpublished}}
	m := arthttp.NewMCP(svc, slog.Default())
	const want = `{"content":[{"type":"text","text":"Skill \"draft\" not found."}],"isError":true}`
	for _, args := range []string{`{"slug":"draft"}`, `{"slug":"draft","path":"SKILL.md"}`} {
		if got := call(t, m, "get_skill", args); got != want {
			t.Errorf("%s: %s", args, got)
		}
	}
	if len(svc.gets) != 0 {
		t.Fatalf("files read: %q", svc.gets)
	}
}

// search_skills keeps only published skills, even when the module answers another kind or an
// artifact without a current version.
func TestSearchSkillsDropsWhatIsNotAPublishedSkill(t *testing.T) {
	subagent := *publishedSkill("reviewer", 1)
	subagent.Kind = artifacts.KindSubagent
	unpublished := *publishedSkill("draft", 1)
	unpublished.Current = nil
	svc := &fakeMCP{result: artifacts.SearchResult{Hits: []artifacts.ArtifactHit{
		{Artifact: subagent, Score: 0.9},
		{Artifact: unpublished, Score: 0.8},
		{Artifact: *publishedSkill("pdf", 2), Score: 0.5},
	}}}
	m := arthttp.NewMCP(svc, slog.Default())
	got := structured(t, call(t, m, "search_skills", `{"query":"x"}`))
	if want := `{"results":[{"slug":"pdf","name":"pdf","description":"Does pdf.","folder":"team","score":0.5}]}`; got != want {
		t.Fatalf("results %s\nwant %s", got, want)
	}
}

// get_skill checks its input with the reference's zod wording before asking for anything.
func TestGetSkillValidatesItsInput(t *testing.T) {
	const head = "Input validation error: Invalid arguments for tool get_skill: "
	svc := &fakeMCP{served: map[string]*artifacts.ArtifactView{"pdf": publishedSkill("pdf", 1)}}
	m := arthttp.NewMCP(svc, slog.Default())
	for _, c := range []struct{ args, want string }{
		{`{}`, head + "slug: Invalid input: expected string, received undefined"},
		{`{"slug":5}`, head + "slug: Invalid input: expected string, received number"},
		{`{"slug":"pdf","path":null}`, head + "path: Invalid input: expected string, received null"},
		{`{"slug":5,"path":null}`, head + "slug: Invalid input: expected string, received number, path: Invalid input: expected string, received null"},
	} {
		if got := failureText(t, call(t, m, "get_skill", c.args)); got != c.want {
			t.Errorf("%s: %q\nwant %q", c.args, got, c.want)
		}
	}
	if len(svc.gets) != 0 {
		t.Fatalf("files read: %q", svc.gets)
	}
}
