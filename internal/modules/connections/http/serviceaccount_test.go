package http_test

import (
	"errors"
	"slices"
	"testing"
)

// An admin manages a service account's connections under /api/users/{id}/connections.
func TestServiceAccountConnectionRoutes(t *testing.T) {
	t.Run("a member is 403 and a person's or an unknown id is 404", func(t *testing.T) {
		e := newEnv(t)
		for _, c := range []struct{ method, path, body string }{
			{"GET", "/api/users/svc/connections", ""},
			{"PUT", "/api/users/svc/connections/tracker/pat", `{"token":"t"}`},
			{"POST", "/api/users/svc/connections/gitea/start", ""},
			{"DELETE", "/api/users/svc/connections/gitea", ""},
		} {
			r := e.do(t, "alice", c.method, c.path, c.body)
			expect(t, "member "+c.method+" "+c.path, r, 403, `{"error":{"code":"forbidden","message":"admin only"}}`)
			for _, id := range []string{"alice", "nobody"} {
				path := "/api/users/" + id + c.path[len("/api/users/svc"):]
				r := e.do(t, "root", c.method, path, c.body)
				expect(t, "admin "+c.method+" "+path, r, 404, `{"error":{"code":"not_found","message":"service account not found"}}`)
			}
			r = e.do(t, "", c.method, c.path, c.body)
			if r.Status != 401 {
				t.Errorf("anonymous %s %s: %d", c.method, c.path, r.Status)
			}
		}
		if len(e.store.rows) != 0 || e.pending.size() != 0 || len(e.audit.actions()) != 0 {
			t.Fatal("a refused request changed something")
		}
	})

	t.Run("the list is the account's", func(t *testing.T) {
		e := newEnv(t)
		r := e.do(t, "root", "GET", "/api/users/svc/connections", "")
		expect(t, "list", r, 200, `[{"server":"gitea","name":"Gitea","authKind":"oauth_user","status":"missing"},{"server":"tracker","name":"Tracker","authKind":"pat_user","status":"missing"}]`)
	})

	t.Run("a PAT and its removal", func(t *testing.T) {
		e := newEnv(t)
		r := e.do(t, "root", "PUT", "/api/users/svc/connections/tracker/pat", `{"token":"bot-pat"}`)
		expect(t, "pat", r, 204, "")
		if !e.store.has("svc", "tracker") {
			t.Fatal("the account has no PAT")
		}
		if e.store.has("root", "tracker") {
			t.Fatal("the admin got the PAT")
		}
		r = e.do(t, "root", "GET", "/api/users/svc/connections", "")
		expect(t, "list", r, 200, `[{"server":"gitea","name":"Gitea","authKind":"oauth_user","status":"missing"},{"server":"tracker","name":"Tracker","authKind":"pat_user","status":"ready"}]`)
		r = e.do(t, "root", "PUT", "/api/users/svc/connections/tracker/pat", `{}`)
		if r.Status != 422 {
			t.Fatalf("a body without a token: %d %s", r.Status, r.Body)
		}
		r = e.do(t, "root", "DELETE", "/api/users/svc/connections/tracker", "")
		expect(t, "delete", r, 204, "")
		if e.store.has("svc", "tracker") {
			t.Fatal("not removed")
		}
		if got := e.audit.actions(); !slices.Equal(got, []string{"connection.pat_saved", "connection.disconnect"}) {
			t.Fatalf("audit: %v", got)
		}
	})

	t.Run("an OAuth connect ends on the account's page", func(t *testing.T) {
		e := newEnv(t)
		r := e.do(t, "root", "POST", "/api/users/svc/connections/gitea/start", "")
		expect(t, "start", r, 200, `{"url":"https://idp.example.com/authorize?state=STATEMARK-1&code_challenge=S256(VERIFIERMARK-1)"}`)
		// Another admin's browser gets nothing and leaves the attempt.
		r = e.do(t, "root2", "GET", "/api/connections/callback?state=STATEMARK-1&code=C1", "")
		expectLocation(t, r, "/connections?error=invalid_state")
		if e.pending.size() != 1 {
			t.Fatal("another admin consumed the attempt")
		}
		r = e.do(t, "root", "GET", "/api/connections/callback?state=STATEMARK-1&code=C1", "")
		expectLocation(t, r, "/admin/service-accounts/svc?connected=gitea")
		if !e.store.has("svc", "gitea") {
			t.Fatal("the account is not connected")
		}
		if e.store.has("root", "gitea") {
			t.Fatal("the admin got the connection")
		}
	})

	t.Run("a refusal after the attempt is known ends on the account's page too", func(t *testing.T) {
		e := newEnv(t)
		e.oauth.exchangeErr = errors.New("denied")
		_ = e.do(t, "root", "POST", "/api/users/svc/connections/gitea/start", "")
		r := e.do(t, "root", "GET", "/api/connections/callback?state=STATEMARK-1&code=C1", "")
		expectLocation(t, r, "/admin/service-accounts/svc?error=exchange_failed")
	})
}

func expectLocation(t *testing.T, r reply, want string) {
	t.Helper()
	if r.Status != 302 || r.Header.Get("Location") != want {
		t.Fatalf("%d Location %q, want 302 %q", r.Status, r.Header.Get("Location"), want)
	}
}
