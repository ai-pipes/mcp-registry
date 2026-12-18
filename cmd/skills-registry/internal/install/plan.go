package install

import (
	"path/filepath"
	"slices"
)

// Link is one agent's path to a skill: a symlink to the canonical copy, or a copy of it.
type Link struct{ Agent, Path string }

// Plan is where a skill goes: the canonical copy and the agents' links to it.
type Plan struct {
	Canonical string
	Links     []Link
}

// PlanInstall places slug (a checked slug). With dir ("" = none) only <dir>/<slug>, dir relative
// to cwd unless absolute. Otherwise the canonical copy is .agents/skills/<slug> under cwd (home
// when global), plus one link per agent whose skills directory differs from the canonical one
// (agents sharing a directory share the link).
func PlanInstall(slug string, agents []Agent, global bool, dir, cwd, home string) Plan {
	if dir != "" {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		return Plan{Canonical: filepath.Join(dir, slug)}
	}
	base := cwd
	if global {
		base = home
	}
	canonical := filepath.Join(base, ".agents", "skills", slug)
	var links []Link
	for _, a := range agents {
		rel := a.Project
		if global {
			rel = a.Global
		}
		p := filepath.Join(base, filepath.FromSlash(rel), slug)
		if p != canonical && !slices.ContainsFunc(links, func(l Link) bool { return l.Path == p }) {
			links = append(links, Link{Agent: a.ID, Path: p})
		}
	}
	return Plan{Canonical: canonical, Links: links}
}
