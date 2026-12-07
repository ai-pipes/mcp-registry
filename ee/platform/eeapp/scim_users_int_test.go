// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	scimhttp "github.com/ai-pipes/mcp-registry/ee/modules/scim/http"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	iddomain "github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/jackc/pgx/v5/pgxpool"
)

// scimUsers is the User and Group resources over a real database and the real identity module
// (OIDC_LOGIN_GROUP staff, OIDC_ADMIN_GROUP admins).
type scimUsers struct {
	pool *pgxpool.Pool
	id   idapp.Deps
	d    scimapp.Deps
	h    http.Handler
}

// routes builds the handler of the User and Group resources over d, with the audit via scim.
func routes(d scimapp.Deps) http.Handler {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	viaSCIM := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(kernel.WithAuditVia(r.Context(), kernel.AuditViaSCIM)))
		})
	}
	return httpx.NewRouter(append(scimhttp.UserRoutes(d, "https://gw.example.com", logger), scimhttp.GroupRoutes(d, "https://gw.example.com", logger)...),
		[]httpx.Prefix{{Path: "/scim/v2", Middleware: []httpx.Middleware{viaSCIM}}}, http.NotFoundHandler())
}

func newSCIMUsers(t *testing.T) *scimUsers {
	t.Helper()
	pool := eeDatabase(t)
	own, err := pgxpool.New(context.Background(), pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(own.Close)
	return newSCIMUsersWith(t, pool, func(rt app.Runtime) scimapp.Deps { return scimDeps(rt, own) })
}

// newSCIMUsersWith is newSCIMUsers on pool (identity's and the audit's), the SCIM ports built by
// scim from the runtime.
func newSCIMUsersWith(t *testing.T, pool *pgxpool.Pool, scim func(app.Runtime) scimapp.Deps) *scimUsers {
	t.Helper()
	clock := kernel.SystemClock{}
	auditLog := audit.NewPgAuditLog(pool)
	pg := idinfra.NewPg(pool, clock)
	id := idapp.Deps{
		Users: pg.Users, Groups: pg.Groups, Directory: pg.Directory, DirectoryMode: &idapp.DirectoryMode{},
		Tokens: pg.Tokens, Sessions: pg.Sessions, PendingLogins: pg.PendingLogins, LoginLinks: pg.LoginLinks, OAuth: pg.OAuth,
		Policy: iddomain.GroupPolicy{LoginGroup: "staff", AdminGroup: "admins"},
		Hasher: pg.Hasher, Random: pg.Random, TokenLimiter: pg.TokenLimiter, LinkLimiter: pg.LinkLimiter,
		CallbackLimiter: pg.CallbackLimiter, TokenLockAuditLimiter: pg.TokenLockAuditLimiter,
		Audit: auditLog, Clock: clock, TokenMaxDays: 90, Metrics: kernel.NoMetrics,
	}
	service := identity.New(id, identity.Options{})
	service.EnableDirectoryMode()
	d := scim(app.Runtime{Pool: pool, Clock: clock, Metrics: kernel.NoMetrics, Audit: auditLog})
	d.People = service
	return &scimUsers{pool: pool, id: id, d: d, h: routes(d)}
}

func (s *scimUsers) do(t *testing.T, method, target, body string) (int, map[string]any) {
	t.Helper()
	return s.doCtx(context.Background(), t, method, target, body)
}

// doCtx is do with the request's context ctx.
func (s *scimUsers) doCtx(ctx context.Context, t *testing.T, method, target, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", scimhttp.ContentType)
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	var m map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatalf("%s %s: %d %q", method, target, w.Code, w.Body.String())
		}
	}
	return w.Code, m
}

// provision creates a person the way create-user does and gives them an sk_ token.
func (s *scimUsers) provision(t *testing.T, sub string, choice iddomain.RoleChoice) (string, kernel.Secret) {
	t.Helper()
	ctx := kernel.WithAuditVia(context.Background(), kernel.AuditViaCLI)
	res, err := idapp.ProvisionUser(ctx, s.id, idapp.ProvisionInput{Sub: sub, Name: sub, Role: choice})
	if err != nil {
		t.Fatal(err)
	}
	p, err := idapp.ActAs(ctx, s.id, sub)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := idapp.CreateToken(ctx, s.id, p, idapp.CreateTokenInput{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return res.ID, tok.Token
}

func (s *scimUsers) liveTokens(t *testing.T, userID string) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(context.Background(), `select count(*) from identity.tokens where user_id = $1 and revoked_at is null`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (s *scimUsers) disabled(t *testing.T, userID string) bool {
	t.Helper()
	var d bool
	if err := s.pool.QueryRow(context.Background(), `select disabled from identity.users where id = $1`, userID).Scan(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

// wantSCIMRecord checks one record of action for target, without actor, via scim.
func (s *scimUsers) wantSCIMRecord(t *testing.T, action, target string) {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(context.Background(), `select count(*) from platform.audit_log
		where action = $1 and target = $2 and actor_id is null and via = 'scim'`, action, target).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%s records for %s: %d, want 1", action, target, n)
	}
}

// mail is an address at the example domain.
func mail(local string) string { return local + "@" + "example.com" }

func userJSON(userName, externalID string, active bool) string {
	b, _ := json.Marshal(map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:User"}, "userName": userName, "externalId": externalID,
		"active": active, "displayName": "Name of " + userName, "emails": []any{map[string]any{"value": userName, "primary": true}},
	})
	return string(b)
}

func TestSCIMUsersOnPostgres(t *testing.T) {
	s := newSCIMUsers(t)
	ctx := context.Background()
	adminID, _ := s.provision(t, "admin-sub", iddomain.ChooseAdmin)
	bobID, bobToken := s.provision(t, "bob-sub", iddomain.ChooseMember)

	// POST creates a person and the record.
	code, alice := s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail("alice"), "alice-oid", true))
	if code != 201 || alice["externalId"] != "alice-oid" || alice["active"] != true || alice["displayName"] != "Name of "+mail("alice") {
		t.Fatalf("create: %d %v", code, alice)
	}
	aliceID := alice["id"].(string)
	var sub, email string
	var managed bool
	if err := s.pool.QueryRow(ctx, `select oidc_sub, email, directory_managed from identity.users where id = $1`, aliceID).Scan(&sub, &email, &managed); err != nil {
		t.Fatal(err)
	}
	if sub != "alice-oid" || email != mail("alice") || !managed {
		t.Errorf("person %s %s %v", sub, email, managed)
	}
	s.wantSCIMRecord(t, "user.create", aliceID)

	// POST of an existing person's exact subject adopts them.
	code, bob := s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail("bob"), "bob-sub", true))
	if code != 201 || bob["id"] != bobID || bob["displayName"] != "Name of "+mail("bob") {
		t.Fatalf("adopt: %d %v", code, bob)
	}
	s.wantSCIMRecord(t, "user.directory_linked", bobID)

	// The same userName in another case: 409 uniqueness, nothing created.
	var people int
	_ = s.pool.QueryRow(ctx, `select count(*) from identity.users`).Scan(&people)
	code, m := s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail("ALICE"), "carol-oid", true))
	var after int
	_ = s.pool.QueryRow(ctx, `select count(*) from identity.users`).Scan(&after)
	if code != 409 || m["scimType"] != "uniqueness" || after != people {
		t.Errorf("conflict: %d %v, people %d -> %d", code, m, people, after)
	}

	// Entra's PATCH active "False": the whole disable, bob's token revoked.
	if s.liveTokens(t, bobID) != 1 {
		t.Fatal("bob has no live token")
	}
	code, m = s.do(t, http.MethodPatch, scimhttp.UsersPath+"/"+bobID,
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`)
	if code != 200 || m["active"] != false || !s.disabled(t, bobID) || s.liveTokens(t, bobID) != 0 {
		t.Errorf("deactivate: %d %v", code, m)
	}
	if _, err := idapp.AuthenticateToken(ctx, s.id, bobToken.Reveal(), "[IPV4_REDACTED]"); err == nil {
		t.Error("a deactivated person's token still works")
	}

	// GET, list with a filter.
	if code, m = s.do(t, http.MethodGet, scimhttp.UsersPath+"/"+aliceID, ""); code != 200 || m["userName"] != mail("alice") {
		t.Errorf("get: %d %v", code, m)
	}
	code, m = s.do(t, http.MethodGet, scimhttp.UsersPath+`?filter=userName%20eq%20%22`+mail("alice")+`%22`, "")
	if code != 200 || m["totalResults"] != float64(1) {
		t.Errorf("list: %d %v", code, m)
	}

	// DELETE deactivates and keeps the record; a later POST activates again.
	if code, _ = s.do(t, http.MethodDelete, scimhttp.UsersPath+"/"+aliceID, ""); code != 204 || !s.disabled(t, aliceID) {
		t.Errorf("delete: %d", code)
	}
	if code, m = s.do(t, http.MethodGet, scimhttp.UsersPath+"/"+aliceID, ""); code != 200 || m["active"] != false {
		t.Errorf("after delete: %d %v", code, m)
	}
	if code, m = s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail("alice"), "alice-oid", true)); code != 201 || m["id"] != aliceID || s.disabled(t, aliceID) {
		t.Errorf("re-activate: %d %v", code, m)
	}

	// The only admin, linked, then deactivated: 409 and scim.change_refused, nothing changed.
	if code, m = s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail("admin"), "admin-sub", true)); code != 201 || m["id"] != adminID {
		t.Fatalf("adopt admin: %d %v", code, m)
	}
	code, m = s.do(t, http.MethodPatch, scimhttp.UsersPath+"/"+adminID, `{"Operations":[{"op":"replace","value":{"active":false}}]}`)
	if code != 409 || m["detail"] != "the change would leave no active administrator; fix it in the identity provider" || s.disabled(t, adminID) {
		t.Errorf("last admin: %d %v", code, m)
	}
	var via string
	var meta []byte
	if err := s.pool.QueryRow(ctx, `select via, meta::text from platform.audit_log where action = 'scim.change_refused' and target = $1`, adminID).Scan(&via, &meta); err != nil {
		t.Fatalf("scim.change_refused: %v", err)
	}
	if via != kernel.AuditViaSCIM || string(meta) != `{"reason": "last_admin"}` {
		t.Errorf("record via %q meta %s", via, meta)
	}

	// A rename and a deactivation in one PATCH of the only admin: refused whole (the guarded write
	// goes first), exactly one more refusal record, the name unchanged.
	code, m = s.do(t, http.MethodPatch, scimhttp.UsersPath+"/"+adminID, `{"Operations":[`+
		`{"op":"replace","path":"displayName","value":"Renamed"},{"op":"Replace","path":"active","value":"False"}]}`)
	var name string
	var refused int
	if err := s.pool.QueryRow(ctx, `select name, (select count(*) from platform.audit_log where action = 'scim.change_refused' and target = $1::text)
		from identity.users where id = $1::uuid`, adminID).Scan(&name, &refused); err != nil {
		t.Fatal(err)
	}
	if code != 409 || refused != 2 || name == "Renamed" || s.disabled(t, adminID) {
		t.Errorf("rename and deactivate: %d %v, name %q, refusals %d", code, m, name, refused)
	}
}

// A record whose person an admin unlinked is absent to SCIM: dropped from the list and its total,
// and its userName free for another subject.
func TestSCIMUsersDropAnUnlinkedPersonsRecord(t *testing.T) {
	s := newSCIMUsers(t)
	ctx := context.Background()
	s.provision(t, "admin-sub", iddomain.ChooseAdmin)
	code, alice := s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail("alice"), "alice-oid", true))
	if code != 201 {
		t.Fatalf("create: %d %v", code, alice)
	}
	aliceID := alice["id"].(string)
	admin, err := idapp.ActAs(ctx, s.id, "admin-sub")
	if err != nil {
		t.Fatal(err)
	}
	if err := idapp.UnlinkDirectoryPerson(ctx, s.id, &admin, aliceID); err != nil {
		t.Fatal(err)
	}
	code, m := s.do(t, http.MethodGet, scimhttp.UsersPath, "")
	if code != 200 || m["totalResults"] != float64(0) {
		t.Errorf("list: %d %v", code, m)
	}
	code, m = s.do(t, http.MethodPost, scimhttp.UsersPath, userJSON(mail("alice"), "alice-new-oid", true))
	if code != 201 || m["id"] == aliceID {
		t.Errorf("userName of the unlinked record: %d %v", code, m)
	}
}
