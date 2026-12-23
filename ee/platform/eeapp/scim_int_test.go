// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	eemigrations "github.com/ai-pipes/mcp-registry/ee/migrations"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The end-to-end tests run the edition as cmd/mcp-registry-ee does (app.Run and app.RunCLI with
// the extensions extensionsWith builds from the environment), with licences of the test key pair,
// and replay the provisioning requests Microsoft Entra ID and Okta send (their published SCIM
// examples), checked against the gateway's own answers (/mcp, /api) and its database.

// logSink is a log the server writes to from its goroutines.
type logSink struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *logSink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// eeStack is one database with the enterprise edition configured over it.
type eeStack struct {
	t       *testing.T
	cfg     config.Config
	ext     []app.Extension
	base    string
	webRoot string
	logs    *logSink
	db      *pgxpool.Pool
}

// shell is the web UI's index.html the stacks serve, so a path the UI may answer is told apart.
const shell = "<!doctype html><title>the web UI</title>"

// newEEStack configures the edition from env (LICENSE_KEY, SCIM, SCIM_GROUP_NAME) over a fresh
// database. A clock, when given, is the extensions' Runtime.Clock (the licence's and SCIM's).
func newEEStack(t *testing.T, env map[string]string, clock kernel.Clock) *eeStack {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0") //nolint:gosec // G102: the server binds every interface; the port probe must match it
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	url := pgtest.StartURL(t)
	cfg, err := config.Load(map[string]string{
		"DATABASE_URL": url, "PUBLIC_URL": base, "PORT": strconv.Itoa(port),
		"SECRETS_KEY": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "COOKIE_SECURE": "false",
		"LOG_LEVEL": "info", "MODEL_DIR": t.TempDir(),
	}, func(string) (string, error) { return "", io.EOF })
	if err != nil {
		t.Fatal(err)
	}
	ext, err := extensionsWith(env, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	if clock != nil {
		for i, e := range ext {
			ext[i] = func(rt app.Runtime, core app.Core) app.Module {
				rt.Clock = clock
				return e(rt, core)
			}
		}
	}
	webRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(webRoot, "index.html"), []byte(shell), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return &eeStack{t: t, cfg: cfg, ext: ext, base: base, webRoot: webRoot, logs: &logSink{}, db: db}
}

var eeMigrationSets = []migrate.Set{{Name: migrate.EESet, Files: eemigrations.FS}}

// cli runs one command of the edition: its exit code, stdout and stderr.
func (s *eeStack) cli(args ...string) (int, string, string) {
	s.t.Helper()
	var out, errOut bytes.Buffer
	code := app.RunCLI(context.Background(), app.CLIOptions{
		Config: s.cfg, Version: "9.9.9-test", Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
		Extensions: s.ext, MigrationSets: eeMigrationSets,
	})
	return code, out.String(), errOut.String()
}

// mustCLI runs a command that must succeed and returns the first line of its stdout.
func (s *eeStack) mustCLI(args ...string) string {
	s.t.Helper()
	code, out, errOut := s.cli(args...)
	if code != 0 {
		s.t.Fatalf("%v: exit %d, stderr %q", args, code, errOut)
	}
	line, _, _ := strings.Cut(out, "\n")
	return line
}

// serve starts the server and waits until it answers; it stops with the test.
func (s *eeStack) serve() {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.Run(ctx, app.Options{
			Config: s.cfg, Version: "9.9.9-test", Edition: "ee", WebRoot: s.webRoot,
			Logger: logging.New("info", s.logs), Extensions: s.ext, MigrationSets: eeMigrationSets,
		})
	}()
	s.t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(60 * time.Second)
	for {
		if res, err := http.Get(s.base + "/healthz"); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && strings.Contains(s.logs.String(), `"msg":"listening"`) {
				return
			}
		}
		select {
		case code := <-done:
			done <- code // for the cleanup
			s.t.Fatalf("the server stopped (exit %d): %s", code, s.logs.String())
		default:
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("the server did not start: %s", s.logs.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// request sends one request; headers are name, value pairs. It returns the status, the body and
// the headers.
func (s *eeStack) request(method, path, body string, headers ...string) (int, string, http.Header) {
	s.t.Helper()
	req, err := http.NewRequest(method, s.base+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

// scim sends a SCIM request with the bearer token and decodes the answer (nil when empty).
func (s *eeStack) scim(token, method, path, body string) (int, map[string]any) {
	s.t.Helper()
	headers := []string{"Accept", "application/scim+json", "Authorization", "Bearer " + token}
	if body != "" {
		headers = append(headers, "Content-Type", "application/scim+json; charset=utf-8")
	}
	code, text, h := s.request(method, path, body, headers...)
	if text == "" {
		return code, nil
	}
	if ct := h.Get("Content-Type"); ct != "application/scim+json" {
		s.t.Fatalf("%s %s: %d %s %q", method, path, code, ct, text)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		s.t.Fatalf("%s %s: %d %q", method, path, code, text)
	}
	return code, m
}

// mustSCIM is scim answering want, its body.
func (s *eeStack) mustSCIM(want int, token, method, path, body string) map[string]any {
	s.t.Helper()
	code, m := s.scim(token, method, path, body)
	if code != want {
		s.t.Fatalf("%s %s: %d, want %d: %v", method, path, code, want, m)
	}
	return m
}

// toolsList asks /mcp for its tools with an sk_ token: the status.
func (s *eeStack) toolsList(token string) int {
	s.t.Helper()
	code, _, _ := s.request(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		"Authorization", "Bearer "+token, "Content-Type", "application/json", "Accept", "application/json, text/event-stream")
	return code
}

// personRow is what the database holds of a person.
type personRow struct {
	sub, name, email, role string
	groups                 []string
	disabled, managed      bool
	signedIn               bool
}

func (s *eeStack) person(id string) personRow {
	s.t.Helper()
	var p personRow
	var email *string
	if err := s.db.QueryRow(context.Background(), `select oidc_sub, name, email, role, groups, disabled, directory_managed,
		last_login_at is not null from identity.users where id = $1`, id).Scan(&p.sub, &p.name, &email, &p.role, &p.groups,
		&p.disabled, &p.managed, &p.signedIn); err != nil {
		s.t.Fatalf("person %s: %v", id, err)
	}
	if email != nil {
		p.email = *email
	}
	return p
}

// auditCount counts the audit records of action with via.
func (s *eeStack) auditCount(action, via string) int {
	s.t.Helper()
	var n int
	if err := s.db.QueryRow(context.Background(), `select count(*) from platform.audit_log where action = $1 and via = $2`,
		action, via).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

// signIn signs a person created with create-user in with a link: their session cookie.
func (s *eeStack) signIn(sub string) *http.Cookie {
	s.t.Helper()
	link := s.mustCLI("login-link", sub)
	_, code, ok := strings.Cut(link, "#link=")
	if !ok {
		s.t.Fatalf("login-link %q", link)
	}
	body, _ := json.Marshal(map[string]string{"code": code})
	req, _ := http.NewRequest(http.MethodPost, s.base+"/api/auth/link", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", s.base)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	_ = res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Value != "" {
			return c
		}
	}
	s.t.Fatalf("no session for %s (%d)", sub, res.StatusCode)
	return nil
}

func listTotal(t *testing.T, m map[string]any) int {
	t.Helper()
	n, ok := m["totalResults"].(float64)
	if !ok {
		t.Fatalf("not a list: %v", m)
	}
	return int(n)
}

// licensedStack serves the edition with SCIM=on and a licence including scim, and returns it with
// a SCIM token made by the CLI.
func licensedStack(t *testing.T, extra map[string]string) (*eeStack, string) {
	t.Helper()
	env := map[string]string{"SCIM": "on", "LICENSE_KEY": testLicence(t, time.Now().Add(365*24*time.Hour), false, "scim")}
	for k, v := range extra {
		env[k] = v
	}
	s := newEEStack(t, env, nil)
	s.serve()
	token := s.mustCLI("create-scim-token", "--name", "idp")
	if !strings.HasPrefix(token, "scim_") {
		t.Fatalf("create-scim-token printed %q", token)
	}
	return s, token
}

const patchOp = `"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"]`

// Microsoft Entra ID's provisioning cycle (the requests of its SCIM endpoint tutorial): it looks the
// user up by userName, creates them, looks a group up by displayName without members, creates it,
// adds the member, deactivates the user with the string "False", and deletes them.
func TestEntraIDProvisioning(t *testing.T) {
	s, token := licensedStack(t, nil)
	const userName = "Test_User_ab6490ee-1e48-479e-a20b-2d77186b5dd1"
	const objectID = "0a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef"

	if m := s.mustSCIM(200, token, "GET", "/scim/v2/Users?filter=userName+eq+%22"+userName+"%22", ""); listTotal(t, m) != 0 {
		t.Fatalf("lookup before create: %v", m)
	}
	created := s.mustSCIM(201, token, "POST", "/scim/v2/Users", `{
		"schemas":["urn:ietf:params:scim:schemas:core:2.0:User","urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"],
		"externalId":"`+objectID+`","userName":"`+userName+`","active":true,
		"emails":[{"primary":true,"type":"work","value":"Test_User_fd0ea19b-0777-472c-9f96-4f70d2226f2e@testuser.com"}],
		"meta":{"resourceType":"User"},
		"name":{"formatted":"givenName familyName","familyName":"familyName","givenName":"givenName"},
		"roles":[]}`)
	uid, _ := created["id"].(string)
	// The person exists before any sign-in, linked to the directory, with no groups yet.
	if p := s.person(uid); p.sub != objectID || p.name != "givenName familyName" || p.signedIn || !p.managed || p.disabled ||
		len(p.groups) != 0 || p.email != "Test_User_fd0ea19b-0777-472c-9f96-4f70d2226f2e@testuser.com" {
		t.Fatalf("person after create: %+v", p)
	}
	if m := s.mustSCIM(200, token, "GET", "/scim/v2/Users?filter=userName+eq+%22"+userName+"%22", ""); listTotal(t, m) != 1 {
		t.Fatalf("lookup after create: %v", m)
	}

	if m := s.mustSCIM(200, token, "GET", "/scim/v2/Groups?excludedAttributes=members&filter=displayName+eq+%22mcp-users%22", ""); listTotal(t, m) != 0 {
		t.Fatalf("group lookup: %v", m)
	}
	users := s.mustSCIM(201, token, "POST", "/scim/v2/Groups",
		`{"externalId":"8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159","displayName":"mcp-users","meta":{"resourceType":"Group"},
		"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"]}`)
	addMember := func(gid string) {
		code, m := s.scim(token, "PATCH", "/scim/v2/Groups/"+gid,
			`{`+patchOp+`,"Operations":[{"name":"addMember","op":"Add","path":"members","value":[{"$ref":null,"value":"`+uid+`"}]}]}`)
		if code != 200 && code != 204 {
			t.Fatalf("add member: %d %v", code, m)
		}
	}
	addMember(users["id"].(string))
	if p := s.person(uid); len(p.groups) != 1 || p.groups[0] != "mcp-users" || p.role != "member" {
		t.Fatalf("after the login group: %+v", p)
	}

	// The admin role follows OIDC_ADMIN_GROUP (mcp-admins by default), both ways.
	admins := s.mustSCIM(201, token, "POST", "/scim/v2/Groups",
		`{"externalId":"5d48a0a8-e3d3-4a5c-8b2b-4a0b9d5a4f00","displayName":"mcp-admins","schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"]}`)
	addMember(admins["id"].(string))
	if p := s.person(uid); p.role != "admin" {
		t.Fatalf("after the admin group: %+v", p)
	}
	if code, m := s.scim(token, "PATCH", "/scim/v2/Groups/"+admins["id"].(string),
		`{`+patchOp+`,"Operations":[{"op":"Remove","path":"members[value eq \"`+uid+`\"]"}]}`); code != 200 && code != 204 {
		t.Fatalf("remove member: %d %v", code, m)
	}
	if p := s.person(uid); p.role != "member" {
		t.Fatalf("after leaving the admin group: %+v", p)
	}

	// The directory owns the person now: the CLI refuses to set their role.
	if code, _, errOut := s.cli("create-user", "--sub", objectID, "--name", "x", "--admin"); code != 1 || !strings.Contains(errOut, "directory_managed") {
		t.Fatalf("create-user on a linked person: %d %q", code, errOut)
	}

	sk := s.mustCLI("create-token", objectID, "--name", "laptop")
	if code := s.toolsList(sk); code != 200 {
		t.Fatalf("tools/list before deactivation: %d", code)
	}
	if code, m := s.scim(token, "PATCH", "/scim/v2/Users/"+uid,
		`{`+patchOp+`,"Operations":[{"op":"Replace","path":"active","value":"False"}]}`); code != 200 && code != 204 {
		t.Fatalf("deactivate: %d %v", code, m)
	}
	// The deactivation refuses the token at once.
	if code := s.toolsList(sk); code != 401 {
		t.Fatalf("tools/list after deactivation: %d", code)
	}
	if p := s.person(uid); !p.disabled {
		t.Fatalf("after deactivation: %+v", p)
	}
	if n := s.auditCount("user.disable", "scim"); n != 1 {
		t.Fatalf("user.disable via scim: %d", n)
	}
	if code, m := s.scim(token, "DELETE", "/scim/v2/Users/"+uid, ""); code != 204 {
		t.Fatalf("delete: %d %v", code, m)
	}
	if p := s.person(uid); !p.disabled {
		t.Fatalf("after delete: %+v", p)
	}
}

// Okta's provisioning cycle (the requests of its SCIM 2.0 reference): it looks the user up with
// startIndex and count, creates them (sending a password and a locale it does not need back),
// pushes a group with the member, reads the user, and deactivates them with a PATCH without a path.
func TestOktaProvisioning(t *testing.T) {
	s, token := licensedStack(t, nil)
	if m := s.mustSCIM(200, token, "GET", "/scim/v2/Users?filter=userName%20eq%20%22test.user%40okta.local%22&startIndex=1&count=100", ""); listTotal(t, m) != 0 {
		t.Fatalf("lookup: %v", m)
	}
	created := s.mustSCIM(201, token, "POST", "/scim/v2/Users", `{
		"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"test.user@okta.local",
		"name":{"givenName":"Test","familyName":"User"},
		"emails":[{"primary":true,"value":"test.user@okta.local","type":"work"}],
		"displayName":"Test User","locale":"en-US","externalId":"00ujl29u0le5T6Aj10h7","groups":[],
		"password":"1mz050nq","active":true}`)
	uid, _ := created["id"].(string)
	if p := s.person(uid); p.sub != "00ujl29u0le5T6Aj10h7" || p.name != "Test User" || p.email != "test.user@okta.local" || p.signedIn || p.disabled {
		t.Fatalf("person after create: %+v", p)
	}
	var stored int
	if err := s.db.QueryRow(context.Background(), `select count(*) from ee_scim.users u where u::text like '%1mz050nq%'`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("the password was stored: %d %v", stored, err)
	}

	group := s.mustSCIM(201, token, "POST", "/scim/v2/Groups", `{
		"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"mcp-users",
		"members":[{"value":"`+uid+`","display":"test.user@okta.local"}]}`)
	if p := s.person(uid); len(p.groups) != 1 || p.groups[0] != "mcp-users" {
		t.Fatalf("after the group push: %+v", p)
	}
	// Okta renames a pushed group with a PATCH replace without a path.
	if code, m := s.scim(token, "PATCH", "/scim/v2/Groups/"+group["id"].(string),
		`{`+patchOp+`,"Operations":[{"op":"replace","value":{"id":"`+group["id"].(string)+`","displayName":"mcp-admins"}}]}`); code != 200 && code != 204 {
		t.Fatalf("rename: %d %v", code, m)
	}
	if p := s.person(uid); len(p.groups) != 1 || p.groups[0] != "mcp-admins" || p.role != "admin" {
		t.Fatalf("after the rename: %+v", p)
	}
	if m := s.mustSCIM(200, token, "GET", "/scim/v2/Users/"+uid, ""); m["userName"] != "test.user@okta.local" || m["active"] != true {
		t.Fatalf("read back: %v", m)
	}

	sk := s.mustCLI("create-token", "00ujl29u0le5T6Aj10h7", "--name", "laptop")
	if code := s.toolsList(sk); code != 200 {
		t.Fatalf("tools/list before deactivation: %d", code)
	}
	if code, m := s.scim(token, "PATCH", "/scim/v2/Users/"+uid,
		`{`+patchOp+`,"Operations":[{"op":"replace","value":{"active":false}}]}`); code != 200 && code != 204 {
		t.Fatalf("deactivate: %d %v", code, m)
	}
	if code := s.toolsList(sk); code != 401 {
		t.Fatalf("tools/list after deactivation: %d", code)
	}
}

// The SCIM token opens /scim/v2 only; a session or an sk_ token never opens it. /scim is kept from
// the web UI; the discovery documents need the token too.
func TestSCIMCredentialsStayApart(t *testing.T) {
	s, token := licensedStack(t, nil)
	s.mustCLI("create-user", "--sub", "root", "--name", "root", "--admin")
	session := s.signIn("root")
	sk := s.mustCLI("create-token", "root", "--name", "t")

	code, body, _ := s.request("GET", "/scim/v2/Users", "", "Cookie", session.Name+"="+session.Value, "Accept", "application/scim+json")
	if code != 401 || !strings.Contains(body, `"status":"401"`) {
		t.Errorf("a session at /scim: %d %s", code, body)
	}
	if code, _ := s.scim(sk, "GET", "/scim/v2/Users", ""); code != 401 {
		t.Errorf("an sk_ token at /scim: %d", code)
	}
	// No OAuth grant helper exists at this level (consent needs a browser session and PKCE), so
	// this is a syntactically valid oat_ the gateway never issued; a real one is judged by the
	// bearer guard the same way (not a SCIM token).
	if code, _ := s.scim("oat_"+strings.Repeat("A", 43), "GET", "/scim/v2/Users", ""); code != 401 {
		t.Errorf("an oat_ token at /scim: %d", code)
	}
	if code := s.toolsList(token); code != 401 {
		t.Errorf("a SCIM token at /mcp: %d", code)
	}
	if code, _, _ := s.request("GET", "/api/users", "", "Authorization", "Bearer "+token); code != 401 {
		t.Errorf("a SCIM token at /api: %d", code)
	}
	if code, _ := s.scim("", "GET", "/scim/v2/ServiceProviderConfig", ""); code != 401 {
		t.Errorf("discovery without a token: %d", code)
	}
	if m := s.mustSCIM(200, token, "GET", "/scim/v2/ServiceProviderConfig", ""); m["patch"].(map[string]any)["supported"] != true {
		t.Errorf("discovery: %v", m)
	}
	// The bare token (Okta's "HTTP Header" mode may send the field as typed) opens it too.
	if code, _, _ := s.request("GET", "/scim/v2/Users", "", "Accept", "application/scim+json", "Authorization", token); code != 200 {
		t.Errorf("a bare token: %d", code)
	}
	for _, p := range []string{"/scim", "/scim/v1/Users", "/scim/v2/Unknown"} {
		if code, body, _ := s.request("GET", p, "", "Accept", "text/html", "Authorization", "Bearer "+token); code != 404 || body == shell {
			t.Errorf("%s: %d %q", p, code, body)
		}
	}
	// The token commands audit with via cli.
	if n := s.auditCount("scim.token_create", "cli"); n != 1 {
		t.Errorf("scim.token_create via cli: %d", n)
	}
	if code, out, _ := s.cli("list-scim-tokens"); code != 0 || !strings.HasPrefix(out, "idp\tcreated ") || !strings.HasSuffix(out, "\tlive\n") {
		t.Errorf("list-scim-tokens: %d %q", code, out)
	}
	if code, _, _ := s.cli("revoke-scim-token", "--name", "idp"); code != 0 {
		t.Fatalf("revoke: %d", code)
	}
	if n := s.auditCount("scim.token_revoke", "cli"); n != 1 {
		t.Errorf("scim.token_revoke via cli: %d", n)
	}
	if code, _ := s.scim(token, "GET", "/scim/v2/Users", ""); code != 401 {
		t.Errorf("a revoked token: %d", code)
	}
}

// SCIM=on with a licence that does not include scim: one warn record, no route and no reserved
// path (/scim/v2/... is the core's plain 404, and the web UI's shell for a browser), the identity
// provider owns nothing (directory mode off), and the token commands work.
func TestSCIMWithoutTheFeatureIsOff(t *testing.T) {
	s := newEEStack(t, map[string]string{
		"SCIM": "on", "LICENSE_KEY": testLicence(t, time.Now().Add(365*24*time.Hour), false, "audit-export"),
	}, nil)
	s.serve()
	if n := strings.Count(s.logs.String(), `"msg":"scim: the licence does not include scim; /scim/v2 is off"`); n != 1 {
		t.Fatalf("warn records: %d\n%s", n, s.logs.String())
	}
	token := s.mustCLI("create-scim-token", "--name", "idp")
	code, body, h := s.request("GET", "/scim/v2/Users", "", "Accept", "application/scim+json", "Authorization", "Bearer "+token)
	if code != 404 || body != "Not found" || !strings.HasPrefix(h.Get("Content-Type"), "text/plain") {
		t.Errorf("an API client: %d %q %s", code, body, h.Get("Content-Type"))
	}
	if code, body, _ := s.request("GET", "/scim/v2/Users", "", "Accept", "text/html"); code != 200 || body != shell {
		t.Errorf("a browser: %d %q", code, body)
	}
	// Directory mode is off: create-user sets anyone's role as in the core.
	if code, _, errOut := s.cli("create-user", "--sub", "x", "--name", "x", "--admin"); code != 0 {
		t.Errorf("create-user: %d %q", code, errOut)
	}
}

// SCIM=off: the token commands only (an operator creates the token before turning SCIM on), no
// route, no reserved path, no record, directory mode off.
func TestSCIMOffServesOnlyTheTokenCommands(t *testing.T) {
	s := newEEStack(t, map[string]string{"SCIM": "off", "LICENSE_KEY": testLicence(t, time.Now().Add(365*24*time.Hour), false, "scim")}, nil)
	s.serve()
	token := s.mustCLI("create-scim-token", "--name", "idp")
	if n := s.auditCount("scim.token_create", "cli"); n != 1 {
		t.Errorf("scim.token_create via cli: %d", n)
	}
	if code, out, _ := s.cli("list-scim-tokens"); code != 0 || !strings.HasPrefix(out, "idp\tcreated ") {
		t.Errorf("list-scim-tokens: %d %q", code, out)
	}
	code, body, _ := s.request("GET", "/scim/v2/Users", "", "Accept", "application/scim+json", "Authorization", "Bearer "+token)
	if code != 404 || body != "Not found" {
		t.Errorf("/scim/v2/Users: %d %q", code, body)
	}
	if code, body, _ := s.request("GET", "/scim/v2/Users", "", "Accept", "text/html"); code != 200 || body != shell {
		t.Errorf("a browser: %d %q", code, body)
	}
	if strings.Contains(s.logs.String(), "scim:") {
		t.Errorf("a scim record: %s", s.logs.String())
	}
	// Directory mode is off: create-user sets anyone's role as in the core.
	if code, _, errOut := s.cli("create-user", "--sub", "x", "--name", "x", "--admin"); code != 0 {
		t.Errorf("create-user: %d %q", code, errOut)
	}
	if code, _, _ := s.cli("revoke-scim-token", "--name", "idp"); code != 0 {
		t.Errorf("revoke: %d", code)
	}
}

// A licence that allowed scim at the start and has since expired (a trial: no grace): the bearer
// check runs first (an unknown or missing token is the plain 401 and counts toward the limiter),
// then an authenticated identity provider is answered 403 "the licence does not include scim".
// Directory mode stays on in the running server until a restart: the person SCIM linked is still
// reported as directory-managed to an admin (the CLI judges the licence afresh on each run, so
// it is the server that proves it).
func TestSCIMAfterTheLicenceExpired(t *testing.T) {
	clock := &movableClock{t: time.Now().UTC()}
	s := newEEStack(t, map[string]string{"SCIM": "on", "LICENSE_KEY": testLicence(t, clock.Now().Add(time.Hour), true, "scim")}, clock)
	s.serve()
	token := s.mustCLI("create-scim-token", "--name", "idp")
	s.mustSCIM(201, token, "POST", "/scim/v2/Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],
		"userName":"linked@example.com","externalId":"linked-sub","displayName":"Linked","active":true}`)
	s.mustSCIM(200, token, "GET", "/scim/v2/Users", "")
	s.mustCLI("create-user", "--sub", "root", "--name", "root", "--admin")
	session := s.signIn("root")
	clock.add(2 * time.Hour)
	for _, bearer := range []string{"scim_unknown", ""} {
		if code, m := s.scim(bearer, "GET", "/scim/v2/Users", ""); code != 401 || m["detail"] == "the licence does not include scim" {
			t.Errorf("bearer %q: %d %v", bearer, code, m)
		}
	}
	m := s.mustSCIM(403, token, "GET", "/scim/v2/Users", "")
	if m["detail"] != "the licence does not include scim" || m["status"] != "403" {
		t.Errorf("%v", m)
	}
	_, users, _ := s.request("GET", "/api/users", "", "Cookie", session.Name+"="+session.Value)
	var list []struct {
		Sub              string `json:"sub"`
		DirectoryManaged bool   `json:"directoryManaged"`
	}
	if err := json.Unmarshal([]byte(users), &list); err != nil {
		t.Fatalf("/api/users: %v %q", err, users)
	}
	found := false
	for _, u := range list {
		if u.Sub == "linked-sub" {
			found = true
			if !u.DirectoryManaged {
				t.Errorf("directory mode went off with the licence: %+v", u)
			}
		}
	}
	if !found {
		t.Errorf("linked-sub not listed: %s", users)
	}
}

// A paid licence lapsing takes nothing from SCIM, while the server runs and after a restart: the
// identity provider still deactivates a dismissed person and still owns them.
func TestSCIMOutlivesAPaidLicence(t *testing.T) {
	clock := &movableClock{t: time.Now().UTC()}
	s := newEEStack(t, map[string]string{"SCIM": "on", "LICENSE_KEY": testLicence(t, clock.Now().Add(time.Hour), false, "scim")}, clock)
	stop := s.serveStoppable()
	token := s.mustCLI("create-scim-token", "--name", "idp")
	create := func(sub string) string {
		t.Helper()
		m := s.mustSCIM(201, token, "POST", "/scim/v2/Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],
			"userName":"`+sub+`@example.com","externalId":"`+sub+`","displayName":"`+sub+`","active":true}`)
		return m["id"].(string)
	}
	dismiss := func(id, sub string) {
		t.Helper()
		s.mustSCIM(200, token, "PATCH", "/scim/v2/Users/"+id, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
			"Operations":[{"op":"replace","path":"active","value":false}]}`)
		var disabled, managed bool
		if err := s.db.QueryRow(context.Background(), `select disabled, directory_managed from identity.users where oidc_sub = $1`, sub).
			Scan(&disabled, &managed); err != nil || !disabled || !managed {
			t.Errorf("%s: disabled %v, managed %v (%v)", sub, disabled, managed, err)
		}
	}
	ann, bob := create("ann"), create("bob")
	clock.add(60 * 24 * time.Hour) // past the 14 days of grace
	dismiss(ann, "ann")
	stop()
	s.serve()
	dismiss(bob, "bob")
	create("cy")
	// Directory mode is on after the restart too: the provider's people are not the CLI's to change.
	if code, _, _ := s.cli("create-user", "--sub", "cy", "--name", "cy", "--admin"); code != 1 {
		t.Errorf("create-user --admin on a provider's person: exit %d, want 1", code)
	}
}

// The token commands parse their arguments with the core's parser: an option-like value after
// --name is ambiguous (exit 2, the core's text) and nothing is created or revoked.
func TestSCIMTokenCommandsRefuseWhatTheCoreRefuses(t *testing.T) {
	s := newEEStack(t, map[string]string{"SCIM": "on", "LICENSE_KEY": testLicence(t, time.Now().Add(365*24*time.Hour), false, "scim")}, nil)
	s.serve()
	code, out, errOut := s.cli("create-scim-token", "--name", "--foo")
	if code != 2 || out != "" || !strings.Contains(errOut, "Option '--name' argument is ambiguous.") {
		t.Errorf("create-scim-token --name --foo: %d %q %q", code, out, errOut)
	}
	if _, list, _ := s.cli("list-scim-tokens"); list != "" {
		t.Errorf("a token was created: %q", list)
	}
	live := s.mustCLI("create-scim-token", "--name", "idp")
	if live == "" {
		t.Fatal("no token")
	}
	code, out, errOut = s.cli("revoke-scim-token", "--name", "-x")
	if code != 2 || !strings.Contains(errOut, "Option '--name' argument is ambiguous.") {
		t.Errorf("revoke-scim-token --name -x: %d %q %q", code, out, errOut)
	}
	if _, list, _ := s.cli("list-scim-tokens"); strings.Contains(list, "revoked") {
		t.Errorf("a token was revoked: %q", list)
	}
}

// Profile updates as the identity providers send them: Okta's PUT of the whole profile, Entra
// ID's PATCH on attribute paths (with a filter on emails) and a path-less replace of a value
// object. The stored name and email follow.
func TestSCIMProfileUpdates(t *testing.T) {
	s, token := licensedStack(t, nil)
	created := s.mustSCIM(201, token, "POST", "/scim/v2/Users", `{
		"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"pat@example.com",
		"name":{"givenName":"Pat","familyName":"Doe"},"displayName":"Pat Doe",
		"emails":[{"primary":true,"value":"pat@example.com","type":"work"}],"externalId":"upd-sub","active":true}`)
	uid, _ := created["id"].(string)
	if p := s.person(uid); p.name != "Pat Doe" || p.email != "pat@example.com" {
		t.Fatalf("after create: %+v", p)
	}

	// Okta: PUT of the whole profile.
	s.mustSCIM(200, token, "PUT", "/scim/v2/Users/"+uid, `{
		"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"patricia@example.com",
		"name":{"givenName":"Patricia","familyName":"Doe"},"displayName":"Patricia Doe",
		"emails":[{"primary":true,"value":"patricia@example.com","type":"work"}],"externalId":"upd-sub","active":true}`)
	if p := s.person(uid); p.name != "Patricia Doe" || p.email != "patricia@example.com" || p.sub != "upd-sub" {
		t.Fatalf("after the Okta PUT: %+v", p)
	}

	// Entra ID: PATCH on attribute paths, "Replace" in any case.
	s.mustSCIM(200, token, "PATCH", "/scim/v2/Users/"+uid, `{`+patchOp+`,"Operations":[
		{"op":"Replace","path":"emails[type eq \"work\"].value","value":"trish@example.com"},
		{"op":"Replace","path":"name.givenName","value":"Trish"},
		{"op":"Replace","path":"displayName","value":"Trish Doe"}]}`)
	if p := s.person(uid); p.name != "Trish Doe" || p.email != "trish@example.com" {
		t.Fatalf("after the Entra PATCH on paths: %+v", p)
	}

	// A path-less replace with a value object.
	s.mustSCIM(200, token, "PATCH", "/scim/v2/Users/"+uid, `{`+patchOp+`,"Operations":[
		{"op":"Replace","value":{"displayName":"Tricia Doe","emails":[{"primary":true,"value":"tricia@example.com","type":"work"}]}}]}`)
	if p := s.person(uid); p.name != "Tricia Doe" || p.email != "tricia@example.com" {
		t.Fatalf("after the path-less replace: %+v", p)
	}
}

// Owner decision of 2026-12-12: while SCIM serves, a person the directory linked gets server access
// only from the provider's groups. Their local membership stays, grants nothing (the principal
// /api/auth/me shows has no local: name), and counts again once the person is unlinked.
func TestSCIMLinkedPersonIgnoresLocalGroups(t *testing.T) {
	s, token := licensedStack(t, nil)
	const sub = "b3f1c2d4-0000-4000-8000-00000000loc1"
	created := s.mustSCIM(201, token, "POST", "/scim/v2/Users", userJSON("lena", sub, true))
	uid, _ := created["id"].(string)
	group := s.mustSCIM(201, token, "POST", "/scim/v2/Groups",
		`{"displayName":"mcp-users","schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"]}`)
	if code, m := s.scim(token, "PATCH", "/scim/v2/Groups/"+group["id"].(string),
		`{`+patchOp+`,"Operations":[{"op":"Add","path":"members","value":[{"value":"`+uid+`"}]}]}`); code != 200 && code != 204 {
		t.Fatalf("add member: %d %v", code, m)
	}
	s.mustCLI("create-user", "--sub", sub, "--name", "lena", "--group", "local:ops")
	var members int
	if err := s.db.QueryRow(context.Background(), `select count(*) from identity.local_group_members m
		join identity.local_groups g on g.id = m.group_id where g.name = 'local:ops' and m.user_id = $1`, uid).Scan(&members); err != nil || members != 1 {
		t.Fatalf("membership: %d %v", members, err)
	}
	cookie := s.signIn(sub)
	me := func() []string {
		t.Helper()
		code, body, _ := s.request(http.MethodGet, "/api/auth/me", "", "Cookie", cookie.Name+"="+cookie.Value)
		if code != 200 {
			t.Fatalf("/api/auth/me: %d %s", code, body)
		}
		var v struct {
			Groups []string `json:"groups"`
		}
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return v.Groups
	}
	if got := me(); len(got) != 1 || got[0] != "mcp-users" {
		t.Fatalf("linked: groups = %v, want [mcp-users]", got)
	}
	s.mustCLI("unlink-user", sub)
	if got := me(); len(got) != 2 || got[1] != "local:ops" {
		t.Fatalf("unlinked: groups = %v, want [mcp-users local:ops]", got)
	}
}
