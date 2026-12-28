package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/subagent"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var subagentListOpts = []opt{
	{name: "global", short: 'g', kind: boolOpt},
	{name: "agent", short: 'a', kind: multiOpt},
	{name: "folder", kind: stringOpt},
	{name: "installed", kind: boolOpt},
}

// subagentListCmd is `subagent list [--folder <slug>]`: the active subagents,
// <slug>\tv<version>\t<folder>\t<description> ("-" while nothing is published, C12). With
// `--installed [-g] [-a <agent>]` (one agent, Claude Code by default): <slug>\tv<installed>\t<latest>\t<state> for what is installed here, the state
// ok, modified (the file is not ours), deleted (no file), archived or missing (gone from the
// registry); latest is "-" when the registry has no published version of it, "↑" marks a newer one.
func subagentListCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, subagentListOpts, 0, 0)
	if err != nil {
		return 0, err
	}
	folder, byFolder := p.strings["folder"]
	ids := p.multi["agent"]
	if len(ids) > 0 && !p.bools["installed"] {
		return 0, usage.Errorf("-a needs --installed")
	}
	if !p.bools["installed"] {
		c, err := requireConnection(env)
		if err != nil {
			return 0, err
		}
		list, err := env.client(c).List(ctx, registry.KindSubagent, registry.ListQuery{Folder: folder})
		if err != nil {
			return 0, err
		}
		printSummaries(env, list)
		return 0, nil
	}
	if byFolder {
		return 0, usage.Errorf("--folder cannot be combined with --installed")
	}
	targets, err := selectSubagentTargets(ids, "", false)
	if err != nil {
		return 0, err
	}
	if len(targets) > 1 {
		return 0, usage.Errorf("list --installed takes one agent")
	}
	scopes, err := openSubagentScopes(env, p.bools["global"], ids, targets)
	if err != nil {
		return 0, err
	}
	s := scopes[0]
	list, err := s.client.List(ctx, registry.KindSubagent, registry.ListQuery{Status: "all"})
	if err != nil {
		return 0, err
	}
	latest := make(map[string]registry.Summary, len(list))
	for _, a := range list {
		latest[a.Slug] = a
	}
	for _, slug := range slices.Sorted(maps.Keys(s.manifest.Subagents)) {
		entry := s.manifest.Subagents[slug]
		file, _, err := subagent.Inspect(s.dir, slug, s.target.Ext, s.server, s.manifest)
		if err != nil {
			return 0, err
		}
		a, known := latest[slug]
		state := "ok"
		switch {
		case !known:
			state = "missing"
		case a.Status == "archived":
			state = "archived"
		case file == subagent.Foreign:
			state = "modified"
		case file == subagent.Absent:
			state = "deleted"
		}
		newest := "-"
		if known && a.Version != nil {
			newest = "v" + strconv.Itoa(*a.Version)
			if *a.Version > entry.Version {
				newest += " ↑"
			}
		}
		_, _ = fmt.Fprintf(env.Stdout, "%s\tv%d\t%s\t%s\n", safe(slug), entry.Version, newest, state)
	}
	return 0, nil
}
