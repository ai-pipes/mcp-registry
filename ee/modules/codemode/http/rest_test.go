// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// serve sends one request through the routes as p.
func serve(t *testing.T, d app.Deps, p identity.Principal, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	as := func(*http.Request) (identity.Principal, bool) { return p, true }
	h := httpx.NewRouter(routes(d, as), nil, httpx.NotFound())
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func digestOf(t *testing.T, raw string) string {
	t.Helper()
	d, err := fakeDigest{}.DigestJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// getRepoPack is a contract file of "git" with a pinned contract of get_repo.
func getRepoPack(t *testing.T) string {
	return `{"contractVersion":1,"name":"git-mcp","version":"1.2.3","tools":[` +
		`{"tool":"get_repo","inputSchemaSha256":"` + digestOf(t, plainInput) + `","decode":"json-text",` +
		`"variants":[{"when":{},"output":{"type":"object","properties":{"name":{"type":"string"}}}}]}]}`
}

// errorBody is {"error":{"code","message","issues"}}.
type errorBody struct {
	Error struct {
		Kind    string `json:"code"`
		Message string `json:"message"`
		Issues  []struct {
			Pointer string `json:"pointer"`
			Reason  string `json:"reason"`
		} `json:"issues"`
	} `json:"error"`
}

func decodeError(t *testing.T, w *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var e errorBody
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("not an error body: %s", w.Body)
	}
	return e
}

func TestRoutesAreTheEightOfDesign11(t *testing.T) {
	var got []string
	for _, r := range Routes(newFixture().d) {
		got = append(got, r.Method+" "+r.Path)
	}
	want := "GET /api/codemode/tools,PUT /api/codemode/contracts/{server},GET /api/codemode/stubs," +
		"PUT /api/codemode/tools/{server}/{tool},DELETE /api/codemode/tools/{server}/{tool},GET /api/codemode/runs," +
		"GET /api/codemode/settings,PUT /api/codemode/settings"
	if strings.Join(got, ",") != want {
		t.Errorf("routes %v", got)
	}
}

func TestAMemberIsForbiddenEverywhere(t *testing.T) {
	f := newFixture()
	for _, c := range []struct{ method, target, body string }{
		{http.MethodGet, "/api/codemode/tools?server=git", ""},
		{http.MethodPut, "/api/codemode/contracts/git", getRepoPack(t)},
		{http.MethodGet, "/api/codemode/stubs?server=git", ""},
		{http.MethodPut, "/api/codemode/tools/git/get_repo", `{"contractSha256":"a","inputSchemaSha256":"b"}`},
		{http.MethodDelete, "/api/codemode/tools/git/get_repo", ""},
		{http.MethodGet, "/api/codemode/runs", ""},
		{http.MethodGet, "/api/codemode/settings", ""},
		{http.MethodPut, "/api/codemode/settings", validLimitsBody},
	} {
		w := serve(t, f.d, member, c.method, c.target, c.body)
		if w.Code != http.StatusForbidden || decodeError(t, w).Error.Kind != "forbidden" {
			t.Errorf("%s %s: %d %s", c.method, c.target, w.Code, w.Body)
		}
	}
}

// A member's PUT is refused before its body is read: a body that is not JSON, or limits out of
// bounds, still get the 403, never a 400 or a 422 that would describe the limits.
func TestAMembersPutSettingsIsForbiddenWhateverItsBody(t *testing.T) {
	f := newFixture()
	for _, body := range []string{"not json", `{"limits":{"scriptBytes":1}}`, `{}`} {
		w := serve(t, f.d, member, http.MethodPut, "/api/codemode/settings", body)
		if w.Code != http.StatusForbidden || decodeError(t, w).Error.Kind != "forbidden" {
			t.Errorf("%q: %d %s", body, w.Code, w.Body)
		}
	}
	if f.settings.saved() != 0 {
		t.Fatal("a member's PUT was stored")
	}
}

func TestWithoutAPrincipalIsUnauthenticated(t *testing.T) {
	h := httpx.NewRouter(routes(newFixture().d, func(*http.Request) (identity.Principal, bool) { return identity.Principal{}, false }), nil, httpx.NotFound())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/codemode/runs", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("got %d", w.Code)
	}
}

func TestListToolsRendersToolStatus(t *testing.T) {
	f := newFixture()
	w := serve(t, f.d, admin, http.MethodGet, "/api/codemode/tools?server=git", "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got []map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got) != 2 {
		t.Fatalf("%s", w.Body)
	}
	repo, list := got[0], got[1]
	for k, want := range map[string]string{
		"server": `"git"`, "tool": `"get_repo"`, "function": `"git_get_repo"`, "source": `null`, "state": `"no_contract"`,
		"reason": `"the tool has no contract"`, "readOnlyHint": `null`, "contractSha256": `null`,
		"inputSchemaSha256": `"` + digestOf(t, plainInput) + `"`,
		"checks":            `{"high":0,"warnings":1,"findings":[{"rule":"hidden-text","severity":"warning","path":"description","line":null,"description":"hidden text"}]}`,
	} {
		if string(repo[k]) != want {
			t.Errorf("get_repo %s = %s, want %s", k, repo[k], want)
		}
	}
	if !strings.Contains(w.Body.String(), `"source":null`) {
		t.Error(`no "source":null`)
	}
	for k, want := range map[string]string{"source": `"upstream"`, "state": `"ready"`, "readOnlyHint": `true`} {
		if string(list[k]) != want {
			t.Errorf("list_repos %s = %s, want %s", k, list[k], want)
		}
	}
	if _, ok := list["reason"]; ok {
		t.Error("an empty reason is not omitted")
	}
	if _, ok := list["checks"]; ok {
		t.Error("checks without findings are not omitted")
	}
	if string(list["contractSha256"]) == "null" {
		t.Error("an upstream contract has a hash")
	}
}

func TestQueriesAreChecked(t *testing.T) {
	f := newFixture()
	for _, target := range []string{
		"/api/codemode/tools", "/api/codemode/stubs?server=",
		"/api/codemode/runs?beforeId=11111111-1111-4111-8111-111111111111",
		"/api/codemode/runs?before=yesterday", "/api/codemode/runs?limit=0", "/api/codemode/runs?limit=501",
		"/api/codemode/runs?before=2026-12-22T12:00:00Z&beforeId=7",
	} {
		w := serve(t, f.d, admin, http.MethodGet, target, "")
		if w.Code != http.StatusUnprocessableEntity || decodeError(t, w).Error.Kind != "invalid_request" {
			t.Errorf("%s: %d %s", target, w.Code, w.Body)
		}
	}
}

func TestUnknownServerIsNotFound(t *testing.T) {
	w := serve(t, newFixture().d, admin, http.MethodGet, "/api/codemode/tools?server=nope", "")
	if w.Code != http.StatusNotFound {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestImportContracts(t *testing.T) {
	f := newFixture()
	w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/contracts/git", getRepoPack(t))
	if w.Code != http.StatusOK || w.Body.String() != `{"tools":[{"tool":"get_repo","result":"ready"}]}` {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(f.reg.contracts["git"]) != 1 {
		t.Error("nothing stored")
	}
}

func TestImportContractsRefusesWithEveryIssue(t *testing.T) {
	f := newFixture()
	file := `{"contractVersion":2,"name":"","version":"1","tools":[{"tool":"x"}]}`
	_, issues := domain.ParsePack([]byte(file))
	if len(issues) < 2 {
		t.Fatalf("the fixture should have several issues: %v", issues)
	}
	w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/contracts/git", file)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	e := decodeError(t, w)
	if e.Error.Kind != "invalid_contract" || e.Error.Message == "" || len(e.Error.Issues) != len(issues) {
		t.Fatalf("%s", w.Body)
	}
	for i, is := range issues {
		if e.Error.Issues[i].Pointer != is.Pointer || e.Error.Issues[i].Reason != is.Reason {
			t.Errorf("issue %d: %+v, want %+v", i, e.Error.Issues[i], is)
		}
	}
	w = serve(t, f.d, admin, http.MethodPut, "/api/codemode/contracts/git", "nope")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"issues":[{"pointer":"","reason":"the file is not valid JSON"}]`) {
		t.Errorf("the root pointer is not written: %s", w.Body)
	}
	if len(f.reg.contracts["git"]) != 0 {
		t.Error("a refused file was stored")
	}
}

func TestStubsArePlainText(t *testing.T) {
	f := newFixture()
	w := serve(t, f.d, admin, http.MethodGet, "/api/codemode/stubs?server=git", "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("%d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		w.Header().Get("Content-Security-Policy") != "sandbox; default-src 'none'; frame-ancestors 'none'" {
		t.Errorf("headers %v", w.Header())
	}
	if !strings.Contains(w.Body.String(), "git_list_repos") {
		t.Errorf("stubs: %s", w.Body)
	}
}

// toolOf is one tool of GET tools.
func toolOf(t *testing.T, d app.Deps, name string) map[string]json.RawMessage {
	t.Helper()
	w := serve(t, d, admin, http.MethodGet, "/api/codemode/tools?server=git", "")
	var got []map[string]json.RawMessage
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	for _, g := range got {
		if string(g["tool"]) == `"`+name+`"` {
			return g
		}
	}
	t.Fatalf("no tool %s", name)
	return nil
}

func enableBody(tool map[string]json.RawMessage, extra string) string {
	return `{"contractSha256":` + string(tool["contractSha256"]) + `,"inputSchemaSha256":` + string(tool["inputSchemaSha256"]) + extra + `}`
}

func TestEnableAndDisable(t *testing.T) {
	f := newFixture()
	list := toolOf(t, f.d, "list_repos")
	w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/list_repos", enableBody(list, `,"paging":"none"`))
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var st map[string]json.RawMessage
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if string(st["state"]) != `"enabled"` || string(st["tool"]) != `"list_repos"` {
		t.Errorf("%s", w.Body)
	}
	if got := f.reg.enabled["git.list_repos"]; string(got.Paging) != `"none"` {
		t.Errorf("paging %s", got.Paging)
	}

	w = serve(t, f.d, admin, http.MethodDelete, "/api/codemode/tools/git/list_repos", "")
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = serve(t, f.d, admin, http.MethodDelete, "/api/codemode/tools/git/list_repos", "")
	if w.Code != http.StatusNotFound {
		t.Errorf("disable twice: %d", w.Code)
	}
}

func TestEnableConfirmsReadsOnly(t *testing.T) {
	f := newFixture()
	if w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/contracts/git", getRepoPack(t)); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	repo := toolOf(t, f.d, "get_repo")
	w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/get_repo", enableBody(repo, ""))
	if w.Code != http.StatusUnprocessableEntity || decodeError(t, w).Error.Kind != app.CodeInvalidConfirmation {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/get_repo", enableBody(repo, `,"confirmReadsOnly":false`))
	if w.Code != http.StatusUnprocessableEntity || decodeError(t, w).Error.Kind != "invalid_request" {
		t.Fatalf("false: %d %s", w.Code, w.Body)
	}
	w = serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/get_repo", enableBody(repo, `,"confirmReadsOnly":true`))
	if w.Code != http.StatusOK || !f.reg.enabled["git.get_repo"].ConfirmedReadsOnly {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestEnableBodyIsChecked(t *testing.T) {
	f := newFixture()
	for _, body := range []string{`{}`, `{"contractSha256":"a"}`, `{"contractSha256":1,"inputSchemaSha256":"b"}`, `nope`} {
		w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/list_repos", body)
		if w.Code != http.StatusUnprocessableEntity || decodeError(t, w).Error.Kind != "invalid_request" {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}

func TestUseCaseCodesAreTheirStatus(t *testing.T) {
	codes := []string{
		app.CodeForbidden, app.CodeNotFound, app.CodeInvalidState, app.CodeVersionConflict,
		app.CodeInvalidConfirmation, app.CodeInvalidPaging, app.CodeExists,
	}
	for _, code := range codes {
		f := newFixture()
		f.cat.err = kernel.NewDomainError(code, "refused")
		for _, c := range []struct{ method, target, body string }{
			{http.MethodGet, "/api/codemode/tools?server=git", ""},
			{http.MethodPut, "/api/codemode/contracts/git", getRepoPack(t)},
			{http.MethodGet, "/api/codemode/stubs?server=git", ""},
			{http.MethodPut, "/api/codemode/tools/git/list_repos", `{"contractSha256":"a","inputSchemaSha256":"b"}`},
		} {
			w := serve(t, f.d, admin, c.method, c.target, c.body)
			if w.Code != httpx.StatusFor(code) || decodeError(t, w).Error.Kind != code {
				t.Errorf("%s %s %s: %d %s", code, c.method, c.target, w.Code, w.Body)
			}
		}
	}
	// The real paths of the use case: a changed hash, a paging for a pinned contract, no contract.
	f := newFixture()
	list := toolOf(t, f.d, "list_repos")
	w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/list_repos", `{"contractSha256":"x","inputSchemaSha256":`+string(list["inputSchemaSha256"])+`}`)
	if w.Code != http.StatusConflict || decodeError(t, w).Error.Kind != app.CodeVersionConflict {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	w = serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/list_repos", enableBody(list, ""))
	if w.Code != http.StatusUnprocessableEntity || decodeError(t, w).Error.Kind != app.CodeInvalidPaging {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	w = serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/get_repo", `{"contractSha256":"a","inputSchemaSha256":"b"}`)
	if w.Code != http.StatusUnprocessableEntity || decodeError(t, w).Error.Kind != app.CodeInvalidState {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	w = serve(t, f.d, admin, http.MethodPut, "/api/codemode/tools/git/nope", `{"contractSha256":"a","inputSchemaSha256":"b"}`)
	if w.Code != http.StatusNotFound {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestUnexpectedErrorsAre500(t *testing.T) {
	f := newFixture()
	f.cat.err = errors.New("catalog down")
	w := serve(t, f.d, admin, http.MethodGet, "/api/codemode/tools?server=git", "")
	if w.Code != http.StatusInternalServerError {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestListRuns(t *testing.T) {
	f := newFixture()
	started := time.Date(2026, 12, 22, 11, 59, 58, 123_000_000, time.UTC)
	f.runs.page = []app.RunRecord{
		{
			ID: "22222222-2222-4222-8222-222222222222", UserID: "u-1", TokenID: "t-1", RequestID: "req-1",
			StartedAt: started, Duration: 1500 * time.Millisecond, CodeSHA256: "abc", CodeBytes: 42,
			Functions: []string{"git_list_repos"}, Calls: 3, Outcome: domain.OutcomeOK,
		},
		{ID: "33333333-3333-4333-8333-333333333333", UserID: "u-2", StartedAt: started, Outcome: domain.OutcomeCancelled},
	}
	w := serve(t, f.d, admin, http.MethodGet, "/api/codemode/runs?before=2026-12-22T12:00:00Z&beforeId=44444444-4444-4444-8444-444444444444&limit=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	want := `{"runs":[` +
		`{"id":"22222222-2222-4222-8222-222222222222","userId":"u-1","tokenId":"t-1","requestId":"req-1","startedAt":"2026-12-22T11:59:58.123Z","durationMs":1500,"codeSha256":"abc","codeBytes":42,"functions":["git_list_repos"],"calls":3,"outcome":"ok"},` +
		`{"id":"33333333-3333-4333-8333-333333333333","userId":"u-2","tokenId":null,"requestId":null,"startedAt":"2026-12-22T11:59:58.123Z","durationMs":0,"codeSha256":"","codeBytes":0,"functions":[],"calls":0,"outcome":"cancelled"}]}`
	if w.Body.String() != want {
		t.Errorf("got  %s\nwant %s", w.Body, want)
	}
	q := f.runs.listed[0]
	if q.Limit != 2 || q.Before == nil || !q.Before.Equal(now) || q.BeforeID == nil || *q.BeforeID != "44444444-4444-4444-8444-444444444444" {
		t.Errorf("query %+v", q)
	}

	w = serve(t, f.d, admin, http.MethodGet, "/api/codemode/runs", "")
	if w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	if q := f.runs.listed[1]; q.Limit != defaultRunsLimit || q.Before != nil || q.BeforeID != nil {
		t.Errorf("default query %+v", q)
	}
	f.runs.page = nil
	if w = serve(t, f.d, admin, http.MethodGet, "/api/codemode/runs", ""); w.Body.String() != `{"runs":[]}` {
		t.Errorf("empty: %s", w.Body)
	}
}

func TestBodyOverTheLimitIs413(t *testing.T) {
	f := newFixture()
	h := httpx.Chain(httpx.NewRouter(routes(f.d, func(*http.Request) (identity.Principal, bool) { return admin, true }), nil, httpx.NotFound()), httpx.BodyLimit(16))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/codemode/contracts/git", io.NopCloser(strings.NewReader(getRepoPack(t)))))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

// validLimitsBody is a PUT of the default limits with a cap of 3 and 50 calls.
const validLimitsBody = `{"limits":{"scriptBytes":65536,"runTimeoutMs":120000,"cpuMs":10000,"memoryBytes":67108864,` +
	`"maxCalls":50,"resultBytes":24000,"answerBytes":2097152,"runsPerPerson":3}}`

const (
	defaultLimitsJSON = `{"scriptBytes":65536,"runTimeoutMs":120000,"cpuMs":10000,"memoryBytes":67108864,` +
		`"maxCalls":1000,"resultBytes":24000,"answerBytes":2097152,"runsPerPerson":null}`
	boundsJSON = `{"scriptBytes":{"min":1024,"max":262144},"runTimeoutMs":{"min":10000,"max":600000},` +
		`"cpuMs":{"min":1000,"max":60000},"memoryBytes":{"min":16777216,"max":268435456},"maxCalls":{"min":1,"max":10000},` +
		`"resultBytes":{"min":1000,"max":100000},"answerBytes":{"min":65536,"max":2097152},"runsPerPerson":{"min":1,"max":100}}`
)

func TestGetSettingsShape(t *testing.T) {
	f := newFixture()
	w := serve(t, f.d, admin, http.MethodGet, "/api/codemode/settings", "")
	want := `{"limits":` + defaultLimitsJSON + `,"defaults":` + defaultLimitsJSON + `,"bounds":` + boundsJSON + `}`
	if w.Code != http.StatusOK || w.Body.String() != want {
		t.Fatalf("%d %s\nwant %s", w.Code, w.Body, want)
	}
}

func TestPutSettingsStoresAndAudits(t *testing.T) {
	f := newFixture()
	w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/settings", validLimitsBody)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got struct {
		Limits   map[string]any `json:"limits"`
		Defaults map[string]any `json:"defaults"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Limits["maxCalls"] != float64(50) ||
		got.Limits["runsPerPerson"] != float64(3) || got.Defaults["maxCalls"] != float64(1000) {
		t.Fatalf("body %s (%v)", w.Body, err)
	}
	if f.settings.stored == nil || f.settings.stored.MaxCalls != 50 || *f.settings.stored.RunsPerPerson != 3 {
		t.Fatalf("stored %+v", f.settings.stored)
	}
	if len(f.settings.audit) != 1 || f.settings.audit[0].Action != "codemode.limits_update" {
		t.Fatalf("audit %+v", f.settings.audit)
	}
	// The cap off again: null.
	off := strings.Replace(validLimitsBody, `"runsPerPerson":3`, `"runsPerPerson":null`, 1)
	if w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/settings", off); w.Code != http.StatusOK || f.settings.stored.RunsPerPerson != nil {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
}

// fieldErrors is the 422 of refused limits.
type fieldErrors struct {
	Error struct {
		Kind    string `json:"code"`
		Message string `json:"message"`
		Fields  []struct {
			Field  string `json:"field"`
			Reason string `json:"reason"`
		} `json:"fields"`
	} `json:"error"`
}

func TestPutSettingsRefusesEveryBadField(t *testing.T) {
	for name, c := range map[string]struct {
		body   string
		fields string
	}{
		"out of bounds": {
			`{"limits":{"scriptBytes":1,"runTimeoutMs":120000,"cpuMs":10000,"memoryBytes":67108864,"maxCalls":0,` +
				`"resultBytes":24000,"answerBytes":2097153,"runsPerPerson":101}}`,
			"scriptBytes,maxCalls,answerBytes,runsPerPerson",
		},
		"missing, wrong type, unknown": {
			`{"limits":{"scriptBytes":"big","runTimeoutMs":1.5,"cpuMs":10000,"memoryBytes":67108864,"maxCalls":5,` +
				`"resultBytes":24000,"answerBytes":2097152,"extra":1}}`,
			"scriptBytes,runTimeoutMs,runsPerPerson,extra",
		},
		"no limits": {`{}`, "limits"},
	} {
		f := newFixture()
		w := serve(t, f.d, admin, http.MethodPut, "/api/codemode/settings", c.body)
		var e fieldErrors
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != http.StatusUnprocessableEntity || e.Error.Kind != "invalid_limits" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
			continue
		}
		var got []string
		for _, fe := range e.Error.Fields {
			if fe.Reason == "" {
				t.Errorf("%s: %s has no reason", name, fe.Field)
			}
			got = append(got, fe.Field)
		}
		if strings.Join(got, ",") != c.fields {
			t.Errorf("%s: fields %v, want %s", name, got, c.fields)
		}
		if f.settings.stored != nil || len(f.settings.audit) != 0 {
			t.Errorf("%s: refused limits were stored", name)
		}
	}
}
