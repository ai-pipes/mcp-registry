package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// who names the signed-in test person; a request without it is refused by the test guard.
const who = "X-Test-User"

type principalKey struct{}

var (
	member = identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a1", Role: identity.RoleMember, Via: identity.ViaSession}
	admin  = identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a2", Role: identity.RoleAdmin, Via: identity.ViaSession}
)

// via names how the test person came in: "token" makes the principal an sk_ token's.
const via = "X-Test-Via"

// testGuards stand in for identity's: Auth demands the X-Test-User header and stores the member
// (the admin when the header says "admin"); Admin lets only the admin through, as
// identity.RequireAdmin does.
func testGuards() arthttp.Guards {
	return arthttp.Guards{
		Auth: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p := member
				switch r.Header.Get(who) {
				case "":
					httpx.WriteError(w, "unauthenticated", "sign in required")
					return
				case "admin":
					p = admin
				}
				if r.Header.Get(via) == "token" {
					p.Via, p.TokenID = identity.ViaToken, "tok-1"
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
			})
		},
		Admin: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if p, _ := r.Context().Value(principalKey{}).(identity.Principal); p.Role != identity.RoleAdmin {
					httpx.WriteError(w, "forbidden", "admin only")
					return
				}
				next.ServeHTTP(w, r)
			})
		},
		Principal: testPrincipal,
		Session:   arthttp.SessionOnly(testPrincipal),
	}
}

func testPrincipal(r *http.Request) (identity.Principal, bool) {
	p, ok := r.Context().Value(principalKey{}).(identity.Principal)
	return p, ok
}

// fakeService records what the handlers asked and answers with what the test set.
type fakeService struct {
	calls []string

	create  artifacts.CreateArtifactCommand
	submit  artifacts.SubmitVersionCommand
	restore artifacts.RestoreVersionCommand
	move    artifacts.MoveArtifactCommand
	target  artifacts.ArtifactCommand
	search  artifacts.SearchQuery
	diff    artifacts.DiffQuery
	file    struct {
		kind    artifacts.Kind
		slug    string
		version int
		path    string
	}
	listQuery artifacts.ListQuery

	// Tasks 9: review, folders, skill set and baselines.
	review       artifacts.ReviewCommand
	pendingItems []artifacts.ReviewItem
	folderStatus string
	folders      []artifacts.FolderListing
	folder       artifacts.FolderListing
	createFolder artifacts.CreateFolderCommand
	editFolder   artifacts.EditFolderCommand
	policy       artifacts.SetFolderPolicyCommand
	folderCmd    artifacts.FolderCommand
	baseline     artifacts.SetBaselineCommand
	baselineCmd  artifacts.BaselineCommand
	baselines    []artifacts.BaselineView
	subscription artifacts.SubscriptionCommand
	hide         artifacts.HideCommand
	skillSet     []artifacts.SkillSetEntry
	choices      artifacts.Choices
	accessQuery  artifacts.AccessQuery
	access       artifacts.ArtifactAccess
	checkQuery   artifacts.BaselineCheckQuery
	check        artifacts.BaselineCheck
	asked        artifacts.Principal // the principal of the last query

	err         error
	writeCtxErr error // ctx.Err() as the write saw it
	onWrite     func()
	view        artifacts.ArtifactView
	list        artifacts.ArtifactPage
	result      artifacts.SearchResult
	history     []artifacts.VersionView
	fileBytes   []byte
	fileEntry   artifacts.ManifestEntry
	diffs       []artifacts.FileDiff
	checksQuery artifacts.ChecksQuery
	report      artifacts.CheckReport
	checks      *artifacts.CheckReport // what a create and a submit answer
}

func (f *fakeService) written(ctx context.Context, name string) {
	f.calls = append(f.calls, name)
	if f.onWrite != nil {
		f.onWrite()
	}
	f.writeCtxErr = ctx.Err()
}

// checkedVersion is the version a create or a submit answers.
func (f *fakeService) checkedVersion() artifacts.VersionView {
	v := sampleVersion()
	v.Checks = f.checks
	return v
}

func (f *fakeService) CreateArtifact(ctx context.Context, cmd artifacts.CreateArtifactCommand) (artifacts.VersionView, error) {
	f.written(ctx, "CreateArtifact")
	f.create = cmd
	return f.checkedVersion(), f.err
}

func (f *fakeService) SubmitVersion(ctx context.Context, cmd artifacts.SubmitVersionCommand) (artifacts.VersionView, error) {
	f.written(ctx, "SubmitVersion")
	f.submit = cmd
	return f.checkedVersion(), f.err
}

func (f *fakeService) RestoreVersion(ctx context.Context, cmd artifacts.RestoreVersionCommand) (artifacts.VersionView, error) {
	f.written(ctx, "RestoreVersion")
	f.restore = cmd
	return sampleVersion(), f.err
}

func (f *fakeService) ArchiveArtifact(ctx context.Context, cmd artifacts.ArtifactCommand) error {
	f.written(ctx, "ArchiveArtifact")
	f.target = cmd
	return f.err
}

func (f *fakeService) UnarchiveArtifact(ctx context.Context, cmd artifacts.ArtifactCommand) error {
	f.written(ctx, "UnarchiveArtifact")
	f.target = cmd
	return f.err
}

func (f *fakeService) MoveArtifact(ctx context.Context, cmd artifacts.MoveArtifactCommand) error {
	f.written(ctx, "MoveArtifact")
	f.move = cmd
	return f.err
}

func (f *fakeService) GetArtifact(_ context.Context, _ artifacts.Principal, kind artifacts.Kind, slug string) (artifacts.ArtifactView, error) {
	f.calls = append(f.calls, "GetArtifact")
	f.target = artifacts.ArtifactCommand{Kind: kind, Slug: slug}
	return f.view, f.err
}

func (f *fakeService) ListArtifacts(_ context.Context, q artifacts.ListQuery) (artifacts.ArtifactPage, error) {
	f.calls = append(f.calls, "ListArtifacts")
	f.target, f.listQuery = artifacts.ArtifactCommand{Kind: q.Kind}, q
	return f.list, f.err
}

func (f *fakeService) History(_ context.Context, _ artifacts.Principal, kind artifacts.Kind, slug string) ([]artifacts.VersionView, error) {
	f.calls = append(f.calls, "History")
	f.target = artifacts.ArtifactCommand{Kind: kind, Slug: slug}
	return f.history, f.err
}

func (f *fakeService) GetVersion(_ context.Context, _ artifacts.Principal, kind artifacts.Kind, slug string, number int) (artifacts.VersionView, error) {
	f.calls = append(f.calls, "GetVersion")
	f.target = artifacts.ArtifactCommand{Kind: kind, Slug: slug}
	f.file.version = number
	return sampleVersion(), f.err
}

func (f *fakeService) GetFile(_ context.Context, _ artifacts.Principal, kind artifacts.Kind, slug string, version int, path string) ([]byte, artifacts.ManifestEntry, error) {
	f.calls = append(f.calls, "GetFile")
	f.file.kind, f.file.slug, f.file.version, f.file.path = kind, slug, version, path
	return f.fileBytes, f.fileEntry, f.err
}

func (f *fakeService) DiffVersions(_ context.Context, q artifacts.DiffQuery) ([]artifacts.FileDiff, error) {
	f.calls = append(f.calls, "DiffVersions")
	f.diff = q
	return f.diffs, f.err
}

func (f *fakeService) CheckVersion(_ context.Context, q artifacts.ChecksQuery) (artifacts.CheckReport, error) {
	f.calls = append(f.calls, "CheckVersion")
	f.checksQuery = q
	return f.report, f.err
}

func (f *fakeService) SearchArtifacts(_ context.Context, q artifacts.SearchQuery) (artifacts.SearchResult, error) {
	f.calls = append(f.calls, "SearchArtifacts")
	f.search = q
	return f.result, f.err
}

var t0 = time.Date(2026, 12, 13, 10, 0, 0, 123_000_000, time.UTC)

func sampleVersion() artifacts.VersionView {
	msg := "first"
	return artifacts.VersionView{
		ID: "00000000-0000-4000-8000-0000000000v1", Number: 1, State: artifacts.StatePublished,
		Name: "deploy", Description: "Deploys", Fields: map[string]any{"name": "deploy", "n": float64(3)},
		Files:    []artifacts.ManifestEntry{{Path: "SKILL.md", SHA256: strings.Repeat("a", 64), Size: 12}},
		AuthorID: member.UserID, Message: &msg, CreatedAt: t0, PublishedAt: &t0,
	}
}

func sampleView() artifacts.ArtifactView {
	v := sampleVersion()
	return artifacts.ArtifactView{
		Kind: artifacts.KindSkill, Slug: "deploy", FolderSlug: "general", FolderName: "General",
		Name: "deploy", Description: "Deploys", Status: artifacts.StatusActive, Current: &v, UpdatedAt: t0,
	}
}

type env struct {
	t   *testing.T
	svc *fakeService
	h   http.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	svc := &fakeService{}
	routes, prefixes := arthttp.RoutesWith(testGuards(), svc)
	return &env{t: t, svc: svc, h: httpx.NewRouter(routes, prefixes, httpx.NotFound())}
}

type reply struct {
	Status int
	Body   string
	Header http.Header
}

// do sends a request as the signed-in member; body is nil, a string or bytes, or a value sent
// as JSON.
func (e *env) do(method, path string, body any, headers ...string) reply {
	e.t.Helper()
	return e.send(newRequest(e.t, method, path, body, headers...))
}

func (e *env) send(req *http.Request) reply {
	e.t.Helper()
	if req.Header.Get(who) == "" {
		req.Header.Set(who, "member")
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	res := rec.Result()
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return reply{Status: res.StatusCode, Body: string(out), Header: res.Header}
}

func newRequest(t *testing.T, method, path string, body any, headers ...string) *http.Request {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return req
}

// part is one part of a multipart body: a file when file is true (its form name is its path).
type part struct {
	name, value string
	file        bool
}

func multipartBody(t *testing.T, parts ...part) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		var w io.Writer
		var err error
		if p.file {
			w, err = mw.CreateFormFile(p.name, lastSegment(p.name))
		} else {
			w, err = mw.CreateFormField(p.name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, p.value); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

func lastSegment(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (e *env) upload(method, path string, parts ...part) reply {
	e.t.Helper()
	body, ct := multipartBody(e.t, parts...)
	return e.do(method, path, body, "Content-Type", ct)
}

func errBody(code, message string) string {
	raw, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})
	return string(raw)
}

func wantReply(t *testing.T, got reply, status int, body string) {
	t.Helper()
	if got.Status != status || got.Body != body {
		t.Fatalf("got %d %s\nwant %d %s", got.Status, got.Body, status, body)
	}
}

func wantCode(t *testing.T, got reply, status int, code string) {
	t.Helper()
	var b struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	_ = json.Unmarshal([]byte(got.Body), &b)
	if got.Status != status || b.Error.Code != code {
		t.Fatalf("got %d %s, want %d %s", got.Status, got.Body, status, code)
	}
}

// parameterised is one request per route with a path parameter, with {kind} and {slug} to fill.
// A route without {kind} is sent by the admin, so that the Admin guard does not answer first.
var parameterised = []struct{ method, path string }{
	{"POST", "/api/artifacts/{kind}/{slug}/approve"},
	{"POST", "/api/artifacts/{kind}/{slug}/reject"},
	{"PUT", "/api/folders/{slug}"},
	{"PUT", "/api/folders/{slug}/policy"},
	{"DELETE", "/api/folders/{slug}/policy"},
	{"POST", "/api/folders/{slug}/archive"},
	{"POST", "/api/folders/{slug}/unarchive"},
	{"PUT", "/api/skill-set/hidden/{slug}"},
	{"PUT", "/api/baselines/{slug}"},
	{"DELETE", "/api/baselines/{slug}"},
	{"POST", "/api/baselines/{slug}/check"},
	{"GET", "/api/artifacts/{kind}/{slug}/access"},
	{"GET", "/api/artifacts/{kind}"},
	{"POST", "/api/artifacts/{kind}"},
	{"GET", "/api/artifacts/{kind}/{slug}"},
	{"PUT", "/api/artifacts/{kind}/{slug}"},
	{"GET", "/api/artifacts/{kind}/{slug}/history"},
	{"GET", "/api/artifacts/{kind}/{slug}/versions/1"},
	{"GET", "/api/artifacts/{kind}/{slug}/file?path=SKILL.md"},
	{"GET", "/api/artifacts/{kind}/{slug}/diff?from=0&to=1"},
	{"POST", "/api/artifacts/{kind}/{slug}/restore"},
	{"POST", "/api/artifacts/{kind}/{slug}/archive"},
	{"POST", "/api/artifacts/{kind}/{slug}/unarchive"},
	{"POST", "/api/artifacts/{kind}/{slug}/move"},
}

func fill(p, kind, slug string) string {
	return strings.ReplaceAll(strings.ReplaceAll(p, "{kind}", kind), "{slug}", slug)
}

func TestUnknownKindAndNUL(t *testing.T) {
	e := newEnv(t)
	wantReply(t, e.do("GET", "/api/artifacts/rule", nil), 404, errBody("not_found", "unknown artifact kind"))
	for _, r := range parameterised {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			if strings.Contains(r.path, "{kind}") {
				person := "member"
				if strings.HasSuffix(r.path, "/access") { // the only administration route with a kind
					person = "admin"
				}
				wantReply(t, e.do(r.method, fill(r.path, "rule", "deploy"), nil, who, person), 404, errBody("not_found", "unknown artifact kind"))
			}
			if strings.Contains(r.path, "{slug}") {
				wantCode(t, e.do(r.method, fill(r.path, "skill", "a%00b"), nil, who, "admin"), 404, "not_found")
			}
		})
	}
	// The routes a member may call answer a NUL slug with the same 404 for them.
	for _, r := range []struct{ method, path string }{
		{"POST", "/api/artifacts/skill/a%00b/approve"},
		{"POST", "/api/artifacts/skill/a%00b/reject"},
		{"PUT", "/api/skill-set/hidden/a%00b"},
	} {
		wantCode(t, e.do(r.method, r.path, nil), 404, "not_found")
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

// TestEncodedTraversalNeverReachesAHandler sends kinds and slugs that decode to "/" and dot
// segments to every parameterised route: each is a 404 or a 422, and the service is never asked.
func TestEncodedTraversalNeverReachesAHandler(t *testing.T) {
	e := newEnv(t)
	bad := []string{"..%2F..%2Fx", "%2E%2E%2Fx", "a%2Fb", "skill%2F..", "%2e%2e", "Deploy", "-x", "a%5Cb"}
	for _, r := range parameterised {
		for _, v := range bad {
			var paths []string
			if strings.Contains(r.path, "{kind}") {
				paths = append(paths, fill(r.path, v, "deploy"))
			}
			if strings.Contains(r.path, "{slug}") {
				paths = append(paths, fill(r.path, "skill", v))
			}
			for _, path := range paths {
				got := e.do(r.method, path, nil, who, "admin")
				if got.Status != 404 && got.Status != 422 {
					t.Errorf("%s %s: %d %s", r.method, path, got.Status, got.Body)
				}
			}
		}
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

func TestEveryPrefixIsGuarded(t *testing.T) {
	routes, prefixes := arthttp.RoutesWith(testGuards(), &fakeService{})
	h := httpx.NewRouter(routes, prefixes, httpx.NotFound())
	if len(prefixes) != len(arthttp.TokenPrefixes) {
		t.Fatalf("prefixes %v, token prefixes %v", prefixes, arthttp.TokenPrefixes)
	}
	paths := []string{"/api/artifacts/skill", "/api/artifacts/skill/deploy/file", "/api/artifacts/nothing/at/all"}
	for _, p := range arthttp.TokenPrefixes {
		paths = append(paths, p, p+"/x")
	}
	for _, p := range paths {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 401 {
			t.Errorf("GET %s without a principal: %d %s", p, rec.Code, rec.Body)
		}
	}
	if arthttp.UploadPrefix != "/api/artifacts" {
		t.Fatalf("UploadPrefix = %q", arthttp.UploadPrefix)
	}
}

func TestADomainErrorKeepsItsCode(t *testing.T) {
	e := newEnv(t)
	e.svc.err = kernel.NewDomainError("not_found", `skill "deploy" not found`)
	wantReply(t, e.do("GET", "/api/artifacts/skill/deploy", nil), 404, errBody("not_found", `skill "deploy" not found`))
}

// maxBytes cuts a body as httpx.BodyLimit does.
func maxBytes(rc io.ReadCloser, n int64) io.ReadCloser { return http.MaxBytesReader(nil, rc, n) }
