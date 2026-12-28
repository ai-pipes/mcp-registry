package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/subagent"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var subagentUninstallOpts = []opt{
	{name: "global", short: 'g', kind: boolOpt},
	{name: "agent", short: 'a', kind: multiOpt},
	{name: "folder", kind: stringOpt},
}

// subagentUninstallCmd is `subagent uninstall <slug>... [--folder <slug>] [-g] [-a <agent>]...`:
// removes only what skills-registry installed, for each target; --folder adds the installed
// subagents the registry lists there (archived ones included).
func subagentUninstallCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, subagentUninstallOpts, 0, -1)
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
	home, err := env.homeDir()
	if err != nil {
		return 0, err
	}
	targets, err := selectSubagentTargets(p.multi["agent"], home, true)
	if err != nil {
		return 0, err
	}
	scopes, err := openSubagentScopes(env, p.bools["global"], p.multi["agent"], targets)
	if err != nil {
		return 0, err
	}
	var list []registry.Summary
	if byFolder {
		if list, err = scopes[0].client.List(ctx, registry.KindSubagent, registry.ListQuery{Folder: folder, Status: "all"}); err != nil {
			return 0, err
		}
	}
	ok := true
	for _, s := range scopes {
		slugs := slices.Clone(p.positionals)
		for _, a := range list {
			if _, ok := s.manifest.Subagents[a.Slug]; ok {
				slugs = append(slugs, a.Slug)
			}
		}
		ok = eachSubagent(ctx, env, unique(slugs), s.uninstallOne) && ok
		if ctx.Err() != nil {
			break
		}
	}
	return exitCode(ok), nil
}

// uninstallOne removes our install of slug and its record; false when the file there is not ours.
func (s *subagentScope) uninstallOne(slug string) (bool, error) {
	path := s.path(slug)
	state, _, err := subagent.Inspect(s.dir, slug, s.target.Ext, s.server, s.manifest)
	if err != nil {
		return false, err
	}
	switch state {
	case subagent.Foreign:
		if s.skipForeign(slug) {
			return true, nil
		}
		_, _ = fmt.Fprintf(s.env.Stderr, "skipped %s: not installed by skills-registry\n", safe(path))
		return false, nil
	case subagent.Absent:
		_, _ = fmt.Fprintf(s.env.Stdout, "%s is not installed\n", safe(slug))
	default:
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		_, _ = fmt.Fprintf(s.env.Stdout, "removed %s\n", safe(path))
	}
	if _, ok := s.manifest.Subagents[slug]; ok {
		delete(s.manifest.Subagents, slug)
		if err := subagent.WriteManifest(s.dir, s.manifest); err != nil {
			return false, err
		}
	}
	return true, nil
}
