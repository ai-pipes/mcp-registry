package http

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The tool names.
const (
	toolSearchSkills = "search_skills"
	toolListFolders  = "list_folders"
	toolGetSkill     = "get_skill"
)

// toolsJSON are the definitions: the texts of skills-registry's apps/server/src/platform/mcp/tools.ts
// verbatim, in its registration order, the schemas as zod 4 renders them and the keys in the
// gateway's order (tools.go: name, description, inputSchema, annotations, outputSchema).
const toolsJSON = `[
{"name":"search_skills",
 "description":"Search the user's skill library. Returns only skills that passed a relevance threshold, best first, with slug, name, description, folder and a score from 0 to 1 (1 = top match by both keyword and meaning, up to 0.5 = matched by one of them). An empty list means no skill fits. Optional folders (slugs from list_folders) limits the search to those folders.",
 "inputSchema":{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":{"query":{"type":"string","minLength":1,"maxLength":500},"limit":{"default":10,"type":"integer","minimum":1,"maximum":25},"folders":{"minItems":1,"maxItems":20,"type":"array","items":{"type":"string","minLength":1,"maxLength":64}}},"required":["query"]},
 "annotations":{"readOnlyHint":true},
 "outputSchema":{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"results":{"type":"array","items":{"type":"object","properties":{"slug":{"type":"string"},"name":{"type":"string"},"description":{"type":"string"},"folder":{"type":"string"},"score":{"type":"number"}},"required":["slug","name","description","folder","score"],"additionalProperties":false}}},"required":["results"],"additionalProperties":false}},
{"name":"list_folders",
 "description":"List the active folders that group the user's skills by topic or project: slug, name, description and number of skills. Use the slugs as search_skills folders when the task clearly belongs to some of them.",
 "inputSchema":{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":{}},
 "annotations":{"readOnlyHint":true},
 "outputSchema":{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"folders":{"type":"array","items":{"type":"object","properties":{"slug":{"type":"string"},"name":{"type":"string"},"description":{"type":"string"},"skills":{"type":"number"}},"required":["slug","name","description","skills"],"additionalProperties":false}}},"required":["folders"],"additionalProperties":false}},
{"name":"get_skill",
 "description":"Get the latest version of a skill. Without path returns SKILL.md and the list of other files. With path returns that text file.",
 "inputSchema":{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":{"slug":{"type":"string"},"path":{"type":"string"}},"required":["slug"]},
 "annotations":{"readOnlyHint":true}}
]`

// tools are toolsJSON's definitions, each compacted once.
var tools = func() []json.RawMessage {
	var b bytes.Buffer
	var defs []json.RawMessage
	if json.Compact(&b, []byte(toolsJSON)) != nil || json.Unmarshal(b.Bytes(), &defs) != nil {
		panic("artifacts http: the MCP tool definitions are not JSON")
	}
	return defs
}()

func toolDefinitions() []json.RawMessage { return slices.Clone(tools) }

// searchLimitDefault is search_skills' limit when the agent gives none.
const searchLimitDefault = 10

// MCPCallTool serves tools/call of search_skills, list_folders and get_skill (handled false for any
// other name). Agent-facing failures are isError results; an unexpected error is returned for the
// gateway to answer "Internal error." and log. Only the published current version is ever shown,
// never a pending one. Reads are not audited (spec 11: only changes are).
func (m *MCP) MCPCallTool(ctx context.Context, p identity.Principal, name string, args map[string]json.RawMessage) ([]byte, bool, error) {
	var res []byte
	var err error
	switch name {
	case toolSearchSkills:
		res, err = m.searchSkills(ctx, p, args)
	case toolListFolders:
		res, err = m.listFolders(ctx, p)
	case toolGetSkill:
		res, err = m.getSkill(ctx, p, args)
	default:
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	return res, true, nil
}

// skillHit is one result of search_skills (the reference's key order).
type skillHit struct {
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Folder      string  `json:"folder"`
	Score       float64 `json:"score"`
}

// searchSkills is search_skills: query 1..500, limit 1..25 (default 10), folders 1..20 slugs of
// 1..64. The hits are the artifacts module's, re-checked there (visible, active, published, of
// kind skill); name and description are the current version's.
func (m *MCP) searchSkills(ctx context.Context, p identity.Principal, args map[string]json.RawMessage) ([]byte, error) {
	var is httpx.ToolArgs
	q := artifacts.SearchQuery{Principal: p, Kind: artifacts.KindSkill, Limit: searchLimitDefault}
	q.Query, _ = is.Str("query", args["query"], 1, 500)
	if raw, ok := args["limit"]; ok {
		q.Limit = is.Integer("limit", raw, 1, 25)
	}
	if raw, ok := args["folders"]; ok {
		q.FolderSlugs = is.StringList("folders", raw, 1, 20, 1, 64)
	}
	if len(is) > 0 {
		return httpx.Failure(is.Text(toolSearchSkills)), nil
	}
	found, err := m.svc.SearchArtifacts(ctx, q)
	if err != nil {
		return nil, err
	}
	// list_folders shows active folders only, so an archived one is unknown to the agent too.
	if unknown := cmp.Or(found.UnknownFolder, found.ArchivedFolder); unknown != "" {
		return httpx.Failure(`Unknown folder "` + unknown + `". Call list_folders.`), nil
	}
	results := make([]skillHit, 0, len(found.Hits))
	for _, h := range found.Hits {
		a := h.Artifact
		if a.Kind != artifacts.KindSkill || a.Current == nil {
			continue // the module never answers these; the rule is kept here too
		}
		results = append(results, skillHit{a.Slug, a.Current.Name, a.Current.Description, a.FolderSlug, h.Score})
	}
	return httpx.Structured(struct {
		Results []skillHit `json:"results"`
	}{results})
}

// folderEntry is one folder of list_folders.
type folderEntry struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Skills      int    `json:"skills"`
}

// listFolders is list_folders: the active folders the caller sees, with their active published
// skills counted (subagents are not).
func (m *MCP) listFolders(ctx context.Context, p identity.Principal) ([]byte, error) {
	folders, err := m.svc.ListFolders(ctx, p, string(artifacts.FolderActive))
	if err != nil {
		return nil, err
	}
	out := make([]folderEntry, 0, len(folders))
	for _, f := range folders {
		out = append(out, folderEntry{f.Slug, f.Name, f.Description, f.Counts[artifacts.KindSkill].Active})
	}
	return httpx.Structured(struct {
		Folders []folderEntry `json:"folders"`
	}{out})
}

// skillFile is one file of get_skill's list.
type skillFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// servedSkill is get_skill without a path.
type servedSkill struct {
	Slug        string      `json:"slug"`
	Version     int         `json:"version"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Folder      string      `json:"folder"`
	SkillMd     string      `json:"skillMd"`
	Files       []skillFile `json:"files"`
}

// skillNotFound is get_skill's answer for a skill the caller may not be served, whatever the reason
// (unknown, hidden, archived, unpublished, another kind's slug): the same text for all.
func skillNotFound(slug string) []byte { return httpx.Failure(`Skill "` + slug + `" not found.`) }

// getSkill is get_skill: slug, path optional. Without a path, the current version with SKILL.md
// and the other files (as skills-registry lists them: SKILL.md is not repeated); with one, that
// text file of the version just read.
func (m *MCP) getSkill(ctx context.Context, p identity.Principal, args map[string]json.RawMessage) ([]byte, error) {
	var is httpx.ToolArgs
	slug, _ := is.Str("slug", args["slug"], 0, math.MaxInt)
	path, hasPath := "", false
	if raw, ok := args["path"]; ok {
		path, hasPath = is.Str("path", raw, 0, math.MaxInt)
	}
	if len(is) > 0 {
		return httpx.Failure(is.Text(toolGetSkill)), nil
	}
	skill, err := m.svc.ServedSkill(ctx, p, slug)
	if err != nil {
		return nil, err
	}
	if skill == nil || skill.Current == nil {
		return skillNotFound(slug), nil
	}
	v := skill.Current
	if hasPath {
		return m.skillFile(ctx, p, slug, v, path)
	}
	entry := skillEntryFile()
	md, _, err := m.svc.GetFile(ctx, p, artifacts.KindSkill, slug, v.Number, entry)
	if code := domainCode(err); code == artifacts.CodeNotFound {
		m.log.InfoContext(ctx, "mcp skill changed while read", "tool", toolGetSkill)
		return skillNotFound(slug), nil
	} else if err != nil {
		return nil, err
	}
	files := make([]skillFile, 0, len(v.Files))
	for _, f := range v.Files {
		if f.Path != entry {
			files = append(files, skillFile{f.Path, f.Size})
		}
	}
	return httpx.Structured(servedSkill{skill.Slug, v.Number, v.Name, v.Description, skill.FolderSlug, string(md), files})
}

// skillFile is get_skill with a path: the file of version v (pinned, so SKILL.md and its files
// come from the same version) as one text block.
func (m *MCP) skillFile(ctx context.Context, p identity.Principal, slug string, v *artifacts.VersionView, path string) ([]byte, error) {
	data, entry, err := m.svc.GetFile(ctx, p, artifacts.KindSkill, slug, v.Number, path)
	switch domainCode(err) {
	case "":
	case domain.CodeInvalidPath:
		de, _ := kernel.AsDomainError(err)
		return httpx.Failure(`Invalid path "` + path + `": ` + de.Message + `.`), nil
	case artifacts.CodeNotFound:
		if listed(v, path) {
			// The version lists the file, so the skill itself went away between the two reads.
			m.log.InfoContext(ctx, "mcp skill changed while read", "tool", toolGetSkill)
			return skillNotFound(slug), nil
		}
		return httpx.Failure(`File "` + path + `" not found in skill "` + slug + `".`), nil
	default:
		return nil, err
	}
	if entry.Binary {
		return httpx.Failure("Binary file, " + strconv.FormatInt(entry.Size, 10) + " bytes. Available only in the web UI."), nil
	}
	block, err := httpx.MarshalJS(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{"text", string(data)})
	if err != nil {
		return nil, err
	}
	return []byte(`{"content":[` + string(block) + `]}`), nil
}

// listed reports that version v has a file at path (as the domain cleans it).
func listed(v *artifacts.VersionView, path string) bool {
	clean, err := domain.ParsePath(path)
	return err == nil && slices.ContainsFunc(v.Files, func(f artifacts.ManifestEntry) bool { return f.Path == clean })
}

// domainCode is the code of the domain error in err ("" for nil, unexpected for any other error).
func domainCode(err error) string {
	if err == nil {
		return ""
	}
	if de, ok := kernel.AsDomainError(err); ok {
		return de.Code
	}
	return "unexpected"
}

// skillEntryFile is SKILL.md, the skill kind's entry file.
func skillEntryFile() string {
	spec, _ := domain.SpecFor(domain.KindSkill) // a known kind
	return spec.EntryFile
}
