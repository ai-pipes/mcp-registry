package cli

import (
	"context"
	"errors"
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

// selectSubagentTargets resolves -a for the subagent commands: the targets in order without
// repeats, "*" all of them. None given is Claude Code, which detect requires to be installed
// (~/.claude). An agent without subagent support, or an unknown one, is a usage error.
func selectSubagentTargets(ids []string, home string, detect bool) ([]subagent.Target, error) {
	supported := make([]string, len(subagent.Targets))
	for i, t := range subagent.Targets {
		supported[i] = t.ID
	}
	if len(ids) == 0 {
		if detect {
			if _, err := os.Stat(filepath.Join(home, ".claude")); err != nil {
				return nil, usage.Errorf("no supported coding agent found; pass -a %s", strings.Join(supported, " or -a "))
			}
		}
		return slices.Clone(subagent.Targets[:1]), nil
	}
	if slices.Contains(ids, "*") {
		return slices.Clone(subagent.Targets), nil
	}
	var picked []subagent.Target
	for _, id := range ids {
		i := slices.IndexFunc(subagent.Targets, func(t subagent.Target) bool { return t.ID == id })
		if i >= 0 {
			if !slices.ContainsFunc(picked, func(t subagent.Target) bool { return t.ID == id }) {
				picked = append(picked, subagent.Targets[i])
			}
			continue
		}
		if !slices.ContainsFunc(install.Agents, func(a install.Agent) bool { return a.ID == id }) {
			known := make([]string, len(install.Agents))
			for j, a := range install.Agents {
				known[j] = a.ID
			}
			return nil, usage.Errorf("unknown agent %q; known: %s", id, strings.Join(known, ", "))
		}
		return nil, usage.Errorf("%s does not support subagents (supported: %s)", id, strings.Join(supported, ", "))
	}
	return picked, nil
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

// subagentScope is what every subagent command works on: one target's agents directory, its
// ownership manifest (kept in step with the files) and the registry.
type subagentScope struct {
	env      *Env
	client   *registry.Client
	server   string // the connection URL without trailing slashes (C8)
	target   subagent.Target
	dir      string
	manifest subagent.Manifest
	// passOver: the agent came with '*', which is older than it (Target.Late). What it cannot take,
	// files there that are not ours and a directory that cannot be used are left alone with a warning:
	// nobody's script begins to fail.
	passOver bool
}

// openSubagentScopes connects and reads the manifest of each target's agents directory in the
// project (or, global, home); an invalid manifest fails before any request, or leaves out an agent
// that is passed over. ids are those of -a.
func openSubagentScopes(env *Env, global bool, ids []string, targets []subagent.Target) ([]*subagentScope, error) {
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
	client, server := env.client(c), strings.TrimRight(c.URL, "/")
	scopes := make([]*subagentScope, 0, len(targets))
	for _, t := range targets {
		dir, passOver := t.Dir(cwd, home, global), t.Late && slices.Contains(ids, "*")
		m, err := subagent.ReadManifest(dir)
		if err != nil && passOver {
			_, _ = fmt.Fprintf(env.Stderr, "warning: skipped for %s: %s\n", t.Name, safe(err.Error()))
			continue
		}
		if err != nil {
			return nil, err
		}
		scopes = append(scopes, &subagentScope{env: env, client: client, server: server, target: t, dir: dir, manifest: m, passOver: passOver})
	}
	return scopes, nil
}

// dirError is a failure of the agent's directory, not of the registry or of the subagent.
type dirError struct{ error }

func (e dirError) Unwrap() error { return e.error }

func inDir(err error) error {
	if err == nil {
		return nil
	}
	return dirError{err}
}

// passing is one, for which a directory that cannot be used is a warning when the agent is passed over.
func (s *subagentScope) passing(one func(slug string) (bool, error)) func(slug string) (bool, error) {
	return func(slug string) (bool, error) {
		ok, err := one(slug)
		if s.passOver && errors.As(err, new(dirError)) {
			s.skip(slug, "", err.Error())
			return true, nil
		}
		return ok, err
	}
}

// inspect tells whose the file of slug is.
func (s *subagentScope) inspect(slug string) (subagent.State, subagent.Entry, error) {
	state, entry, err := subagent.Inspect(s.dir, slug, s.target.Ext, s.server, s.manifest)
	return state, entry, inDir(err)
}

// skip says that slug is passed over for this agent, and that what it has stays.
func (s *subagentScope) skip(slug, kept, reason string) {
	if kept != "" {
		kept = ", which " + kept
	}
	_, _ = fmt.Fprintf(s.env.Stderr, "warning: %s: skipped for %s%s: %s\n", safe(slug), s.target.Name, kept, safe(reason))
}

// skipForeign is skip for a file at slug's path that is not ours; false when it is not passed over.
func (s *subagentScope) skipForeign(slug string) bool {
	if s.passOver {
		s.skip(slug, "", s.path(slug)+" was not installed by skills-registry or was modified")
	}
	return s.passOver
}

// refused tells whether the target cannot take view, which is an error, or a warning when it is
// passed over. What is installed stays as it is.
func (s *subagentScope) refused(slug string, view subagent.View) (bool, error) {
	if s.target.Refusal == nil {
		return false, nil
	}
	reason := s.target.Refusal(view)
	if reason == nil {
		return false, nil
	}
	state, entry, err := s.inspect(slug)
	if err != nil {
		return true, err
	}
	kept := ""
	if state == subagent.Ours {
		kept = fmt.Sprintf("keeps v%d", entry.Version)
	}
	if s.passOver {
		s.skip(slug, kept, reason.Error())
		return true, nil
	}
	if kept != "" {
		return true, fmt.Errorf("%w; %s %s", reason, s.target.Name, kept)
	}
	return true, reason
}

// path is the subagent's file, <dir>/<slug> with the target's extension.
func (s *subagentScope) path(slug string) string { return filepath.Join(s.dir, slug+s.target.Ext) }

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
	text, err := s.target.Render(view, mcpServer)
	if err != nil {
		return "", err
	}
	entry := subagent.Entry{
		Server: s.server, Version: view.Version, SHA256: kit.SHA256Hex([]byte(text)), MCPServer: mcpServer, Tools: view.Tools,
	}
	left, err := subagent.Install(s.dir, slug, s.target.Ext, text, s.manifest, entry)
	s.warnLeft(slug, left)
	return text, inDir(err)
}

// uninstall removes the file of slug and its record.
func (s *subagentScope) uninstall(slug string) error {
	left, err := subagent.Uninstall(s.dir, slug, s.target.Ext, s.manifest)
	s.warnLeft(slug, left)
	return inDir(err)
}

// warnLeft names a temporary file that could not be deleted; "" is none.
func (s *subagentScope) warnLeft(slug, left string) {
	if left != "" {
		_, _ = fmt.Fprintf(s.env.Stderr, "warning: %s: could not delete %s; it is not needed any more\n", safe(slug), safe(left))
	}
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
	oldText, err := os.ReadFile(s.path(slug)) //nolint:gosec // G304: the file of a checked slug in the agents directory, inspected as ours
	if err != nil {
		return false, inDir(err)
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
	warnChecks(ctx, s.env, s.client, registry.KindSubagent, slug, view.Version)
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
