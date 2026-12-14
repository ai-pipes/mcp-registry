package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/subagent"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var subagentInstallOpts = []opt{
	{name: "global", short: 'g', kind: boolOpt},
	{name: "agent", short: 'a', kind: multiOpt},
	{name: "folder", kind: stringOpt},
	{name: "mcp-server", kind: stringOpt},
	{name: "force", kind: boolOpt},
	{name: "yes", kind: boolOpt},
}

// subagentInstaller installs subagents into one scope; mcpServer is "" unless --mcp-server was
// given (then the recorded name, else defaultMCPServer, is used).
type subagentInstaller struct {
	*subagentScope
	force, yes bool
	mcpServer  string
}

// subagentInstallCmd is `subagent install <slug>... [--folder <slug>] [-g] [-a claude-code]
// [--mcp-server <name>] [--force] [--yes]`: each one after another; exit 1 when any failed.
func subagentInstallCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, subagentInstallOpts, 0, -1)
	if err != nil {
		return 0, err
	}
	if err := checkSubagentSlugs(p.positionals); err != nil {
		return 0, err
	}
	folder, byFolder := p.strings["folder"]
	if len(p.positionals) == 0 && !byFolder {
		return 0, usage.Errorf("missing argument")
	}
	mcpServer, given := p.strings["mcp-server"]
	if given {
		if err := subagent.CheckMCPServer(mcpServer); err != nil {
			return 0, err
		}
	}
	home, err := env.homeDir()
	if err != nil {
		return 0, err
	}
	if err := selectSubagentTarget(p.multi["agent"], home); err != nil {
		return 0, err
	}
	s, err := openSubagentScope(env, p.bools["global"])
	if err != nil {
		return 0, err
	}
	in := &subagentInstaller{subagentScope: s, force: p.bools["force"], yes: p.bools["yes"], mcpServer: mcpServer}

	slugs, folderOK := p.positionals, true
	if byFolder {
		list, err := s.client.List(ctx, registry.KindSubagent, registry.ListQuery{Folder: folder})
		if err != nil {
			return 0, err
		}
		if len(list) == 0 {
			_, _ = fmt.Fprintf(env.Stderr, "error: folder %s has no active subagents\n", safe(folder))
			folderOK = false
		}
		for _, a := range list {
			slugs = append(slugs, a.Slug)
		}
	}
	ok := eachSubagent(ctx, env, unique(slugs), func(slug string) (bool, error) { return in.installOne(ctx, slug) })
	return exitCode(folderOK && ok), nil
}

// unique is list without repeats, in first-seen order.
func unique(list []string) []string {
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// summary is what the installed line tells about a subagent's permissions (the registry's tools).
func summary(v subagent.View) string {
	skills := "none"
	if len(v.Skills) > 0 {
		skills = strings.Join(v.Skills, ", ")
	}
	return fmt.Sprintf("model %s; tools %s; skills %s", v.Model, subagent.ToolsText(v.Tools), skills)
}

// installOne installs one subagent: false (the reason printed) for a refusal, a conflict or a
// tools change held back.
func (in *subagentInstaller) installOne(ctx context.Context, slug string) (bool, error) {
	stderr, stdout := in.env.Stderr, in.env.Stdout
	a, err := in.get(ctx, slug)
	switch {
	case err != nil:
		return false, err
	case a == nil:
		_, _ = fmt.Fprintf(stderr, "error: subagent %s not found\n", safe(slug))
		return false, nil
	case a.Status == "archived":
		_, _ = fmt.Fprintf(stderr, "error: subagent %s is archived\n", safe(slug))
		return false, nil
	case noPublished(in.env, a):
		return false, nil
	}
	path := in.path(slug)
	state, entry, err := subagent.Inspect(in.dir, slug, in.server, in.manifest)
	if err != nil {
		return false, err
	}
	if state == subagent.Foreign && !in.force {
		_, _ = fmt.Fprintf(stderr, "conflict: %s was not installed by skills-registry or was modified; use --force\n", safe(path))
		return false, nil
	}
	view, err := subagent.ViewFrom(a)
	if err != nil {
		return false, err
	}
	if state == subagent.Ours {
		if entry.Version != view.Version {
			return in.applyUpdate(ctx, slug, entry, view, in.yes, in.serverFor(entry))
		}
		if in.mcpServer == "" || in.mcpServer == entry.MCPServer {
			_, _ = fmt.Fprintf(stdout, "%s v%d is already installed\n", safe(slug), view.Version)
			return true, nil
		}
		if _, err := in.write(slug, view, in.mcpServer); err != nil {
			return false, err
		}
		_, _ = fmt.Fprintf(stdout, "rewrote %s v%d for MCP server %s\n", safe(slug), view.Version, in.mcpServer)
		in.warnInvisibleSkills(ctx, slug, view)
		return true, nil
	}
	if _, err := in.write(slug, view, in.serverFor(subagent.Entry{MCPServer: defaultMCPServer})); err != nil {
		return false, err
	}
	_, _ = fmt.Fprintf(stdout, "installed %s v%d (%s) → %s\n", safe(slug), view.Version, safe(summary(view)), safe(path))
	in.warnInvisibleSkills(ctx, slug, view)
	return true, nil
}

// serverFor is the MCP server name to render with: --mcp-server, else the entry's.
func (in *subagentInstaller) serverFor(entry subagent.Entry) string {
	if in.mcpServer != "" {
		return in.mcpServer
	}
	return entry.MCPServer
}
