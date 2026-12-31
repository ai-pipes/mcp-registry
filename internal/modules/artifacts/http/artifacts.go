package http

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The bounds of packages/contracts/src/artifacts.ts.
const (
	maxVersion     = math.MaxInt32 // the database's int4
	maxRevision    = math.MaxInt32
	maxMessage     = 2000
	maxQuery       = 500
	maxSourceRepo  = 200
	maxSourceRef   = 255
	slugReason     = "must be kebab-case, 1-64 characters"
	keepReason     = "keep must be a JSON array of paths"
	sourceTogether = "source fields must be given all together"
)

var (
	sourceRepoPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	sourceCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// The text fields of the two upload bodies (CreateArtifactFields, PublishVersionFields).
var (
	createTextFields  = []string{"slug", "folder", "message", "sourceHost", "sourceRepo", "sourcePath", "sourceRef", "sourceCommit"}
	publishTextFields = []string{"baseVersion", "message", "keep", "sourceCommit"}
)

// slugField checks a slug field the way the contract's Slug does (the domain's ParseSlug).
func slugField(f *httpx.Fields, path, value string) string {
	f.String(path, value, 1, 64)
	if value != "" {
		_, err := domain.ParseSlug(value)
		f.Check(err == nil, path, slugReason)
	}
	return value
}

func optionalSlug(f *httpx.Fields, path string, q url.Values, name string) string {
	vals, ok := q[name]
	if !ok {
		return ""
	}
	return slugField(f, path, vals[0])
}

// requiredQueryInt is z.coerce.number().int().min(lo).max(hi) without a default: absent is
// "is required".
func requiredQueryInt(f *httpx.Fields, q url.Values, name string, lo, hi int) int {
	if _, ok := q[name]; !ok {
		f.Check(false, name, "is required")
		return 0
	}
	return f.QueryInt(name, q, name, lo, hi, 0)
}

func optionalPattern(f *httpx.Fields, q url.Values, name string, maxLen int, pattern *regexp.Regexp) *string {
	v := f.OptionalQueryString(name, q, name, 0, maxLen)
	if v != nil && pattern != nil {
		f.Check(pattern.MatchString(*v), name, "has an invalid format")
	}
	return v
}

func valuesOf(fields map[string]string) url.Values {
	q := make(url.Values, len(fields))
	for k, v := range fields {
		q[k] = []string{v}
	}
	return q
}

func (h *handlers) list(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	kind, ok := kindParam(w, r)
	if !ok {
		return
	}
	q := httpx.QueryValues(r.URL.RawQuery)
	var f httpx.Fields
	status, present := f.QueryEnum("status", q, "status", []string{"active", "archived", "all"})
	if !present {
		status = "active"
	}
	folder := optionalSlug(&f, "folder", q, "folder")
	text := f.OptionalQueryString("q", q, "q", 0, maxQuery)
	limit := f.QueryInt("limit", q, "limit", 1, maxListLimit, defaultListLimit)
	after := listCursor(&f, q)
	searching := text != nil && kernel.JSTrim(*text) != ""
	f.Check(!searching || after == "", "cursor", "cannot be combined with q")
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	if searching {
		h.search(w, r, p, kind, *text, folder, limit)
		return
	}
	query := artifacts.ListQuery{Principal: p, Kind: kind, FolderSlug: folder, After: after, Limit: limit}
	if status != "all" {
		query.Status = artifacts.Status(status)
	}
	page, err := h.art.ListArtifacts(r.Context(), query)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toListDTO(page))
}

// listCursor reads the cursor parameter: the slug of the last artifact of the previous page as
// base64url without padding (toListDTO gives it), "" when absent. Anything else is refused, so a
// mangled cursor never starts the listing over.
func listCursor(f *httpx.Fields, q url.Values) string {
	vals, ok := q["cursor"]
	if !ok {
		return ""
	}
	slug, err := base64.RawURLEncoding.DecodeString(vals[0])
	if err == nil {
		_, err = domain.ParseSlug(string(slug))
	}
	f.Check(err == nil, "cursor", "is not a cursor of this listing")
	return string(slug)
}

// search answers a listing with q: the hits by score, each with it, at most limit and searchLimit
// of them; it has one page. Only active, published artifacts are found, whatever status asked for.
func (h *handlers) search(w http.ResponseWriter, r *http.Request, p artifacts.Principal, kind artifacts.Kind, text, folder string, limit int) {
	q := artifacts.SearchQuery{Principal: p, Kind: kind, Query: text, Limit: min(limit, searchLimit)}
	if folder != "" {
		q.FolderSlugs = []string{folder}
	}
	res, err := h.art.SearchArtifacts(r.Context(), q)
	if err != nil {
		fail(w, r, err)
		return
	}
	if res.UnknownFolder != "" {
		notFound(w, fmt.Sprintf("folder %q not found", res.UnknownFolder))
		return
	}
	writeJSON(w, http.StatusOK, listDTO{Artifacts: toHitDTOs(res.Hits)})
}

func (h *handlers) create(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	kind, ok := kindParam(w, r)
	if !ok {
		return
	}
	fields, files, err := readUpload(r, createTextFields)
	if err != nil {
		fail(w, r, err)
		return
	}
	cmd, err := createCommand(fields)
	if err != nil {
		fail(w, r, err)
		return
	}
	cmd.Principal, cmd.Kind, cmd.Files = p, kind, files
	v, err := h.art.CreateArtifact(detached(r), cmd)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toVersionResponse(kind, cmd.Slug, v))
}

// createCommand reads CreateArtifactFields: the source fields come all four together or not at
// all, sourceRef only with them.
func createCommand(fields map[string]string) (artifacts.CreateArtifactCommand, error) {
	q := valuesOf(fields)
	var f httpx.Fields
	cmd := artifacts.CreateArtifactCommand{Slug: slugField(&f, "slug", fields["slug"])}
	cmd.FolderSlug = optionalSlug(&f, "folder", q, "folder")
	cmd.Message = f.OptionalQueryString("message", q, "message", 0, maxMessage)
	host := f.OptionalQueryString("sourceHost", q, "sourceHost", 0, math.MaxInt)
	repo := optionalPattern(&f, q, "sourceRepo", maxSourceRepo, sourceRepoPattern)
	path := f.OptionalQueryString("sourcePath", q, "sourcePath", 0, math.MaxInt)
	ref := f.OptionalQueryString("sourceRef", q, "sourceRef", 1, maxSourceRef)
	commit := optionalPattern(&f, q, "sourceCommit", math.MaxInt, sourceCommitPattern)
	given := 0
	for _, v := range []*string{host, repo, path, commit} {
		if v != nil {
			given++
		}
	}
	f.Check(given == 4 || given == 0 && ref == nil, "sourceRepo", sourceTogether)
	if err := f.Err(); err != nil {
		return artifacts.CreateArtifactCommand{}, err
	}
	if given == 4 {
		cmd.Source = &artifacts.SourceRef{Host: *host, Repo: *repo, Path: *path, Ref: ref}
		cmd.SourceCommit = commit
	}
	return cmd, nil
}

func (h *handlers) publish(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	fields, files, err := readUpload(r, publishTextFields)
	if err != nil {
		fail(w, r, err)
		return
	}
	cmd, err := submitCommand(fields)
	if err != nil {
		fail(w, r, err)
		return
	}
	cmd.Principal, cmd.Kind, cmd.Slug, cmd.Files = p, kind, slug, files
	v, err := h.art.SubmitVersion(detached(r), cmd)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toVersionResponse(kind, slug, v))
}

// submitCommand reads PublishVersionFields; keep defaults to [].
func submitCommand(fields map[string]string) (artifacts.SubmitVersionCommand, error) {
	q := valuesOf(fields)
	var f httpx.Fields
	cmd := artifacts.SubmitVersionCommand{BaseVersion: requiredQueryInt(&f, q, "baseVersion", 0, maxVersion)}
	cmd.Message = f.OptionalQueryString("message", q, "message", 0, maxMessage)
	if err := f.Err(); err != nil {
		return artifacts.SubmitVersionCommand{}, err
	}
	keep, ok := parseKeep(fields)
	if !ok {
		return artifacts.SubmitVersionCommand{}, httpx.InvalidRequest(keepReason)
	}
	cmd.Keep = keep
	cmd.SourceCommit = optionalPattern(&f, q, "sourceCommit", math.MaxInt, sourceCommitPattern)
	return cmd, f.Err()
}

// parseKeep reads keep: a JSON array of strings ("[]" when absent).
func parseKeep(fields map[string]string) ([]string, bool) {
	raw, present := fields["keep"]
	if !present {
		return []string{}, true
	}
	if !bytes.HasPrefix(bytes.TrimSpace([]byte(raw)), []byte("[")) {
		return nil, false
	}
	var items []*string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, false
	}
	keep := make([]string, 0, len(items))
	for _, it := range items {
		if it == nil {
			return nil, false
		}
		keep = append(keep, *it)
	}
	return keep, true
}

func (h *handlers) get(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	view, err := h.art.GetArtifact(r.Context(), p, kind, slug)
	if err != nil {
		fail(w, r, err)
		return
	}
	var entry *entryDTO
	if view.Current != nil {
		spec, err := domain.SpecFor(kind)
		if err != nil {
			fail(w, r, err)
			return
		}
		// The current version's number, not "current": a publication between the two reads must
		// not pair this view with another version's entry file.
		b, e, err := h.art.GetFile(r.Context(), p, kind, slug, view.Current.Number, spec.EntryFile)
		if err != nil {
			fail(w, r, err)
			return
		}
		entry = &entryDTO{Path: e.Path, Content: string(b), SHA256: e.SHA256}
	}
	writeJSON(w, http.StatusOK, toArtifactDTO(view, entry))
}

func (h *handlers) history(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	versions, err := h.art.History(r.Context(), p, kind, slug)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toVersionDTOs(versions))
}

func (h *handlers) version(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	raw := httpx.PathParam(r, "number")
	number, ok := versionNumber(raw)
	if !ok {
		notFound(w, fmt.Sprintf("%s %q version %q not found", kind, slug, raw))
		return
	}
	v, err := h.art.GetVersion(r.Context(), p, kind, slug, number)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toVersionDTO(v))
}

// versionNumber is a {number} segment: decimal digits naming 1 to maxVersion.
func versionNumber(raw string) (int, bool) {
	if raw == "" || strings.TrimLeft(raw, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxVersion {
		return 0, false
	}
	return n, true
}

func (h *handlers) file(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	q := httpx.QueryValues(r.URL.RawQuery)
	var f httpx.Fields
	vals, present := q["path"]
	if !present {
		f.Check(false, "path", "is required")
	} else {
		f.String("path", vals[0], 1, math.MaxInt)
	}
	version := f.QueryInt("version", q, "version", 1, maxVersion, 0)
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	path, err := domain.ParsePath(vals[0])
	if err != nil {
		fail(w, r, err)
		return
	}
	b, entry, err := h.art.GetFile(r.Context(), p, kind, slug, version, path)
	if err != nil {
		fail(w, r, err)
		return
	}
	hd := w.Header()
	if entry.Binary {
		hd.Set("Content-Type", "application/octet-stream")
		hd.Set("Content-Disposition", attachment(entry.Path))
	} else {
		hd.Set("Content-Type", "text/plain; charset=utf-8")
	}
	hd.Set("ETag", `"sha256-`+entry.SHA256+`"`)
	hd.Set("Cache-Control", "private, no-cache")
	// Set here too, not only by SecurityHeaders: the bytes are a user's file and must never be
	// sniffed into markup, and should a browser render them anyway, they run sandboxed with
	// nothing allowed and may not be framed.
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b) //nolint:gosec // G705: an uploaded file served as text/plain or as an octet-stream attachment, with nosniff; never as HTML
}

// attachment is the Content-Disposition of a binary file: its last path segment as the quoted
// file name, or (RFC 6266, RFC 8187) as filename* when it is not printable ASCII.
func attachment(path string) string {
	name := path[strings.LastIndexByte(path, '/')+1:]
	printable := true
	for i := range len(name) {
		if name[i] < 0x20 || name[i] > 0x7e {
			printable = false
			break
		}
	}
	if printable {
		return `attachment; filename="` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return "attachment; filename*=UTF-8''" + rfc8187Encode(name)
}

// rfc8187Encode percent-encodes every byte that is not an attr-char of RFC 8187.
func rfc8187Encode(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0xf])
	}
	return b.String()
}

func (h *handlers) diff(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	q := httpx.QueryValues(r.URL.RawQuery)
	var f httpx.Fields
	dq := artifacts.DiffQuery{Principal: p, Kind: kind, Slug: slug, From: requiredQueryInt(&f, q, "from", 0, maxVersion)}
	switch q.Get("to") {
	case "pending":
		dq.ToPending = true
	case "rejected":
		dq.RejectedID = q.Get("id")
		f.Check(dq.RejectedID != "", "id", "is required")
	default:
		dq.To = requiredQueryInt(&f, q, "to", 1, maxVersion)
	}
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	diffs, err := h.art.DiffVersions(r.Context(), dq)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toFileDiffDTOs(diffs))
}

// checks answers the content checks of a version: a published number or "pending". They run when
// asked for, so reading an artifact does not pay for them.
func (h *handlers) checks(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	q := httpx.QueryValues(r.URL.RawQuery)
	var f httpx.Fields
	cq := artifacts.ChecksQuery{Principal: p, Kind: kind, Slug: slug}
	if vals, present := q["version"]; present && vals[0] == "pending" {
		cq.Pending = true
	} else {
		cq.Version = requiredQueryInt(&f, q, "version", 1, maxVersion)
	}
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	report, err := h.art.CheckVersion(r.Context(), cq)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toChecksDTO(report))
}

type restoreBody struct {
	Version     *float64 `json:"version"`
	BaseVersion *float64 `json:"baseVersion"`
}

func (h *handlers) restore(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	var body restoreBody
	if err := decodeJSON(w, r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	f.Check(body.Version != nil, "version", "is required")
	version := f.OptionalInt("version", body.Version, 1, maxVersion)
	f.Check(body.BaseVersion != nil, "baseVersion", "is required")
	base := f.OptionalInt("baseVersion", body.BaseVersion, 1, maxVersion)
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	v, err := h.art.RestoreVersion(detached(r), artifacts.RestoreVersionCommand{Principal: p, Kind: kind, Slug: slug, Version: version, BaseVersion: base})
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toVersionResponse(kind, slug, v))
}

func (h *handlers) archive(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	if err := h.art.ArchiveArtifact(detached(r), artifacts.ArtifactCommand{Principal: p, Kind: kind, Slug: slug}); err != nil {
		fail(w, r, err)
		return
	}
	noContent(w)
}

func (h *handlers) unarchive(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	if err := h.art.UnarchiveArtifact(detached(r), artifacts.ArtifactCommand{Principal: p, Kind: kind, Slug: slug}); err != nil {
		fail(w, r, err)
		return
	}
	noContent(w)
}

type moveBody struct {
	Folder *string   `json:"folder"`
	Seen   seenField `json:"seen"`
}

// seenField tells an absent seen from a null: who sends one means to have the move compared.
type seenField struct {
	given bool
	body  *seenBody
}

func (s *seenField) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	s.given = true
	return jsonv2.UnmarshalDecode(dec, &s.body)
}

type seenBody struct {
	Artifact *float64 `json:"artifact"`
	From     *float64 `json:"from"`
	To       *float64 `json:"to"`
}

// readSeen reads the three revisions of a move, all or none.
func readSeen(f *httpx.Fields, seen seenField) *artifacts.MoveSeen {
	if !seen.given {
		return nil
	}
	b := seen.body
	if b == nil {
		f.Check(false, "seen", "invalid type")
		return nil
	}
	revision := func(path string, value *float64) int {
		f.Check(value != nil, path, "is required")
		return f.OptionalInt(path, value, 1, maxRevision)
	}
	return &artifacts.MoveSeen{
		Artifact: revision("seen.artifact", b.Artifact), From: revision("seen.from", b.From), To: revision("seen.to", b.To),
	}
}

func (h *handlers) move(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	var body moveBody
	if err := decodeJSON(w, r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	folder := ""
	if body.Folder == nil {
		f.Check(false, "folder", "is required")
	} else {
		folder = slugField(&f, "folder", *body.Folder)
	}
	seen := readSeen(&f, body.Seen)
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	if err := h.art.MoveArtifact(detached(r), artifacts.MoveArtifactCommand{Principal: p, Kind: kind, Slug: slug, ToFolder: folder, Seen: seen}); err != nil {
		fail(w, r, err)
		return
	}
	noContent(w)
}
