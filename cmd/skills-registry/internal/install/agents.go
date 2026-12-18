// Package install places registry skills where coding agents read them: the agents' skills
// directories, the canonical copy and its links, the ownership marker, atomic writes and the
// symlink-or-copy fallback. It touches only the paths it is given.
package install

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// Agent is a coding agent: its skills directory in a project (relative to the working directory)
// and globally (relative to home), and the home directory whose presence means the agent is
// installed. Paths use '/'; a new agent is a new row.
type Agent struct{ ID, Project, Global, Detect string }

// Agents are the known agents, in the TypeScript CLI's order (checked against
// vercel-labs/skills docs/agents.md), then the ones added since: pi (pi.dev; it reads project
// skills from .agents/skills and global ones from ~/.pi/agent/skills).
var Agents = []Agent{
	{"claude-code", ".claude/skills", ".claude/skills", ".claude"},
	{"codex", ".agents/skills", ".agents/skills", ".codex"},
	{"cursor", ".agents/skills", ".cursor/skills", ".cursor"},
	{"gemini-cli", ".agents/skills", ".gemini/skills", ".gemini"},
	{"github-copilot", ".agents/skills", ".copilot/skills", ".copilot"},
	{"opencode", ".agents/skills", ".config/opencode/skills", ".config/opencode"},
	{"cline", ".agents/skills", ".agents/skills", ".cline"},
	{"windsurf", ".windsurf/skills", ".codeium/windsurf/skills", ".codeium/windsurf"},
	{"goose", ".goose/skills", ".config/goose/skills", ".config/goose"},
	{"amp", ".agents/skills", ".config/agents/skills", ".config/amp"},
	{"roo", ".roo/skills", ".roo/skills", ".roo"},
	{"pi", ".agents/skills", ".pi/agent/skills", ".pi"},
}

// SelectAgents picks agents by id: none given are the agents detected under home, "*" is all of
// them, duplicates count once and an unknown id is a usage error.
func SelectAgents(ids []string, home string) ([]Agent, error) {
	if len(ids) == 0 {
		var found []Agent
		for _, a := range Agents {
			if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(a.Detect))); err == nil {
				found = append(found, a)
			}
		}
		return found, nil
	}
	if slices.Contains(ids, "*") {
		return slices.Clone(Agents), nil
	}
	var picked []Agent
	for _, id := range ids {
		i := slices.IndexFunc(Agents, func(a Agent) bool { return a.ID == id })
		if i < 0 {
			known := make([]string, len(Agents))
			for j, a := range Agents {
				known[j] = a.ID
			}
			return nil, usage.Errorf("unknown agent %q; known: %s", id, strings.Join(known, ", "))
		}
		if !slices.Contains(picked, Agents[i]) {
			picked = append(picked, Agents[i])
		}
	}
	return picked, nil
}
