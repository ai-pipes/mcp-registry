// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"strings"
	"testing"
	"time"
)

// The admin API of code mode on the served edition: a session of an administrator only (no
// session, an sk_ token or a member is refused before the handler), and the licence judged per
// request: once it stops allowing code_mode (a trial past its end), 403 forbidden. Neither the
// runner token nor the licence key reaches a record.
func TestCodeModeAdminAPIGuards(t *testing.T) {
	clock := &movableClock{t: time.Now().UTC()}
	key := testLicence(t, clock.Now().Add(time.Hour), true, "code_mode")
	env := codeModeOn()
	env["LICENSE_KEY"] = key
	s := newEEStack(t, env, clock)
	s.serve()
	s.mustCLI("create-user", "--sub", "root", "--name", "root", "--admin")
	s.mustCLI("create-user", "--sub", "member", "--name", "member")
	admin, member := s.signIn("root"), s.signIn("member")
	sk := s.mustCLI("create-token", "root", "--name", "t")

	get := func(headers ...string) (int, string) {
		code, body, _ := s.request("GET", "/api/codemode/runs", "", headers...)
		return code, body
	}
	if code, body := get("Cookie", admin.Name+"="+admin.Value); code != 200 || body != `{"runs":[]}` {
		t.Fatalf("admin: %d %s", code, body)
	}
	if code, body := get(); code != 401 {
		t.Errorf("no session: %d %s", code, body)
	}
	if code, body := get("Authorization", "Bearer "+sk); code != 401 {
		t.Errorf("an sk_ token: %d %s", code, body)
	}
	// The admin guard answers a member before the route is looked up (an unknown path too); the use
	// cases would refuse with another text.
	const adminOnly = `{"error":{"code":"forbidden","message":"admin only"}}`
	for _, path := range []string{"/api/codemode/runs", "/api/codemode/nothing-here"} {
		if code, body, _ := s.request("GET", path, "", "Cookie", member.Name+"="+member.Value); code != 403 || body != adminOnly {
			t.Errorf("a member at %s: %d %s", path, code, body)
		}
	}

	clock.add(2 * time.Hour)
	want := `{"error":{"code":"forbidden","message":"The licence does not include code_mode."}}`
	if code, body := get("Cookie", admin.Name+"="+admin.Value); code != 403 || body != want {
		t.Errorf("admin after the licence ended: %d %s", code, body)
	}
	if logs := s.logs.String(); strings.Contains(logs, runnerToken) || strings.Contains(logs, key) ||
		strings.Contains(logs, msgCodeModeClientFailed) || strings.Contains(logs, msgCodeModeNotLicensed) {
		t.Errorf("records: %s", logs)
	}
}
