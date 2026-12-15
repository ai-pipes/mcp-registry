//go:build integration

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5"
)

// seedManySkills writes n published skills and n published subagents (s-0001 …, all in folder
// crowd but every third in folder secret, which only the group local:none sees) straight into the
// tables: an upload each would take minutes.
func seedManySkills(t *testing.T, dbURL string, n int) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	for _, sql := range []string{
		`insert into artifacts.folders (id, slug, name, description, status, policy, revision, created_at, updated_at) values
		  ('70000000-0000-4000-8000-000000000001', 'crowd', 'Crowd', 'd', 'active', null, 1, now(), now()),
		  ('70000000-0000-4000-8000-000000000002', 'secret', 'Secret', 'd', 'active',
		   '{"visibility":{"kind":"groups","groups":["local:none"]},"publishers":{"kind":"all"},"review":"none"}', 1, now(), now())`,
		`insert into artifacts.blobs (sha256, content, size) values (repeat('a', 64), 'x', 1)`,
		`insert into artifacts.artifacts (id, kind, slug, folder_id, status, current_version, revision, created_at, updated_at)
		  select md5(k || i)::uuid, k, 's-' || lpad(i::text, 4, '0'),
		    case when i % 3 = 0 then '70000000-0000-4000-8000-000000000002' else '70000000-0000-4000-8000-000000000001' end::uuid,
		    'active', 1, 1, now(), now() from generate_series(1, $1::int) i, unnest(array['skill', 'subagent']) k`,
		`insert into artifacts.versions (id, artifact_id, number, state, base_version, name, description, fields, author_id, created_at, published_at)
		  select md5('v' || id)::uuid, id, 1, 'published', 0, slug, 'About ' || slug, '{}', '00000000-0000-4000-8000-000000000009', now(), now()
		  from artifacts.artifacts where slug like 's-%'`,
		`insert into artifacts.version_files (version_id, path, sha256, size, "binary")
		  select v.id, case a.kind when 'skill' then 'SKILL.md' else 'SUBAGENT.md' end, repeat('a', 64), 1, false
		  from artifacts.versions v join artifacts.artifacts a on a.id = v.artifact_id`,
	} {
		var args []any
		if strings.Contains(sql, "$1") {
			args = append(args, n)
		}
		if _, err := c.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v: %s", err, sql)
		}
	}
}

// A catalog of more than two of the largest pages on the composed server, every third skill in a
// folder the caller does not see: the pages are full, hold each visible skill once and end; what
// is published, archived or moved between two pages moves no other skill; and the client CLI
// prints the whole list.
func TestAListingIsPagedAndTheCLIReadsItAll(t *testing.T) {
	const n, visible = 1600, 1067
	ctx := context.Background()
	f := newFakeEmbeddingServer(t)
	dbURL := pgtest.StartURL(t)
	rs := startRealWith(t, dbURL, newKey(t), remoteEmbedder(f), func(rt Runtime) []Module { return modules(rt) })
	e := &deliveryEnv{t: t, rs: rs, url: dbURL, base: rs.base}
	adm := rs.person("adm", idapp.RoleAdmin)
	rs.person("bob", idapp.RoleMember)
	created, err := idapp.CreateToken(ctx, rs.deps, domain.Principal{UserID: adminID(t, rs, "bob"), Role: domain.RoleMember, Groups: []string{}, Via: domain.ViaSession}, idapp.CreateTokenInput{Name: "cli"})
	if err != nil {
		t.Fatal(err)
	}
	bob := created.Token.Reveal()
	seedManySkills(t, dbURL, n)
	var want []string
	for i := 1; i <= n; i++ {
		if i%3 != 0 {
			want = append(want, fmt.Sprintf("s-%04d", i))
		}
	}
	if len(want) != visible {
		t.Fatalf("%d visible skills", len(want))
	}

	type listPage struct {
		Artifacts []struct {
			Slug   string
			Folder struct{ Slug string }
		}
		NextCursor string
	}
	page := func(query url.Values) ([]string, string) {
		t.Helper()
		status, raw := e.send("GET", "/api/artifacts/skill?"+query.Encode(), nil, "Authorization", "Bearer "+bob)
		if status != http.StatusOK || strings.Contains(raw, "secret") {
			t.Fatalf("%v: %d %.300s", query, status, raw)
		}
		var p listPage
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		slugs := make([]string, 0, len(p.Artifacts))
		for _, a := range p.Artifacts {
			slugs = append(slugs, a.Slug)
		}
		return slugs, p.NextCursor
	}
	walk := func(query url.Values, between func(page int)) (all []string, sizes []int) {
		t.Helper()
		for {
			slugs, next := page(query)
			all, sizes = append(all, slugs...), append(sizes, len(slugs))
			if next == "" {
				return all, sizes
			}
			between(len(sizes))
			query.Set("cursor", next)
		}
	}
	still := func(int) {}

	got, sizes := walk(url.Values{}, still)
	if !slices.Equal(got, want) || len(sizes) != 11 || slices.Min(sizes[:10]) != 100 || sizes[10] != 67 {
		t.Fatalf("%d skills in pages %v", len(got), sizes)
	}
	if got, sizes := walk(url.Values{"limit": {"500"}, "folder": {"crowd"}}, still); !slices.Equal(got, want) || !slices.Equal(sizes, []int{500, 500, 67}) {
		t.Fatalf("%d skills in pages %v", len(got), sizes)
	}

	// The CLI, over several pages.
	bin, _ := buildClientCLI(t)
	p := newCLIProject(t, bin, map[string]string{"SKILLS_REGISTRY_URL": rs.base, "SKILLS_REGISTRY_TOKEN": bob})
	for _, args := range [][]string{{"list"}, {"list", "--folder", "crowd"}, {"subagent", "list"}} {
		var lines strings.Builder
		for _, slug := range want {
			lines.WriteString(slug + "\tv1\tcrowd\tAbout " + slug + "\n")
		}
		if r := p.run(args...); r.code != 0 || r.stderr != "" || r.stdout != lines.String() {
			t.Fatalf("%v: exit %d, %d lines, stderr %q", args, r.code, strings.Count(r.stdout, "\n"), r.stderr)
		}
	}

	// Between the pages: the cursor's own skill and one to come are archived, one before the
	// cursor and one after it are published.
	publish := func(slug string) {
		t.Helper()
		if status, _, raw := e.tokenUpload("POST", "/api/artifacts/skill", bob, map[string]string{"slug": slug}, [2]string{"SKILL.md", skillMD(slug)}); status != http.StatusCreated {
			t.Fatalf("publish %s: %d %s", slug, status, raw)
		}
	}
	changed, _ := walk(url.Values{"limit": {"500"}}, func(page int) {
		if page != 1 {
			return
		}
		for _, slug := range []string{want[499], want[700]} {
			if status, _, raw := e.session(adm, "POST", "/api/artifacts/skill/"+slug+"/archive", nil); status != http.StatusNoContent {
				t.Fatalf("archive %s: %d %s", slug, status, raw)
			}
		}
		publish("a-new")
		publish("z-new")
	})
	after := append(slices.Concat(want[:700], want[701:]), "z-new")
	if !slices.Equal(changed, after) {
		t.Fatalf("after the changes %d skills, want %d", len(changed), len(after))
	}
}
