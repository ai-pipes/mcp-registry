package http

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// MCPService is what the MCP meta-tools call of the artifacts root (*artifacts.Service), so that
// tests can put a fake behind them.
type MCPService interface {
	SearchArtifacts(ctx context.Context, q artifacts.SearchQuery) (artifacts.SearchResult, error)
	ServedSkill(ctx context.Context, p artifacts.Principal, slug string) (*artifacts.ArtifactView, error)
	ListFolders(ctx context.Context, p artifacts.Principal, status string) ([]artifacts.FolderListing, error)
	GetFile(ctx context.Context, p artifacts.Principal, kind artifacts.Kind, slug string, version int, path string) ([]byte, artifacts.ManifestEntry, error)
}

// MCP is what the artifacts module adds to /mcp: the skill meta-tools search_skills, list_folders
// and get_skill. It satisfies the gateway's MCPExtension structurally (standard-library and
// identity types only), so the module never imports the gateway.
type MCP struct {
	svc MCPService
	log *slog.Logger
}

// NewMCP is the extension over svc; log receives what the tools note beside their answers (nil is
// slog's default).
func NewMCP(svc MCPService, log *slog.Logger) *MCP {
	if log == nil {
		log = slog.Default()
	}
	return &MCP{svc: svc, log: log}
}

// mcpInstructions is appended to the gateway's instructions.
const mcpInstructions = "Skills: before a task that needs specialized knowledge, a project convention or a repeatable process, call search_skills with a short description of the task; if a result fits, call get_skill with its slug and follow its SKILL.md (load other files only when SKILL.md says so, with get_skill(slug, path)). list_folders gives folder slugs to narrow search_skills."

// MCPTools are the definitions of search_skills, list_folders and get_skill, in skills-registry's
// order.
func (m *MCP) MCPTools() []json.RawMessage { return toolDefinitions() }

// MCPMethods are none yet (skills/* and resources/* come with SEP-2640).
func (m *MCP) MCPMethods() []string { return nil }

// MCPServe serves no method yet.
func (m *MCP) MCPServe(context.Context, identity.Principal, string, map[string]json.RawMessage) ([]byte, int, string, error) {
	return nil, 0, "", nil
}

// MCPCapabilities are none yet.
func (m *MCP) MCPCapabilities() map[string]json.RawMessage { return nil }

// MCPExtensions are none yet.
func (m *MCP) MCPExtensions() map[string]json.RawMessage { return nil }

// MCPInstructions is the skills paragraph of the instructions.
func (m *MCP) MCPInstructions() string { return mcpInstructions }
