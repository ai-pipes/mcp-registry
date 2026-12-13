package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	artinfra "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// artifactsWiring is the artifacts module built from the runtime. Building it does no I/O.
type artifactsWiring struct {
	rt      Runtime
	deps    artifacts.Deps
	service *artifacts.Service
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
	deps := artifacts.Deps{
		Artifacts: repos.Artifacts, Folders: repos.Folders, SkillSets: repos.SkillSets, Blobs: repos.Blobs,
		Hasher: artinfra.SHA256Hasher{}, Decoder: artinfra.YAMLDecoder{}, IDs: artinfra.NewUUIDs(), Clock: rt.Clock,
		People: artifactsPeople{id.service},
	}
	return artifactsWiring{rt: rt, deps: deps, service: artifacts.New(deps)}
}

// artifactsPeople is the artifacts module's People port over identity's root: which user ids name
// a stored person or service account (a policy or a baseline granted by name), and their names
// (who wrote a version).
type artifactsPeople struct{ svc *identity.Service }

func (p artifactsPeople) Existing(ctx context.Context, ids []string) ([]string, error) {
	return p.svc.ExistingUsers(ctx, ids)
}

func (p artifactsPeople) Names(ctx context.Context, ids []string) (map[string]string, error) {
	return p.svc.UserNames(ctx, ids)
}

// module is what artifacts adds to the server: for now only the event types it writes, which the
// search module handles (the assembly checks that every one has a handler). Its routes, MCP tools
// and commands come with the interfaces (plan 03).
func (w artifactsWiring) module() Module { return Module{Emits: artifacts.EventTypes()} }
