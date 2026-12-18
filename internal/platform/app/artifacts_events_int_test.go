//go:build integration

package app

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	artapp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	artdomain "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	searchapp "github.com/ai-pipes/mcp-registry/internal/modules/search/app"
	searchinfra "github.com/ai-pipes/mcp-registry/internal/modules/search/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// unitEmbedder answers the same unit vector for every text.
type unitEmbedder struct{}

func (unitEmbedder) Ready(context.Context) bool { return true }

func (unitEmbedder) EmbedPassage(context.Context, string) ([]float32, error) {
	v := make([]float32, searchapp.Dimensions)
	v[0] = 1
	return v, nil
}

func (e unitEmbedder) EmbedQuery(ctx context.Context, q string) ([]float32, error) {
	return e.EmbedPassage(ctx, q)
}

// outboxDelivery hands the outbox events written since the last call to the search handlers, as
// the worker does: the payload JSON-decoded, every event to the handler of its type.
type outboxDelivery struct {
	pool     *pgxpool.Pool
	handlers map[string]searchapp.EventHandler
	last     int64
	seen     map[string]bool
}

func (o *outboxDelivery) deliver(t *testing.T, what string) {
	t.Helper()
	ctx := context.Background()
	rows, err := o.pool.Query(ctx, `select id, type, payload::text from platform.outbox where id > $1 order by id`, o.last)
	if err != nil {
		t.Fatal(err)
	}
	type event struct {
		id      int64
		typ     string
		payload string
	}
	var events []event
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.id, &e.typ, &e.payload); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		o.last = e.id
		h, ok := o.handlers[e.typ]
		if !ok {
			t.Fatalf("%s: no search handler for %s", what, e.typ)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(e.payload), &payload); err != nil {
			t.Fatal(err)
		}
		if err := h(ctx, payload); err != nil {
			t.Fatalf("%s: the handler of %s failed on %s: %v", what, e.typ, e.payload, err)
		}
		o.seen[e.typ] = true
	}
}

// Fix round 1 of Task 9: every event type the artifacts module writes through its real Postgres
// repositories reaches the search handlers with the payload they parse (a missing field would be
// ErrBadPayload, retried until the outbox gives up), and the index ends in line with the module.
func TestEveryArtifactsEventFromPostgresIsHandledBySearch(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	rt := bareRuntime(t)
	rt.Pool = pool
	art := newArtifactsWiring(rt, newIdentityWiring(rt))
	srch := searchWiringOver(rt, searchinfra.NewPgIndex(pool), embedderHandle{Embedder: unitEmbedder{}}, fakeTools{}, art.service)
	out := &outboxDelivery{pool: pool, handlers: srch.service.EventHandlers(), seen: map[string]bool{}}
	d := art.deps

	admin := identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a1", Role: identity.RoleAdmin, Groups: []string{}, Via: identity.ViaSession}
	author := identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a2", Role: identity.RoleMember, Groups: []string{}}
	reviewer := identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a3", Role: identity.RoleMember, Groups: []string{"rev"}}
	skill := func(slug, body string) []artapp.FileInput {
		return []artapp.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: " + slug + "\ndescription: about " + slug + "\n---\n" + body)}}
	}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		out.deliver(t, what)
	}
	version := func(what string) func(artapp.VersionView, error) artapp.VersionView {
		return func(v artapp.VersionView, err error) artapp.VersionView {
			t.Helper()
			must(what, err)
			return v
		}
	}

	_, err := artapp.CreateFolder(ctx, d, artapp.CreateFolderCommand{Principal: admin, Slug: "rev", Name: "Reviewed", Description: "reviewed skills"})
	must("create folder rev", err)
	policy := artdomain.DefaultPolicy()
	policy.Review = artdomain.ReviewRequired
	policy.Reviewers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"rev"}}
	_, err = artapp.SetFolderPolicy(ctx, d, artapp.SetFolderPolicyCommand{Principal: admin, Slug: "rev", Policy: &policy})
	must("set policy", err)

	version("create alpha")(art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{Principal: admin, Kind: artifacts.KindSkill, Slug: "alpha", Files: skill("alpha", "first")}))
	version("submit alpha")(art.service.SubmitVersion(ctx, artapp.SubmitVersionCommand{Principal: admin, Kind: artifacts.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skill("alpha", "second")}))
	version("restore alpha")(art.service.RestoreVersion(ctx, artapp.RestoreVersionCommand{Principal: admin, Kind: artifacts.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 2}))
	version("create helper")(art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{
		Principal: admin, Kind: artifacts.KindSubagent, Slug: "helper",
		Files: []artapp.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: helper\ndescription: helps\n---\nbody")}},
	}))

	beta := version("create beta")(art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{Principal: author, Kind: artifacts.KindSkill, Slug: "beta", FolderSlug: "rev", Files: skill("beta", "draft")}))
	if beta.State != artifacts.StatePending {
		t.Fatalf("beta is %s, want pending", beta.State)
	}
	version("reject beta")(art.service.RejectVersion(ctx, artapp.ReviewCommand{Principal: reviewer, Kind: artifacts.KindSkill, Slug: "beta", VersionID: beta.ID}))
	beta = version("resubmit beta")(art.service.SubmitVersion(ctx, artapp.SubmitVersionCommand{Principal: author, Kind: artifacts.KindSkill, Slug: "beta", Files: skill("beta", "final")}))
	version("approve beta")(art.service.ApproveVersion(ctx, artapp.ReviewCommand{Principal: reviewer, Kind: artifacts.KindSkill, Slug: "beta", VersionID: beta.ID}))

	must("move alpha", art.service.MoveArtifact(ctx, artapp.MoveArtifactCommand{Principal: admin, Kind: artifacts.KindSkill, Slug: "alpha", ToFolder: "rev"}))
	must("archive helper", art.service.ArchiveArtifact(ctx, artapp.ArtifactCommand{Principal: admin, Kind: artifacts.KindSubagent, Slug: "helper"}))
	must("unarchive helper", art.service.UnarchiveArtifact(ctx, artapp.ArtifactCommand{Principal: admin, Kind: artifacts.KindSubagent, Slug: "helper"}))

	_, err = artapp.CreateFolder(ctx, d, artapp.CreateFolderCommand{Principal: admin, Slug: "old", Name: "Old", Description: "old skills"})
	must("create folder old", err)
	version("create gamma")(art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{Principal: admin, Kind: artifacts.KindSkill, Slug: "gamma", FolderSlug: "old", Files: skill("gamma", "g")}))
	_, err = artapp.ArchiveFolder(ctx, d, artapp.FolderCommand{Principal: admin, Slug: "old"})
	must("archive folder old", err)
	_, err = artapp.UnarchiveFolder(ctx, d, artapp.FolderCommand{Principal: admin, Slug: "old"})
	must("unarchive folder old", err)

	var missing []string
	for _, typ := range artifacts.EventTypes() {
		if !out.seen[typ] {
			missing = append(missing, typ)
		}
	}
	if len(missing) != 0 {
		t.Fatalf("no write emitted %v", missing)
	}

	// The index is in line: alpha in rev (moved), beta published, helper back; gamma archived.
	rows, err := pool.Query(ctx, `select d.title || ':' || f.slug from search.documents d join artifacts.folders f on f.id = d.folder_id
		where d.source = 'artifacts' order by d.title`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	sort.Strings(got)
	if want := []string{"alpha:rev", "beta:rev", "helper:general"}; !slices.Equal(got, want) {
		t.Fatalf("documents %v, want %v", got, want)
	}
}
