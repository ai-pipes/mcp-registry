package http

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The methods of the MCP Skills Extension (SEP-2640) and the resources it is read through.
const (
	methodSkillsList            = "skills/list"
	methodSkillsGet             = "skills/get"
	methodResourcesList         = "resources/list"
	methodResourceTemplatesList = "resources/templates/list"
	methodResourcesRead         = "resources/read"
	skillsExtension             = "io.modelcontextprotocol/skills"
	skillsPageSize              = 50
	digestPrefix                = "sha256:"
	mimeMarkdown                = "text/markdown"
	mimeText                    = "text/plain"
	mimeBinary                  = "application/octet-stream"
)

// The JSON-RPC errors the methods answer. skills/get answers -32602 for a URI that names no skill
// it serves (SEP-2640 "Retrieval via skills/get"); resources/read answers -32602 Resource not found
// for a resource it does not serve, in every protocol version (MCP 2026-07-28 server/resources
// "Error Handling": servers MUST; clients SHOULD still accept 2025-11-25's -32002). Hidden and
// missing are one answer.
const (
	rpcInvalidParams    = -32602
	rpcResourceNotFound = rpcInvalidParams
	rpcMethodNotFound   = -32601
	msgInvalidCursor    = "Invalid cursor"
	msgUnknownSkill     = "Unknown skill"
	msgResourceNotFound = "Resource not found"
	msgMethodNotFound   = "Method not found"
)

// skillsMethods are the methods MCPServe answers, in the order MCPMethods lists them.
var skillsMethods = []string{methodSkillsList, methodSkillsGet, methodResourcesList, methodResourceTemplatesList, methodResourcesRead}

// MCPMethods are skills/list, skills/get and the resources methods the skill files are read
// through. resources/directory/read is not served (directoryRead is not declared).
func (m *MCP) MCPMethods() []string { return slices.Clone(skillsMethods) }

// MCPCapabilities declare resources, which the skills extension requires; the lists do not
// announce changes.
func (m *MCP) MCPCapabilities() map[string]json.RawMessage {
	return map[string]json.RawMessage{"resources": json.RawMessage(`{"listChanged":false}`)}
}

// MCPExtensions declare the skills extension with no optional feature.
func (m *MCP) MCPExtensions() map[string]json.RawMessage {
	return map[string]json.RawMessage{skillsExtension: json.RawMessage(`{}`)}
}

// MCPServe answers the skills extension's methods. skills/list and resources/list are the caller's
// skill set (never the catalog), in pages; skills/get and resources/read reach any skill the caller
// may be served, in their set or not. Only the published current version is ever served, and its
// digests are the stored manifest's, so a file read always matches the digest listed for it.
func (m *MCP) MCPServe(ctx context.Context, p identity.Principal, method string, params map[string]json.RawMessage) ([]byte, int, string, error) {
	switch method {
	case methodSkillsList:
		return m.listSkills(ctx, p, params)
	case methodSkillsGet:
		return m.getSkillEntry(ctx, p, params)
	case methodResourcesList:
		return m.listResources(ctx, p, params)
	case methodResourceTemplatesList:
		return []byte(`{"resourceTemplates":[]}`), 0, "", nil
	case methodResourcesRead:
		return m.readResource(ctx, p, params)
	}
	return nil, rpcMethodNotFound, msgMethodNotFound, nil
}

// sepResource is one file of a skill entry.
type sepResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// sepSkill is a skill entry of skills/list and skills/get: the SKILL.md URI, the stored
// frontmatter (decoded JSON, every key) and every file of the version, ordered by path.
type sepSkill struct {
	URI         string         `json:"uri"`
	Frontmatter map[string]any `json:"frontmatter"`
	Resources   []sepResource  `json:"resources"`
}

func newSepSkill(folder, slug string, fields map[string]any, name, description string, files []artifacts.ManifestEntry) sepSkill {
	if fields == nil {
		fields = map[string]any{"name": name, "description": description}
	}
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b artifacts.ManifestEntry) int { return strings.Compare(a.Path, b.Path) })
	resources := make([]sepResource, 0, len(files))
	for _, f := range files {
		resources = append(resources, sepResource{SkillURI(folder, slug, f.Path), digestPrefix + f.SHA256, f.Size})
	}
	return sepSkill{SkillURI(folder, slug, skillEntryFile()), fields, resources}
}

// skillSetPage is the caller's skill set ordered by folder slug then slug, cut to the page the
// cursor names; code is non-zero for an invalid cursor. The cursor is a position in the set as it
// is when the page is read, not a key: when the caller's set changes between two pages (a skill
// published, archived, moved, a subscription or a policy changed), the next page may skip or repeat
// an entry, and a cursor past the new end is refused as invalid.
func (m *MCP) skillSetPage(ctx context.Context, p identity.Principal, params map[string]json.RawMessage) (page []artifacts.SkillSetEntry, next string, code int, err error) {
	set, err := m.svc.SkillSetFor(ctx, p)
	if err != nil {
		return nil, "", 0, err
	}
	lo, ok := cursorOffset(params["cursor"], len(set))
	if !ok {
		return nil, "", rpcInvalidParams, nil
	}
	set = slices.Clone(set)
	slices.SortStableFunc(set, func(a, b artifacts.SkillSetEntry) int {
		return cmp.Or(strings.Compare(a.FolderSlug, b.FolderSlug), strings.Compare(a.Slug, b.Slug))
	})
	hi := min(lo+skillsPageSize, len(set))
	if hi < len(set) {
		next = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(hi)))
	}
	return set[lo:hi], next, 0, nil
}

// cursorOffset is the offset a cursor names: absent (or null) is 0; otherwise base64url without
// padding of a canonical decimal strictly between 0 and n (the offsets nextCursor gives).
func cursorOffset(raw json.RawMessage, n int) (int, bool) {
	switch httpx.JSONKind(raw) {
	case "undefined", "null":
		return 0, true
	case "string":
	default:
		return 0, false
	}
	var cursor string
	if json.Unmarshal(raw, &cursor) != nil {
		return 0, false
	}
	dec, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, false
	}
	off, err := strconv.Atoi(string(dec))
	if err != nil || strconv.Itoa(off) != string(dec) || off <= 0 || off >= n {
		return 0, false
	}
	return off, true
}

// listSkills is skills/list: {"skills":[…],"nextCursor"?}. It renders what SkillSetFor returns
// (active, published, visible) with no further query per entry.
func (m *MCP) listSkills(ctx context.Context, p identity.Principal, params map[string]json.RawMessage) ([]byte, int, string, error) {
	page, next, code, err := m.skillSetPage(ctx, p, params)
	if err != nil {
		return nil, 0, "", err
	}
	if code != 0 {
		return nil, code, msgInvalidCursor, nil
	}
	skills := make([]sepSkill, 0, len(page))
	for _, e := range page {
		v := e.Current
		skills = append(skills, newSepSkill(e.FolderSlug, e.Slug, v.Parsed.Fields, v.Parsed.Name, v.Parsed.Description, v.Manifest.Entries()))
	}
	res, err := httpx.MarshalJS(struct {
		Skills     []sepSkill `json:"skills"`
		NextCursor string     `json:"nextCursor,omitempty"`
	}{skills, next})
	return res, 0, "", err
}

// sepListedResource is one resource of resources/list: a skill's SKILL.md.
type sepListedResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
	Size        int64  `json:"size"`
}

// listResources is resources/list: the SKILL.md of each skill of the set, paged as skills/list.
func (m *MCP) listResources(ctx context.Context, p identity.Principal, params map[string]json.RawMessage) ([]byte, int, string, error) {
	page, next, code, err := m.skillSetPage(ctx, p, params)
	if err != nil {
		return nil, 0, "", err
	}
	if code != 0 {
		return nil, code, msgInvalidCursor, nil
	}
	entry := skillEntryFile()
	out := make([]sepListedResource, 0, len(page))
	for _, e := range page {
		md, _ := e.Current.Manifest.Get(entry) // a skill's manifest always holds SKILL.md
		out = append(out, sepListedResource{SkillURI(e.FolderSlug, e.Slug, entry), e.Slug, e.Current.Parsed.Description, mimeMarkdown, md.Size})
	}
	res, err := httpx.MarshalJS(struct {
		Resources  []sepListedResource `json:"resources"`
		NextCursor string              `json:"nextCursor,omitempty"`
	}{out, next})
	return res, 0, "", err
}

// getSkillEntry is skills/get: {"skill": <entry>} for the SKILL.md URI of a skill the caller may
// be served in that folder; anything else is -32602 Unknown skill, the same for every reason.
func (m *MCP) getSkillEntry(ctx context.Context, p identity.Principal, params map[string]json.RawMessage) ([]byte, int, string, error) {
	folder, slug, path, ok := servedURI(params["uri"])
	if !ok || path != skillEntryFile() {
		return nil, rpcInvalidParams, msgUnknownSkill, nil
	}
	skill, err := m.servedIn(ctx, p, folder, slug)
	if err != nil {
		return nil, 0, "", err
	}
	if skill == nil {
		return nil, rpcInvalidParams, msgUnknownSkill, nil
	}
	v := skill.Current
	res, err := httpx.MarshalJS(struct {
		Skill sepSkill `json:"skill"`
	}{newSepSkill(folder, slug, v.Fields, v.Name, v.Description, v.Files)})
	return res, 0, "", err
}

// sepContents is the one content of resources/read: text, or blob (standard base64) for a binary
// file.
type sepContents struct {
	URI      string  `json:"uri"`
	MimeType string  `json:"mimeType"`
	Text     *string `json:"text,omitempty"`
	Blob     *string `json:"blob,omitempty"`
}

// readResource is resources/read of a file of a served skill's current version; anything not
// served is -32602 Resource not found, the same for hidden and missing.
func (m *MCP) readResource(ctx context.Context, p identity.Principal, params map[string]json.RawMessage) ([]byte, int, string, error) {
	folder, slug, path, ok := servedURI(params["uri"])
	if !ok {
		return nil, rpcResourceNotFound, msgResourceNotFound, nil
	}
	skill, err := m.servedIn(ctx, p, folder, slug)
	if err != nil {
		return nil, 0, "", err
	}
	if skill == nil || !slices.ContainsFunc(skill.Current.Files, func(f artifacts.ManifestEntry) bool { return f.Path == path }) {
		return nil, rpcResourceNotFound, msgResourceNotFound, nil
	}
	data, entry, err := m.svc.GetFile(ctx, p, artifacts.KindSkill, slug, skill.Current.Number, path)
	switch domainCode(err) {
	case "":
	case artifacts.CodeNotFound:
		// The version lists the file, so the skill went away between the two reads.
		m.log.InfoContext(ctx, "mcp skill changed while read", "method", methodResourcesRead)
		return nil, rpcResourceNotFound, msgResourceNotFound, nil
	default:
		return nil, 0, "", err
	}
	c := sepContents{URI: SkillURI(folder, slug, path), MimeType: mimeOf(path, entry.Binary)}
	if entry.Binary {
		blob := base64.StdEncoding.EncodeToString(data)
		c.Blob = &blob
	} else {
		text := string(data)
		c.Text = &text
	}
	res, err := httpx.MarshalJS(struct {
		Contents []sepContents `json:"contents"`
	}{[]sepContents{c}})
	return res, 0, "", err
}

// mimeOf is text/markdown for a .md file, text/plain for other text, application/octet-stream
// for binary.
func mimeOf(path string, binary bool) string {
	switch {
	case binary:
		return mimeBinary
	case strings.HasSuffix(strings.ToLower(path), ".md"):
		return mimeMarkdown
	}
	return mimeText
}

// servedURI reads a skill:// URI param: a string, parsed by ParseSkillURI, whose path is already
// in the form domain.ParsePath gives (so "..", ".", "\", NUL and the like, escaped or not, name
// nothing, and one file has one URI).
func servedURI(raw json.RawMessage) (folder, slug, path string, ok bool) {
	var uri string
	if httpx.JSONKind(raw) != "string" || json.Unmarshal(raw, &uri) != nil {
		return "", "", "", false
	}
	folder, slug, path, ok = ParseSkillURI(uri)
	if !ok {
		return "", "", "", false
	}
	if clean, err := domain.ParsePath(path); err != nil || clean != path {
		return "", "", "", false
	}
	return folder, slug, path, true
}

// servedIn is the skill slug as served to p (active, published, in a folder p sees) when it is in
// folder now; nil otherwise. Only its current version is used, never a pending one.
func (m *MCP) servedIn(ctx context.Context, p identity.Principal, folder, slug string) (*artifacts.ArtifactView, error) {
	skill, err := m.svc.ServedSkill(ctx, p, slug)
	if err != nil || skill == nil || skill.Kind != artifacts.KindSkill || skill.Current == nil || skill.FolderSlug != folder {
		return nil, err
	}
	return skill, nil
}
