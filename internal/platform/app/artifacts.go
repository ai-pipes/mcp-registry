package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
	artinfra "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
)

// artifactsWiring is the artifacts module built from the runtime. Building it does no I/O.
type artifactsWiring struct {
	rt      Runtime
	id      *identity.Service
	deps    artifacts.Deps
	service *artifacts.Service
	// search is the module's search port, bound to the search service by bindSearch.
	search *lateArtifactSearch
}

func newArtifactsWiring(rt Runtime, id identityWiring) artifactsWiring {
	return artifactsWiringOver(rt, id, artinfra.NewPg(rt.Pool))
}

// artifactsWiringOver builds the module over the given repositories (tests hand in their own).
func artifactsWiringOver(rt Runtime, id identityWiring, repos artinfra.Repos) artifactsWiring {
	if id.service == nil {
		// Named people are checked and authors named through identity: a nil port would panic at
		// the first policy with a person in it.
		panic("artifacts wiring: no people (the identity service is missing)")
	}
	late := &lateArtifactSearch{}
	deps := artifacts.Deps{
		Artifacts: repos.Artifacts, Folders: repos.Folders, SkillSets: repos.SkillSets, Blobs: repos.Blobs,
		Hasher: artinfra.SHA256Hasher{}, Decoder: artinfra.YAMLDecoder{}, IDs: artinfra.NewUUIDs(), Clock: rt.Clock,
		People: artifactsPeople{id.service}, Search: late, Imports: repos.Imports,
		ContentChecks: artifacts.CheckMode(rt.Config.ArtifactContentChecks),
		Tracer:        rt.Tracer,
	}
	return artifactsWiring{rt: rt, id: id.service, deps: deps, service: artifacts.New(deps), search: late}
}

// bindSearch hands the artifacts' search port the search service. Search is built from the
// artifacts service (it indexes the artifacts), so the port is bound right after it.
func (w artifactsWiring) bindSearch(srch searchWiring) { w.search.srch = srch.service }

// errArtifactSearchUnwired is the answer of the search port before bindSearch.
var errArtifactSearchUnwired = errors.New("artifacts search is not wired")

// lateArtifactSearch is the artifacts module's ArtifactSearch port over the search module's
// SearchArtifacts, bound after both modules are built.
type lateArtifactSearch struct{ srch *search.Service }

func (l *lateArtifactSearch) Search(ctx context.Context, query string, limit int, kinds, folderIDs []string) ([]artifacts.SearchHit, error) {
	if l.srch == nil {
		return nil, errArtifactSearchUnwired
	}
	found, err := l.srch.SearchArtifacts(ctx, query, limit, search.ArtifactFilter{Kinds: kinds, FolderIDs: folderIDs})
	if err != nil {
		return nil, err
	}
	out := make([]artifacts.SearchHit, 0, len(found))
	for _, h := range found {
		out = append(out, artifacts.SearchHit{ID: h.ID, Score: h.Score})
	}
	return out, nil
}

// artifactsPeople is the artifacts module's People port over identity's root: which user ids name
// a stored person or service account (a policy or a baseline granted by name), and their names
// (who wrote a version), and how access rules see them (the access check of an administrator).
type artifactsPeople struct{ svc *identity.Service }

func (p artifactsPeople) Existing(ctx context.Context, ids []string) ([]string, error) {
	return p.svc.ExistingUsers(ctx, ids)
}

func (p artifactsPeople) Names(ctx context.Context, ids []string) (map[string]string, error) {
	return p.svc.UserNames(ctx, ids)
}

func (p artifactsPeople) Subjects(ctx context.Context, by artifacts.Principal, ids []string) (map[string]artifacts.AccessSubject, error) {
	return p.svc.AccessSubjects(ctx, by, ids)
}

// module is what artifacts adds to the server: its REST API under the token prefixes (a session or
// an `sk_` token, httpx.CSRF's exemption there), the large body limit for uploads under
// /api/artifacts, and the event types it writes, which the search module handles (the assembly
// checks that every one has a handler), and the operator command import-skills-registry. Its MCP
// tools reach /mcp through the gateway wiring (gatewayWiring.mcpDeps).
func (w artifactsWiring) module() Module {
	routes, prefixes := arthttp.Routes(w.id, w.service)
	return Module{
		Routes: routes, Prefixes: prefixes,
		TokenPrefixes: arthttp.TokenPrefixes, UploadPrefixes: []string{arthttp.UploadPrefix},
		Emits:    artifacts.EventTypes(),
		Commands: w.commands(),
	}
}
