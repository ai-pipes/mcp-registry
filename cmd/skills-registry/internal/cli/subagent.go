package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/install"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/subagent"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// defaultMCPServer is the name the gateway's token dialog and scripts/install.sh register the
// registry's MCP server under; used when neither --mcp-server nor a recorded name gives one.
const defaultMCPServer = "mcp-registry"

// subagentTarget is the only coding agent subagents are installed for.
const subagentTarget = "claude-code"

// subagentCommands are the subagent subcommands by name.
var subagentCommands = map[string]command{
	"list":      subagentListCmd,
	"install":   subagentInstallCmd,
	"update":    subagentUpdateCmd,
	"uninstall": subagentUninstallCmd,
}

// subagentCmd is `subagent list | install | update | uninstall`.
func subagentCmd(ctx context.Context, args []string, env *Env) (int, error) {
	if len(args) == 0 {
		return 0, usage.Errorf("missing subagent command")
	}
	name := args[0]
	if name == "--help" || name == "-h" || name == "help" {
		_, _ = fmt.Fprintf(env.Stdout, "usage: skills-registry subagent <command> [options]\n\n%s\n", subagentUsage)
		return 0, nil
	}
	run, ok := subagentCommands[name]
	if !ok {
		return 0, usage.Errorf("unknown subagent command \"%s\"", name)
	}
	return run(ctx, args[1:], env)
}

// selectSubagentTarget checks -a for the subagent commands: only Claude Code (or "*") supports
// subagents; none given needs Claude Code detected (~/.claude). Anything else is a usage error.
func selectSubagentTarget(ids []string, home string) error {
	if len(ids) == 0 {
		if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
			return nil
		}
		return usage.Errorf("no supported coding agent found; pass -a %s", subagentTarget)
	}
	for _, id := range ids {
		if id == subagentTarget || id == "*" {
			continue
		}
		if !slices.ContainsFunc(install.Agents, func(a install.Agent) bool { return a.ID == id }) {
			known := make([]string, len(install.Agents))
			for i, a := range install.Agents {
				known[i] = a.ID
			}
			return usage.Errorf("unknown agent %q; known: %s", id, strings.Join(known, ", "))
		}
		return usage.Errorf("%s does not support subagents (supported: %s)", id, subagentTarget)
	}
	return nil
}

// checkSubagentSlugs refuses a positional that is not a subagent slug: a usage error.
func checkSubagentSlugs(slugs []string) error {
	for _, s := range slugs {
		if !kit.IsSlug(s) {
			return usage.Errorf("invalid subagent slug \"%s\"", s)
		}
	}
	return nil
}

// subagentScope is what every subagent command works on: one agents directory, its ownership
// manifest (kept in step with the files) and the registry.
type subagentScope struct {
	env      *Env
	client   *registry.Client
	server   string // the connection URL without trailing slashes (C8)
	dir      string
	manifest subagent.Manifest
}

// openSubagentScope connects and reads the manifest of the project's (or, global, home's) agents
// directory; an invalid manifest fails before any request.
func openSubagentScope(env *Env, global bool) (*subagentScope, error) {
	home, err := env.homeDir()
	if err != nil {
		return nil, err
	}
	cwd := ""
	if !global {
		if cwd, err = env.workDir(); err != nil {
			return nil, err
		}
	}
	c, err := requireConnection(env)
	if err != nil {
		return nil, err
	}
	dir := subagent.AgentsDir(cwd, home, global)
	m, err := subagent.ReadManifest(dir)
	if err != nil {
		return nil, err
	}
	return &subagentScope{env: env, client: env.client(c), server: strings.TrimRight(c.URL, "/"), dir: dir, manifest: m}, nil
}

// path is <dir>/<slug>.md.
func (s *subagentScope) path(slug string) string { return filepath.Join(s.dir, slug+".md") }

// get is the subagent slug from the registry, nil when it does not exist; an answer for another
// slug is an error (it would be written under the asked name).
func (s *subagentScope) get(ctx context.Context, slug string) (*registry.Artifact, error) {
	a, err := s.client.Get(ctx, registry.KindSubagent, slug)
	if err != nil || a == nil {
		return nil, err
	}
	if a.Slug != slug {
		return nil, fmt.Errorf("the server answered with subagent %s", a.Slug)
	}
	return a, nil
}

// write renders view for mcpServer, writes it and records it in the manifest: the rendered text.
func (s *subagentScope) write(slug string, view subagent.View, mcpServer string) (string, error) {
	text, err := subagent.Render(view, mcpServer)
	if err != nil {
		return "", err
	}
	if err := subagent.WriteFile(s.dir, slug, text); err != nil {
		return "", err
	}
	s.manifest.Subagents[slug] = subagent.Entry{
		Server: s.server, Version: view.Version, SHA256: kit.SHA256Hex([]byte(text)), MCPServer: mcpServer, Tools: view.Tools,
	}
	if err := subagent.WriteManifest(s.dir, s.manifest); err != nil {
		return "", err
	}
	return text, nil
}

// warnInvisibleSkills prints one warning per skill of view the registry answers 404 for (spec
// §6.1: a 404 does not tell hidden from absent), and one per skill it could not check; called only
// after the file was written (C14), it never fails the command.
func (s *subagentScope) warnInvisibleSkills(ctx context.Context, slug string, view subagent.View) {
	for _, skill := range view.Skills {
		a, err := s.client.Get(ctx, registry.KindSkill, skill)
		if ctx.Err() != nil {
			return // Ctrl-C
		}
		if err != nil {
			// The file is written: a failed check is a warning, never a failure (planner call 9).
			_, _ = fmt.Fprintf(s.env.Stderr, "warning: cannot check skill %s: %s\n", safe(skill), safe(err.Error()))
			loginHint(s.env, err)
			continue
		}
		if a == nil {
			_, _ = fmt.Fprintf(s.env.Stderr, "warning: %s: skill %s is not visible to you or does not exist\n", safe(slug), safe(skill))
		}
	}
}

// applyUpdate rewrites an installed subagent of ours with another version unless the tools gate
// holds it back (spec §11.5): false when held back, the file then untouched. The gate compares the
// registry's tools (recorded vs new), never the rendered ones.
func (s *subagentScope) applyUpdate(ctx context.Context, slug string, entry subagent.Entry, view subagent.View, yes bool, mcpServer string) (bool, error) {
	change, moved := subagent.ToolsChange(entry.Tools, view.Tools)
	if moved && !yes {
		_, _ = fmt.Fprintf(s.env.Stderr, "permissions changed for %s: %s; rerun with --yes to apply\n", safe(slug), safe(change))
		return false, nil
	}
	oldText, err := os.ReadFile(s.path(slug)) //nolint:gosec // G304: <checked slug>.md in the agents directory, inspected as ours
	if err != nil {
		return false, err
	}
	text, err := s.write(slug, view, mcpServer)
	if err != nil {
		return false, err
	}
	fields := "no field changes"
	if f := subagent.ChangedFields(string(oldText), text, moved); len(f) > 0 {
		fields = strings.Join(f, ", ")
	}
	_, _ = fmt.Fprintf(s.env.Stdout, "updated %s v%d → v%d (%s)\n", safe(slug), entry.Version, view.Version, fields)
	s.warnInvisibleSkills(ctx, slug, view)
	return true, nil
}

// eachSubagent runs one(slug) for every slug in order, printing each error with the slug (made
// terminal-safe); false when any of them failed. It stops, silently, once ctx is cancelled.
func eachSubagent(ctx context.Context, env *Env, slugs []string, one func(slug string) (bool, error)) bool {
	ok := true
	for _, slug := range slugs {
		done, err := one(slug)
		if ctx.Err() != nil {
			return false // Ctrl-C: Run exits 130, no error for this or the remaining subagents
		}
		if err != nil {
			reportFor(env, safe(slug), err)
		}
		ok = ok && done && err == nil
	}
	return ok
}

// exitCode is 0 when ok, else 1.
func exitCode(ok bool) int {
	if ok {
		return 0
	}
	return 1
}

// noPublished prints, without the slug prefix (C4), that a has nothing published: true then.
func noPublished(env *Env, a *registry.Artifact) bool {
	if a.Current != nil && a.Current.Number != nil {
		return false
	}
	_, _ = fmt.Fprintf(env.Stderr, "error: subagent %s has no published version\n", safe(a.Slug))
	return true
}
