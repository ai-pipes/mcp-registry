package http_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
)

// served is one MCPServe answer.
type served struct {
	result string
	code   int
	msg    string
}

// serve runs method with the JSON params ("" = none) and fails the test on an unexpected error.
func serve(t *testing.T, m *arthttp.MCP, method, params string) served {
	t.Helper()
	var p map[string]json.RawMessage
	if params != "" {
		if err := json.Unmarshal([]byte(params), &p); err != nil {
			t.Fatal(err)
		}
	}
	res, code, msg, err := m.MCPServe(context.Background(), mcpAlice, method, p)
	if err != nil {
		t.Fatalf("%s %s: %v", method, params, err)
	}
	if code == 0 && !json.Valid(res) {
		t.Fatalf("%s %s: not JSON: %s", method, params, res)
	}
	return served{string(res), code, msg}
}

// hexOf stands for the stored sha256 of s: 64 lower-case hex digits, distinct for the short
// contents of these tests (hashing is the infra layer's; the methods only copy stored digests).
func hexOf(s string) string {
	h := hex.EncodeToString([]byte(s))
	return strings.Repeat("0", max(0, 64-len(h))) + h[:min(len(h), 64)]
}

func file(path, content string) artifacts.ManifestEntry {
	return artifacts.ManifestEntry{Path: path, SHA256: hexOf(content), Size: int64(len(content))}
}

// setEntry is a skill of the set in folder; files default to a SKILL.md of "# <slug>".
func setEntry(t *testing.T, folder, slug string, files ...artifacts.ManifestEntry) artifacts.SkillSetEntry {
	t.Helper()
	if len(files) == 0 {
		files = []artifacts.ManifestEntry{file("SKILL.md", "# "+slug)}
	}
	man, err := domain.NewManifest(files, "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	desc := "Does " + slug + "."
	return artifacts.SkillSetEntry{
		Slug: slug, FolderSlug: folder, FolderName: folder,
		Current: domain.Version{
			Number: 1, State: domain.StatePublished, Manifest: man,
			Parsed: domain.Parsed{Name: slug, Description: desc, Fields: map[string]any{"name": slug, "description": desc}},
		},
	}
}

// servedView is what ServedSkill gives for a published skill in folder.
func servedView(folder, slug string, version int, files ...artifacts.ManifestEntry) *artifacts.ArtifactView {
	v := publishedSkill(slug, version, files...)
	v.FolderSlug = folder
	v.Current.Fields = map[string]any{"name": slug, "description": v.Current.Description}
	return v
}

func TestSkillsMethodsAreDeclared(t *testing.T) {
	m := arthttp.NewMCP(&fakeMCP{}, slog.Default())
	if got := m.MCPMethods(); !slices.Equal(got, []string{"skills/list", "skills/get", "resources/list", "resources/templates/list", "resources/read"}) {
		t.Fatalf("methods %v", got)
	}
	caps := m.MCPCapabilities()
	if len(caps) != 1 || string(caps["resources"]) != `{"listChanged":false}` {
		t.Fatalf("capabilities %s", caps)
	}
	exts := m.MCPExtensions()
	if len(exts) != 1 || string(exts["io.modelcontextprotocol/skills"]) != `{}` {
		t.Fatalf("extensions %s", exts)
	}
}

func TestSkillsListServesTheSet(t *testing.T) {
	alpha := setEntry(t, "team", "alpha")
	zeta := setEntry(t, "general", "zeta", file("scripts/run.sh", "echo hi"), file("SKILL.md", "# zeta"))
	zeta.Current.Parsed.Fields["license"] = "MIT"
	zeta.Current.Parsed.Fields["metadata"] = map[string]any{"version": float64(2), "tags": []any{"ops", "<b>"}}
	// SkillSetFor orders by slug; the listing orders by folder, then slug.
	m := arthttp.NewMCP(&fakeMCP{set: []artifacts.SkillSetEntry{alpha, zeta}}, slog.Default())
	got := serve(t, m, "skills/list", "")
	want := `{"skills":[` +
		`{"uri":"skill://general/zeta/SKILL.md","frontmatter":{"description":"Does zeta.","license":"MIT","metadata":{"tags":["ops","<b>"],"version":2},"name":"zeta"},` +
		`"resources":[{"uri":"skill://general/zeta/SKILL.md","digest":"sha256:` + hexOf("# zeta") + `","size":6},` +
		`{"uri":"skill://general/zeta/scripts/run.sh","digest":"sha256:` + hexOf("echo hi") + `","size":7}]},` +
		`{"uri":"skill://team/alpha/SKILL.md","frontmatter":{"description":"Does alpha.","name":"alpha"},` +
		`"resources":[{"uri":"skill://team/alpha/SKILL.md","digest":"sha256:` + hexOf("# alpha") + `","size":7}]}]}`
	if got.code != 0 || got.result != want {
		t.Fatalf("skills/list %+v\nwant %s", got, want)
	}
	// An empty set is an empty list, not null.
	empty := arthttp.NewMCP(&fakeMCP{}, slog.Default())
	if got := serve(t, empty, "skills/list", `{}`); got.result != `{"skills":[]}` {
		t.Fatalf("empty %+v", got)
	}
}

func TestSkillsListPages(t *testing.T) {
	var set []artifacts.SkillSetEntry
	for i := range 120 {
		set = append(set, setEntry(t, "general", fmt.Sprintf("s%03d", i)))
	}
	m := arthttp.NewMCP(&fakeMCP{set: set}, slog.Default())
	type page struct {
		Skills     []struct{ URI string } `json:"skills"`
		NextCursor *string                `json:"nextCursor"`
	}
	read := func(params string) page {
		t.Helper()
		got := serve(t, m, "skills/list", params)
		var p page
		if got.code != 0 || json.Unmarshal([]byte(got.result), &p) != nil {
			t.Fatalf("%s: %+v", params, got)
		}
		return p
	}
	first := read(`{}`)
	if len(first.Skills) != 50 || first.Skills[0].URI != "skill://general/s000/SKILL.md" || first.NextCursor == nil || *first.NextCursor != "NTA" {
		t.Fatalf("first page: %d, next %v", len(first.Skills), first.NextCursor)
	}
	second := read(`{"cursor":"NTA"}`)
	if len(second.Skills) != 50 || second.Skills[0].URI != "skill://general/s050/SKILL.md" || second.NextCursor == nil || *second.NextCursor != base64.RawURLEncoding.EncodeToString([]byte("100")) {
		t.Fatalf("second page: %d, next %v", len(second.Skills), second.NextCursor)
	}
	third := read(`{"cursor":"` + *second.NextCursor + `"}`)
	if len(third.Skills) != 20 || third.Skills[19].URI != "skill://general/s119/SKILL.md" || third.NextCursor != nil {
		t.Fatalf("third page: %d, next %v", len(third.Skills), third.NextCursor)
	}

	if got := read(`{"cursor":null}`); len(got.Skills) != 50 || got.Skills[0].URI != "skill://general/s000/SKILL.md" {
		t.Fatalf("null cursor: %d", len(got.Skills))
	}
	enc := func(s string) string { return `"` + base64.RawURLEncoding.EncodeToString([]byte(s)) + `"` }
	for _, cursor := range []string{`"!!"`, `""`, `5`, enc("120"), enc("500"), enc("0"), enc("-50"), enc("050"), enc("+50"), enc("abc"), `"NTA="`} {
		for _, method := range []string{"skills/list", "resources/list"} {
			if got := serve(t, m, method, `{"cursor":`+cursor+`}`); got.code != -32602 || got.msg != "Invalid cursor" || got.result != "" {
				t.Errorf("%s cursor %s: %+v", method, cursor, got)
			}
		}
	}
}

// Review Focus 3: SkillSetFor already keeps only active, published skills the person sees; the
// methods render exactly what it returns, with no query per entry.
func TestSkillsListSkipsUnservable(t *testing.T) {
	svc := &fakeMCP{
		set: []artifacts.SkillSetEntry{setEntry(t, "general", "deploy"), setEntry(t, "team", "pdf")},
		served: map[string]*artifacts.ArtifactView{
			"deploy": servedView("other", "deploy", 9), "archived": servedView("general", "archived", 1),
		},
	}
	m := arthttp.NewMCP(svc, slog.Default())
	list := serve(t, m, "skills/list", "")
	resources := serve(t, m, "resources/list", "")
	for _, got := range []string{list.result, resources.result} {
		if strings.Count(got, `/SKILL.md"`) == 0 || strings.Contains(got, "archived") || strings.Contains(got, "other") {
			t.Errorf("rendered %s", got)
		}
	}
	if !strings.Contains(list.result, "skill://general/deploy/SKILL.md") || !strings.Contains(list.result, "skill://team/pdf/SKILL.md") {
		t.Errorf("list %s", list.result)
	}
	if len(svc.asked) != 0 || len(svc.gets) != 0 {
		t.Fatalf("per-entry reads: ServedSkill %q, GetFile %q", svc.asked, svc.gets)
	}
}

func TestSkillsGet(t *testing.T) {
	unpublished := servedView("general", "draft", 1)
	unpublished.Current = nil
	svc := &fakeMCP{
		set: []artifacts.SkillSetEntry{setEntry(t, "general", "deploy")},
		served: map[string]*artifacts.ArtifactView{
			"deploy":  servedView("general", "deploy", 2, file("scripts/run.sh", "echo"), file("SKILL.md", "# deploy")),
			"outside": servedView("team", "outside", 1, file("SKILL.md", "# outside")),
			"moved":   servedView("team", "moved", 1, file("SKILL.md", "# moved")),
			"draft":   unpublished,
			"reviewer": func() *artifacts.ArtifactView {
				v := servedView("general", "reviewer", 1, file("SKILL.md", "# reviewer"))
				v.Kind = artifacts.KindSubagent
				return v
			}(),
		},
	}
	m := arthttp.NewMCP(svc, slog.Default())
	got := serve(t, m, "skills/get", `{"uri":"skill://general/deploy/SKILL.md"}`)
	want := `{"skill":{"uri":"skill://general/deploy/SKILL.md","frontmatter":{"description":"Does deploy.","name":"deploy"},"resources":[` +
		`{"uri":"skill://general/deploy/SKILL.md","digest":"sha256:` + hexOf("# deploy") + `","size":8},` +
		`{"uri":"skill://general/deploy/scripts/run.sh","digest":"sha256:` + hexOf("echo") + `","size":4}]}}`
	if got.code != 0 || got.result != want {
		t.Fatalf("own skill %+v\nwant %s", got, want)
	}
	// A visible skill outside the person's set is served too (SEP: unlisted skills are served).
	if got := serve(t, m, "skills/get", `{"uri":"skill://team/outside/SKILL.md"}`); got.code != 0 || !strings.HasPrefix(got.result, `{"skill":{"uri":"skill://team/outside/SKILL.md",`) {
		t.Fatalf("outside the set %+v", got)
	}

	// Without stored fields the frontmatter is still an object with name and description.
	svc.served["outside"].Current.Fields = nil
	if got := serve(t, m, "skills/get", `{"uri":"skill://team/outside/SKILL.md"}`); !strings.Contains(got.result, `"frontmatter":{"description":"Does outside.","name":"outside"}`) {
		t.Fatalf("no fields %+v", got)
	}

	// Review Focus 2: every other case is the same error, byte for byte.
	for _, params := range []string{
		`{"uri":"skill://general/hidden/SKILL.md"}`,
		`{"uri":"skill://general/nope/SKILL.md"}`,
		`{"uri":"skill://general/reviewer/SKILL.md"}`, // a subagent's view: never served as a skill
		`{"uri":"skill://general/moved/SKILL.md"}`,    // the old folder after a move
		`{"uri":"skill://general/draft/SKILL.md"}`,    // nothing published
		`{"uri":"skill://general/deploy/other.md"}`,
		`{"uri":"skill://general/deploy/scripts/run.sh"}`,
		`{"uri":"skill://general/deploy/./SKILL.md"}`,
		`{"uri":"skill://general/deploy/%2E/SKILL.md"}`,
		`{"uri":"skill://general/deploy/../deploy/SKILL.md"}`,
		`{"uri":"skill://general/deploy/skill.md"}`,
		`{"uri":"skill://general/deploy"}`,
		`{"uri":"skill://general/Deploy/SKILL.md"}`,
		`{"uri":"https://general/deploy/SKILL.md"}`,
		`{"uri":5}`,
		`{"uri":null}`,
		`{}`,
		``,
	} {
		if got := serve(t, m, "skills/get", params); got != (served{"", -32602, "Unknown skill"}) {
			t.Errorf("%s: %+v", params, got)
		}
	}
}

// Review Focus 3: the published version is served, never the pending one the view may carry.
func TestPublishedVersionIsServedNotThePending(t *testing.T) {
	v := servedView("general", "deploy", 1, file("SKILL.md", "# v1"))
	v.Pending = &artifacts.VersionView{
		Number: 2, State: artifacts.StatePending, Name: "deploy", Description: "pending",
		Fields: map[string]any{"name": "deploy", "description": "pending"},
		Files:  []artifacts.ManifestEntry{file("SKILL.md", "# v2"), file("new.md", "new")},
	}
	svc := &fakeMCP{
		served: map[string]*artifacts.ArtifactView{"deploy": v},
		files:  map[string]fakeFile{"SKILL.md": {data: []byte("# v1"), entry: file("SKILL.md", "# v1")}},
	}
	m := arthttp.NewMCP(svc, slog.Default())
	got := serve(t, m, "skills/get", `{"uri":"skill://general/deploy/SKILL.md"}`)
	if !strings.Contains(got.result, hexOf("# v1")) || strings.Contains(got.result, hexOf("# v2")) || strings.Contains(got.result, "pending") || strings.Contains(got.result, "new.md") {
		t.Fatalf("skills/get %+v", got)
	}
	read := serve(t, m, "resources/read", `{"uri":"skill://general/deploy/SKILL.md"}`)
	if read.code != 0 || !strings.Contains(read.result, `"text":"# v1"`) {
		t.Fatalf("resources/read %+v", read)
	}
	if !slices.Equal(svc.gets, []string{"skill deploy 1 SKILL.md"}) {
		t.Fatalf("gets %q", svc.gets)
	}
	// A file only the pending version has is not a resource.
	if got := serve(t, m, "resources/read", `{"uri":"skill://general/deploy/new.md"}`); got != (served{"", -32602, "Resource not found"}) {
		t.Fatalf("pending file %+v", got)
	}
}

func TestResourcesRead(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0, 0xff}
	pngEntry := artifacts.ManifestEntry{Path: "img/logo.png", SHA256: hexOf(string(png)), Size: int64(len(png)), Binary: true}
	files := []artifacts.ManifestEntry{
		file("SKILL.md", "# Deploy <b>\n"), file("scripts/my file.sh", "echo \"hi\"\n"), pngEntry, file("docs/GUIDE.MD", "guide"), file("gone.md", "x"),
	}
	svc := &fakeMCP{
		served: map[string]*artifacts.ArtifactView{"deploy": servedView("general", "deploy", 4, files...)},
		files: map[string]fakeFile{
			"SKILL.md":           {data: []byte("# Deploy <b>\n"), entry: files[0]},
			"scripts/my file.sh": {data: []byte("echo \"hi\"\n"), entry: files[1]},
			"img/logo.png":       {data: png, entry: pngEntry},
			"docs/GUIDE.MD":      {data: []byte("guide"), entry: files[3]},
			// gone.md is listed but no longer readable: the skill changed between the two reads.
		},
	}
	var logs bytes.Buffer
	m := arthttp.NewMCP(svc, slog.New(slog.NewTextHandler(&logs, nil)))

	for _, c := range []struct{ uri, want string }{
		{"skill://general/deploy/SKILL.md", `{"contents":[{"uri":"skill://general/deploy/SKILL.md","mimeType":"text/markdown","text":"# Deploy <b>\n"}]}`},
		{"skill://general/deploy/scripts/my%20file.sh", `{"contents":[{"uri":"skill://general/deploy/scripts/my%20file.sh","mimeType":"text/plain","text":"echo \"hi\"\n"}]}`},
		{"skill://general/deploy/docs/GUIDE.MD", `{"contents":[{"uri":"skill://general/deploy/docs/GUIDE.MD","mimeType":"text/markdown","text":"guide"}]}`},
		{"skill://general/deploy/img/logo.png", `{"contents":[{"uri":"skill://general/deploy/img/logo.png","mimeType":"application/octet-stream","blob":"` + base64.StdEncoding.EncodeToString(png) + `"}]}`},
	} {
		uri, _ := json.Marshal(c.uri)
		if got := serve(t, m, "resources/read", `{"uri":`+string(uri)+`}`); got.code != 0 || got.result != c.want {
			t.Errorf("%s: %+v\nwant %s", c.uri, got, c.want)
		}
	}
	var blob struct {
		Contents []struct{ Blob string } `json:"contents"`
	}
	_ = json.Unmarshal([]byte(serve(t, m, "resources/read", `{"uri":"skill://general/deploy/img/logo.png"}`).result), &blob)
	if b, err := base64.StdEncoding.DecodeString(blob.Contents[0].Blob); err != nil || string(b) != string(png) {
		t.Fatalf("blob %v %v", b, err)
	}
	for _, g := range svc.gets {
		if !strings.HasPrefix(g, "skill deploy 4 ") {
			t.Fatalf("GetFile not pinned to the current version: %q", svc.gets)
		}
	}

	svc.gets = nil
	// Hidden and missing are one answer; so is anything else not served.
	for _, params := range []string{
		`{"uri":"skill://general/hidden/SKILL.md"}`,
		`{"uri":"skill://general/nope/SKILL.md"}`,
		`{"uri":"skill://team/deploy/SKILL.md"}`, // another folder
		`{"uri":"skill://general/deploy/missing.md"}`,
		`{"uri":"skill://general/deploy/skill.md"}`,
		`{"uri":"skill://general/deploy/../../etc/passwd"}`,
		`{"uri":"skill://general/deploy/%2E%2E/%2E%2E/etc/passwd"}`,
		`{"uri":"skill://general/deploy/scripts/..%2F..%2Fetc"}`,
		`{"uri":"skill://general/deploy/.%2FSKILL.md"}`,
		`{"uri":"skill://general/deploy/scripts\\my file.sh"}`,
		`{"uri":"skill://general/deploy/a%00.md"}`,
		`{"uri":"file:///etc/passwd"}`,
		`{"uri":5}`,
		`{}`,
		``,
	} {
		if got := serve(t, m, "resources/read", params); got != (served{"", -32602, "Resource not found"}) {
			t.Errorf("%s: %+v", params, got)
		}
	}
	if len(svc.gets) != 0 {
		t.Fatalf("files read for unserved URIs: %q", svc.gets)
	}
	// Listed, yet gone by the time it is read: the same answer.
	if got := serve(t, m, "resources/read", `{"uri":"skill://general/deploy/gone.md"}`); got != (served{"", -32602, "Resource not found"}) {
		t.Fatalf("gone %+v", got)
	}
	if got := logs.String(); strings.Count(got, "mcp skill changed while read") != 1 || !strings.Contains(got, "method=resources/read") || strings.Contains(got, "gone.md") {
		t.Fatalf("logs %q", got)
	}
}

func TestResourcesList(t *testing.T) {
	alpha := setEntry(t, "team", "alpha", file("SKILL.md", "# alpha <b>"), file("a.sh", "a"))
	m := arthttp.NewMCP(&fakeMCP{set: []artifacts.SkillSetEntry{alpha, setEntry(t, "general", "zeta")}}, slog.Default())
	got := serve(t, m, "resources/list", "")
	want := `{"resources":[` +
		`{"uri":"skill://general/zeta/SKILL.md","name":"zeta","description":"Does zeta.","mimeType":"text/markdown","size":6},` +
		`{"uri":"skill://team/alpha/SKILL.md","name":"alpha","description":"Does alpha.","mimeType":"text/markdown","size":11}]}`
	if got.code != 0 || got.result != want {
		t.Fatalf("resources/list %+v\nwant %s", got, want)
	}
	if got := serve(t, m, "resources/templates/list", `{"cursor":"x"}`); got != (served{`{"resourceTemplates":[]}`, 0, ""}) {
		t.Fatalf("templates %+v", got)
	}
}

func TestSkillsMethodErrorsAreReturned(t *testing.T) {
	boom := errors.New("boom")
	svc := &fakeMCP{err: boom, files: map[string]fakeFile{}}
	m := arthttp.NewMCP(svc, slog.Default())
	for _, c := range []struct{ method, params string }{
		{"skills/list", ""},
		{"resources/list", ""},
		{"skills/get", `{"uri":"skill://general/deploy/SKILL.md"}`},
		{"resources/read", `{"uri":"skill://general/deploy/SKILL.md"}`},
	} {
		var p map[string]json.RawMessage
		_ = json.Unmarshal([]byte(c.params), &p)
		if _, _, _, err := m.MCPServe(context.Background(), mcpAlice, c.method, p); !errors.Is(err, boom) {
			t.Errorf("%s: %v", c.method, err)
		}
	}
	// An unexpected error reading a served file is returned as well; invalid_path is one, since
	// the URI's path was checked before the read.
	for _, code := range []string{"unexpected_code", domain.CodeInvalidPath} {
		svc = &fakeMCP{
			served: map[string]*artifacts.ArtifactView{"deploy": servedView("general", "deploy", 1, file("SKILL.md", "x"))},
			files:  map[string]fakeFile{"SKILL.md": {err: kernel.NewDomainError(code, "x")}},
		}
		m = arthttp.NewMCP(svc, slog.Default())
		p := map[string]json.RawMessage{"uri": json.RawMessage(`"skill://general/deploy/SKILL.md"`)}
		if _, _, _, err := m.MCPServe(context.Background(), mcpAlice, "resources/read", p); err == nil {
			t.Fatalf("%s: no error", code)
		}
	}
	// A method it does not serve is the JSON-RPC method-not-found.
	if res, code, msg, err := m.MCPServe(context.Background(), mcpAlice, "x/y", nil); res != nil || code != -32601 || msg != "Method not found" || err != nil {
		t.Fatalf("x/y %s %d %q %v", res, code, msg, err)
	}
}
