package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/subagent"
)

var subagentUpdateOpts = []opt{
	{name: "global", short: 'g', kind: boolOpt},
	{name: "agent", short: 'a', kind: multiOpt},
	{name: "yes", kind: boolOpt},
}

// subagentUpdateCmd is `subagent update [<slug>...] [-g] [-a <agent>]... [--yes]`: every installed
// subagent of each target (Claude Code when no -a) when no slug is given; exit 1 when any failed or
// was held back.
func subagentUpdateCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, subagentUpdateOpts, 0, -1)
	if err != nil {
		return 0, err
	}
	if err := checkSubagentSlugs(p.positionals); err != nil {
		return 0, err
	}
	targets, err := selectSubagentTargets(p.multi["agent"], "", false)
	if err != nil {
		return 0, err
	}
	scopes, err := openSubagentScopes(env, p.bools["global"], targets)
	if err != nil {
		return 0, err
	}
	yes, ok := p.bools["yes"], true
	for _, s := range scopes {
		s.passOver = passesOver(p.multi["agent"], s.target)
		slugs := p.positionals
		if len(slugs) == 0 {
			slugs = slices.Sorted(maps.Keys(s.manifest.Subagents))
		}
		if len(slugs) == 0 {
			_, _ = fmt.Fprintln(env.Stdout, "no subagents installed")
			continue
		}
		ok = eachSubagent(ctx, env, slugs, func(slug string) (bool, error) { return s.updateOne(ctx, slug, yes) }) && ok
		if ctx.Err() != nil {
			break
		}
	}
	return exitCode(ok), nil
}

// updateOne brings one installed subagent of ours to the registry's current version, rendered for
// its recorded MCP server.
func (s *subagentScope) updateOne(ctx context.Context, slug string, yes bool) (bool, error) {
	stderr := s.env.Stderr
	if _, ok := s.manifest.Subagents[slug]; !ok {
		if s.passOver {
			_, _ = fmt.Fprintf(stderr, "warning: %s: skipped for %s: it is not installed there\n", safe(slug), s.target.Name)
			return true, nil
		}
		_, _ = fmt.Fprintf(stderr, "error: %s is not installed\n", safe(slug))
		return false, nil
	}
	a, err := s.get(ctx, slug)
	switch {
	case err != nil:
		return false, err
	case a == nil:
		_, _ = fmt.Fprintf(stderr, "error: %s is no longer in the registry\n", safe(slug))
		return false, nil
	case a.Status == "archived":
		_, _ = fmt.Fprintf(stderr, "error: %s is archived in the registry\n", safe(slug))
		return false, nil
	case noPublished(s.env, a):
		return false, nil
	}
	path := s.path(slug)
	state, entry, err := subagent.Inspect(s.dir, slug, s.target.Ext, s.server, s.manifest)
	if err != nil {
		return false, err
	}
	switch state {
	case subagent.Absent:
		_, _ = fmt.Fprintf(stderr, "error: %s is missing; reinstall with install\n", safe(path))
		return false, nil
	case subagent.Foreign:
		_, _ = fmt.Fprintf(stderr, "conflict: %s was not installed by skills-registry or was modified; reinstall with install --force\n", safe(path))
		return false, nil
	}
	if entry.Version == *a.Current.Number {
		_, _ = fmt.Fprintf(s.env.Stdout, "%s is up to date (v%d)\n", safe(slug), entry.Version)
		return true, nil
	}
	view, err := subagent.ViewFrom(a)
	if err != nil {
		return false, err
	}
	// Before the question about changed tools, which --yes could not answer.
	if refused, err := s.refused(slug, view); refused {
		return err == nil, err
	}
	return s.applyUpdate(ctx, slug, entry, view, yes, entry.MCPServer)
}
