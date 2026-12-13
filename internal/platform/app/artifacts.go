package app

import (
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	artinfra "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
)

// artifactsWiring is the artifacts module built from the runtime. Building it does no I/O.
type artifactsWiring struct {
	rt      Runtime
	deps    artifacts.Deps
	service *artifacts.Service
}

func newArtifactsWiring(rt Runtime) artifactsWiring {
	return artifactsWiringOver(rt, artinfra.NewPg(rt.Pool))
}

// artifactsWiringOver builds the module over the given repositories (tests hand in their own).
func artifactsWiringOver(rt Runtime, repos artinfra.Repos) artifactsWiring {
	deps := artifacts.Deps{
		Artifacts: repos.Artifacts, Folders: repos.Folders, SkillSets: repos.SkillSets, Blobs: repos.Blobs,
		Hasher: artinfra.SHA256Hasher{}, Decoder: artinfra.YAMLDecoder{}, IDs: artinfra.NewUUIDs(), Clock: rt.Clock,
	}
	return artifactsWiring{rt: rt, deps: deps, service: artifacts.New(deps)}
}

// module is what artifacts adds to the server: for now only the event types it writes, which the
// search module handles (the assembly checks that every one has a handler). Its routes, MCP tools
// and commands come with the interfaces (plan 03).
func (w artifactsWiring) module() Module { return Module{Emits: artifacts.EventTypes()} }
