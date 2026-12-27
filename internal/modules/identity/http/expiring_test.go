package http_test

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

func TestExpiringServiceTokens(t *testing.T) {
	const path = "/api/users/expiring-tokens"
	e := newEnv(t, false, true)
	member, _ := e.signIn("mia", false)
	admin, adminUser := e.signIn("root", true)
	wantError(t, e.do("GET", path, ""), 401, "unauthenticated", "sign in required")
	wantError(t, e.do("GET", path, "", withHeader("Authorization", "Bearer sk_x")), 401, "unauthenticated", "tokens do not work on the web API")
	wantError(t, e.do("GET", path, "", withCookie(member)), 403, "forbidden", "admin only")
	if r := e.do("GET", path, "", withCookie(admin)); r.StatusCode != 200 || bodyOf(t, r) != "[]" {
		t.Fatalf("without tokens: %d", r.StatusCode)
	}

	bot := e.serviceAccount("CI Bot")
	create := func(userID, name string, days int) string {
		t.Helper()
		c, err := app.CreateToken(context.Background(), e.f.Deps, domain.Principal{UserID: userID}, app.CreateTokenInput{Name: name, Days: days})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	create(adminUser.ID, "mine", 1)
	create(bot.ID, "long", 60)
	unused, used := create(bot.ID, "deploy", 7), create(bot.ID, "ci", 3)
	if err := e.f.Deps.Tokens.Touch(context.Background(), used, e.f.Clock.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	r := e.do("GET", path, "", withCookie(admin))
	b := bodyOf(t, r)
	if r.StatusCode != 200 {
		t.Fatalf("%d %s", r.StatusCode, b)
	}
	schematest.Valid(t, "ExpiringServiceTokens", b)
	// The whole body: nothing of the token's value, its prefix and hash included.
	want := `[{"tokenId":"` + used + `","userId":"` + bot.ID + `","userName":"CI Bot","name":"ci","expiresAt":"2026-01-04T00:00:00.000Z","lastUsedAt":"2026-01-01T00:01:00.000Z"},` +
		`{"tokenId":"` + unused + `","userId":"` + bot.ID + `","userName":"CI Bot","name":"deploy","expiresAt":"2026-01-08T00:00:00.000Z","lastUsedAt":null}]`
	if b != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

// The word stands where the other routes have an id: they answer it as any id that cannot exist.
func TestExpiringServiceTokensRouteHidesNoOther(t *testing.T) {
	e := newEnv(t, false, true)
	admin, _ := e.signIn("root", true)
	bot := e.serviceAccount("CI Bot")
	r := e.do("GET", "/api/users/"+bot.ID+"/tokens", "", withCookie(admin))
	if b := bodyOf(t, r); r.StatusCode != 200 || b != "[]" {
		t.Fatalf("the tokens of an account: %d %s", r.StatusCode, b)
	}
	wantError(t, e.do("GET", "/api/users/expiring-tokens/tokens", "", withCookie(admin)), 404, "not_found", "user not found")
	wantError(t, e.do("POST", "/api/users/expiring-tokens/disabled", `{"disabled":true}`, withCookie(admin)), 404, "not_found", "user not found")
	wantError(t, e.do("GET", "/api/users/expiring", "", withCookie(admin)), 404, "not_found", "not found")
	if r := e.do("POST", "/api/users/service-accounts", `{"name":"Other","groups":[]}`, withCookie(admin)); r.StatusCode != 201 {
		t.Errorf("creating a service account: %d", r.StatusCode)
	}
}
