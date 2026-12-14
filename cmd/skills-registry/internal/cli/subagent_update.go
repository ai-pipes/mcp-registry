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
	{name: "yes", kind: boolOpt},
}

// subagentUpdateCmd is `subagent update [<slug>...] [-g] [--yes]`: every installed subagent when
// no slug is given; exit 1 when any failed or was held back.
func subagentUpdateCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, subagentUpdateOpts, 0, -1)
	if err != nil {
		return 0, err
	}
	if err := checkSubagentSlugs(p.positionals); err != nil {
		return 0, err
	}
	s, err := openSubagentScope(env, p.bools["global"])
	if err != nil {
		return 0, err
	}
	targets := p.positionals
	if len(targets) == 0 {
		targets = slices.Sorted(maps.Keys(s.manifest.Subagents))
	}
	if len(targets) == 0 {
		_, _ = fmt.Fprintln(env.Stdout, "no subagents installed")
		return 0, nil
	}
	yes := p.bools["yes"]
	ok := eachSubagent(ctx, env, targets, func(slug string) (bool, error) { return s.updateOne(ctx, slug, yes) })
	return exitCode(ok), nil
}

// updateOne brings one installed subagent of ours to the registry's current version, rendered for
// its recorded MCP server.
func (s *subagentScope) updateOne(ctx context.Context, slug string, yes bool) (bool, error) {
	stderr := s.env.Stderr
	if _, ok := s.manifest.Subagents[slug]; !ok {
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
	state, entry, err := subagent.Inspect(s.dir, slug, s.server, s.manifest)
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
	return s.applyUpdate(ctx, slug, entry, view, yes, entry.MCPServer)
}
