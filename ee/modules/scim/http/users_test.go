// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// alice is her userName and email.
const alice = "alice" + "@" + "example.com"

const aliceID = "0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f"

// people is one person (alice) the directory may create, link and change; err fails every call.
type people struct {
	view      *identity.DirectoryView
	err       error
	admin     bool
	groupsErr error                        // ApplyDirectoryGroups fails with it
	batches   [][]identity.DirectoryGroups // what ApplyDirectoryGroups got
}

func (p *people) ProvisionDirectoryPerson(_ context.Context, in identity.DirectoryPerson) (identity.DirectoryResult, error) {
	if p.err != nil {
		return identity.DirectoryResult{}, p.err
	}
	p.view = &identity.DirectoryView{UserID: aliceID, Sub: in.Sub, Name: in.Name, Email: in.Email, Active: in.Active, DirectoryManaged: true}
	return identity.DirectoryResult{UserID: aliceID, Created: true}, nil
}

func (p *people) UpdateDirectoryProfile(_ context.Context, _, name string, email *string) error {
	p.view.Name, p.view.Email = name, email
	return nil
}

func (p *people) SetDirectoryActive(_ context.Context, _ string, active bool) error {
	if !active && p.admin {
		return kernel.NewDomainError(identity.CodeLastAdmin, "the change would leave no active admin")
	}
	p.view.Active = active
	return nil
}

func (p *people) DirectoryPersonOf(_ context.Context, id string) (identity.DirectoryView, error) {
	if p.err != nil {
		return identity.DirectoryView{}, p.err
	}
	if p.view == nil || id != aliceID {
		return identity.DirectoryView{}, kernel.NewDomainError("not_found", "user not found")
	}
	return *p.view, nil
}

func (p *people) DirectoryPeopleOf(_ context.Context, ids []string) (map[string]identity.DirectoryView, error) {
	if p.err != nil {
		return nil, p.err
	}
	out := map[string]identity.DirectoryView{}
	for _, id := range ids {
		if p.view != nil && id == aliceID {
			out[id] = *p.view
		}
	}
	return out, nil
}

func (p *people) DirectoryPersonBySub(context.Context, string) (*identity.DirectoryView, error) {
	return nil, p.err
}

func (p *people) ApplyDirectoryGroups(_ context.Context, batch []identity.DirectoryGroups) error {
	if p.groupsErr != nil {
		return p.groupsErr
	}
	p.batches = append(p.batches, batch)
	return nil
}

type userStore struct{ rec *app.UserRecord }

func (s *userStore) ByID(_ context.Context, id string) (*app.UserRecord, error) {
	if s.rec != nil && s.rec.UserID == id {
		return s.rec, nil
	}
	return nil, nil
}

func (s *userStore) ByUserName(_ context.Context, name string) (*app.UserRecord, error) {
	if s.rec != nil && strings.EqualFold(s.rec.UserName, name) {
		return s.rec, nil
	}
	return nil, nil
}

func (s *userStore) Put(_ context.Context, rec app.UserRecord) (*app.UserRecord, error) {
	rec.CreatedAt = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	rec.UpdatedAt = time.Date(2026, 12, 7, 11, 0, 0, 123e6, time.UTC)
	s.rec = &rec
	return &rec, nil
}

func (s *userStore) Delete(context.Context, string) error {
	s.rec = nil
	return nil
}

func (s *userStore) List(_ context.Context, f *domain.Filter, offset, limit int) ([]app.UserRecord, int, error) {
	if s.rec == nil || (f != nil && f.Value != s.rec.UserName) {
		return nil, 0, nil
	}
	if offset > 0 || limit == 0 {
		return nil, 1, nil
	}
	return []app.UserRecord{*s.rec}, 1, nil
}

type audit struct{ entries []kernel.AuditEntry }

func (a *audit) Record(_ context.Context, e kernel.AuditEntry) error {
	a.entries = append(a.entries, e)
	return nil
}

type usersFixture struct {
	people *people
	store  *userStore
	audit  *audit
	logs   *strings.Builder
	h      http.Handler
}

func newUsersFixture() *usersFixture {
	f := &usersFixture{people: &people{}, store: &userStore{}, audit: &audit{}, logs: &strings.Builder{}}
	d := app.Deps{People: f.people, Users: f.store, Audit: f.audit}
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	f.h = httpx.NewRouter(UserRoutes(d, "https://gw.example.com/", logger), nil, http.NotFoundHandler())
	return f
}

func (f *usersFixture) do(method, target, contentType, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

const aliceBody = `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":"alice-oid",
	"userName":"` + alice + `","active":true,"displayName":"Alice",
	"emails":[{"value":"` + alice + `","type":"work","primary":true}],"name":{"formatted":"Alice A"}}`

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
	return m
}

func TestPostUserAnswers201WithTheResource(t *testing.T) {
	f := newUsersFixture()
	w := f.do(http.MethodPost, UsersPath, "application/scim+json; charset=utf-8", aliceBody)
	if w.Code != 201 || w.Header().Get("Content-Type") != ContentType || w.Header().Get("Location") != "https://gw.example.com/scim/v2/Users/"+aliceID {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body.String())
	}
	want := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"id":"` + aliceID + `","externalId":"alice-oid",` +
		`"userName":"` + alice + `","displayName":"Alice","name":{"formatted":"Alice"},` +
		`"emails":[{"value":"` + alice + `","type":"work","primary":true}],"active":true,` +
		`"meta":{"resourceType":"User","created":"2026-12-07T10:00:00.000Z","lastModified":"2026-12-07T11:00:00.123Z",` +
		`"location":"https://gw.example.com/scim/v2/Users/` + aliceID + `"}}`
	if got := w.Body.String(); got != want {
		t.Errorf("body\n%s\nwant\n%s", got, want)
	}
	// The same userName again.
	w = f.do(http.MethodPost, UsersPath, "application/json", aliceBody)
	if m := decode(t, w); w.Code != 409 || m["scimType"] != "uniqueness" || m["status"] != "409" {
		t.Errorf("again: %d %v", w.Code, m)
	}
}

func TestPostUserRefusesWhatItCannotRead(t *testing.T) {
	f := newUsersFixture()
	for _, c := range []struct {
		ct, body string
		status   int
		scimType string
	}{
		{"text/plain", aliceBody, 415, ""},
		{"application/scim+json; =", aliceBody, 415, ""},
		{"", `not json`, 400, "invalidSyntax"},
		{"", `[1]`, 400, "invalidSyntax"},
		{"", `null`, 400, "invalidSyntax"},
		{"", `{} {}`, 400, "invalidSyntax"},
		{"", `{"active":true}`, 400, "invalidValue"},
	} {
		w := f.do(http.MethodPost, UsersPath, c.ct, c.body)
		m := decode(t, w)
		if w.Code != c.status || (c.scimType != "" && m["scimType"] != c.scimType) {
			t.Errorf("%q %q: %d %v", c.ct, c.body, w.Code, m)
		}
	}
	if f.people.view != nil {
		t.Error("a refused body provisioned")
	}
}

func TestGetListPutPatchDeleteUser(t *testing.T) {
	f := newUsersFixture()
	f.do(http.MethodPost, UsersPath, "", aliceBody)
	one := UsersPath + "/" + aliceID

	if w := f.do(http.MethodGet, one, "", ""); w.Code != 200 || decode(t, w)["userName"] != alice {
		t.Errorf("get: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(http.MethodGet, UsersPath+"/nope", "", ""); w.Code != 404 || decode(t, w)["detail"] != "user not found" {
		t.Errorf("get unknown: %d %s", w.Code, w.Body.String())
	}

	w := f.do(http.MethodGet, UsersPath+`?filter=userName+eq+%22`+alice+`%22&startIndex=1&count=10`, "", "")
	want := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:ListResponse"],"totalResults":1,"startIndex":1,"itemsPerPage":1,"Resources":[`
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), want) {
		t.Errorf("list: %d %s", w.Code, w.Body.String())
	}
	w = f.do(http.MethodGet, UsersPath+`?startIndex=5`, "", "")
	if m := decode(t, w); w.Code != 200 || m["totalResults"] != float64(1) || m["itemsPerPage"] != float64(0) || m["startIndex"] != float64(5) {
		t.Errorf("past the end: %s", w.Body.String())
	}
	for _, q := range []string{"?count=x", "?startIndex=1.5", `?filter=displayName+eq+%22x%22`} {
		if w := f.do(http.MethodGet, UsersPath+q, "", ""); w.Code != 400 {
			t.Errorf("list %s: %d", q, w.Code)
		}
	}

	w = f.do(http.MethodPut, one, "", strings.Replace(aliceBody, `"displayName":"Alice"`, `"displayName":"Alice P"`, 1))
	if w.Code != 200 || decode(t, w)["displayName"] != "Alice P" {
		t.Errorf("put: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(http.MethodPut, one, "", `nope`); w.Code != 400 {
		t.Errorf("put bad body: %d", w.Code)
	}
	if w := f.do(http.MethodPut, UsersPath+"/nope", "", aliceBody); w.Code != 404 {
		t.Errorf("put unknown: %d", w.Code)
	}

	entra := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`
	w = f.do(http.MethodPatch, one, "application/scim+json", entra)
	if m := decode(t, w); w.Code != 200 || m["active"] != false || f.people.view.Active {
		t.Errorf("patch: %d %v", w.Code, m)
	}
	okta := `{"operations":[{"OP":"replace","Value":{"active":true}}]}`
	if w := f.do(http.MethodPatch, one, "", okta); w.Code != 200 || !f.people.view.Active {
		t.Errorf("patch okta: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []string{`{}`, `{"Operations":[]}`, `{"Operations":[1]}`, `{"Operations":[{"op":"replace","path":5}]}`, `x`, `{"Operations":[{"op":"jump","path":"active"}]}`} {
		if w := f.do(http.MethodPatch, one, "", body); w.Code != 400 {
			t.Errorf("patch %s: %d", body, w.Code)
		}
	}
	if w := f.do(http.MethodPatch, UsersPath+"/nope", "", entra); w.Code != 404 {
		t.Errorf("patch unknown: %d", w.Code)
	}

	if w := f.do(http.MethodDelete, one, "", ""); w.Code != 204 || f.people.view.Active || w.Body.Len() != 0 {
		t.Errorf("delete: %d", w.Code)
	}
	if w := f.do(http.MethodDelete, UsersPath+"/nope", "", ""); w.Code != 404 {
		t.Errorf("delete unknown: %d", w.Code)
	}
}

func TestTheLastAdminRefusal(t *testing.T) {
	f := newUsersFixture()
	f.do(http.MethodPost, UsersPath, "", aliceBody)
	f.people.admin = true
	w := f.do(http.MethodDelete, UsersPath+"/"+aliceID, "", "")
	want := `{"detail":"the change would leave no active administrator; fix it in the identity provider","schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"409"}`
	if w.Code != 409 || w.Body.String() != want {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	if len(f.audit.entries) != 1 || f.audit.entries[0].Action != "scim.change_refused" {
		t.Errorf("audit %+v", f.audit.entries)
	}
}

func TestAnUnexpectedFailureIsA500WithoutItsText(t *testing.T) {
	f := newUsersFixture()
	f.people.err = errors.New("db down near " + alice)
	for _, c := range []struct{ method, target, body string }{
		{http.MethodPost, UsersPath, aliceBody},
		{http.MethodGet, UsersPath + "/" + aliceID, ""},
	} {
		w := f.do(c.method, c.target, "", c.body)
		if w.Code != 500 || strings.Contains(w.Body.String(), "db down") {
			t.Errorf("%s: %d %s", c.method, w.Code, w.Body.String())
		}
	}
	if strings.Contains(f.logs.String(), "db down") || !strings.Contains(f.logs.String(), "scim: unhandled error") {
		t.Errorf("log %s", f.logs.String())
	}
}

// A body cut by a size limit while it is read is a 413 SCIM error (no scimType), never a 400.
func TestAnOversizedBodyIsA413(t *testing.T) {
	f := newUsersFixture()
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		target := UsersPath
		if method == http.MethodPatch {
			target = UsersPath + "/" + aliceID
		}
		r := httptest.NewRequest(method, target, strings.NewReader(`{"userName":"`+strings.Repeat("a", 4096)+`"}`))
		r.Header.Set("Content-Type", ContentType)
		w := httptest.NewRecorder()
		r.Body = http.MaxBytesReader(w, r.Body, 64)
		f.h.ServeHTTP(w, r)
		m := decode(t, w)
		if w.Code != 413 || m["status"] != "413" || m["detail"] != "request body too large" || m["scimType"] != nil ||
			w.Header().Get("Content-Type") != ContentType {
			t.Errorf("%s: %d %v", method, w.Code, m)
		}
	}
}

// nulError is what the driver answers for a text with a NUL.
type nulError struct{}

func (nulError) Error() string    { return "secret-value" }
func (nulError) SQLState() string { return "22021" }

func TestTextTheDatabaseCannotHoldIsA400(t *testing.T) {
	w := httptest.NewRecorder()
	answerError(w, httptest.NewRequest("POST", "/scim/v2/Users", nil), slog.New(slog.DiscardHandler), fmt.Errorf("insert: %w", nulError{}))
	if w.Code != 400 || !strings.Contains(w.Body.String(), domain.ScimTypeInvalidValue) || strings.Contains(w.Body.String(), "secret-value") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
