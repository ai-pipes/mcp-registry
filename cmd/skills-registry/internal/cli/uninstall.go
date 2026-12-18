package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/install"
)

var uninstallOpts = []opt{
	{name: "global", short: 'g', kind: boolOpt},
	{name: "agent", short: 'a', kind: multiOpt},
	{name: "dir", kind: stringOpt},
}

// installed is one path of a skill that is present, and whether skills-registry put it there.
type installed struct {
	path string
	ours bool
}

// uninstallCmd is `uninstall <slug>... [-g] [-a <agent>]... [--dir <path>]`: removes the agents'
// links (or copies) and the canonical copy, but only what skills-registry installed: a symlink
// to the canonical copy, or a directory with our marker and exactly the marked files. Without -a
// every known agent is checked. Exit 1 when something was skipped.
func uninstallCmd(_ context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, uninstallOpts, 1, -1)
	if err != nil {
		return 0, err
	}
	for _, s := range p.positionals {
		if err := checkSlug(s); err != nil {
			return 0, err
		}
	}
	home, err := env.homeDir()
	if err != nil {
		return 0, err
	}
	cwd, err := env.workDir()
	if err != nil {
		return 0, err
	}
	agents := install.Agents
	if ids, ok := p.multi["agent"]; ok {
		if agents, err = install.SelectAgents(ids, home); err != nil {
			return 0, err
		}
	}
	skipped := false
	for _, slug := range p.positionals {
		plan := install.PlanInstall(slug, agents, p.bools["global"], installDir(p), cwd, home)
		found, err := findInstalled(plan, slug)
		if err != nil {
			return 0, err
		}
		if len(found) == 0 {
			_, _ = fmt.Fprintf(env.Stdout, "%s is not installed\n", slug)
			continue
		}
		for _, e := range found {
			if e.ours {
				// A symlink is removed as a link: what it points to is never touched.
				if err := os.RemoveAll(e.path); err != nil {
					return 0, err
				}
			}
		}
		for _, e := range found {
			if e.ours {
				_, _ = fmt.Fprintf(env.Stdout, "removed %s\n", e.path)
			} else {
				_, _ = fmt.Fprintf(env.Stderr, "skipped %s: not installed by skills-registry\n", e.path)
				skipped = true
			}
		}
	}
	if skipped {
		return 1, nil
	}
	return 0, nil
}

// findInstalled is what is present of slug's plan: the links first, then the canonical copy.
func findInstalled(plan install.Plan, slug string) ([]installed, error) {
	var found []installed
	for _, l := range plan.Links {
		if install.SharesDir(l.Path, plan.Canonical) {
			continue // the canonical copy itself, removed below
		}
		s, err := install.InspectLink(l.Path, plan.Canonical, slug, "")
		if err != nil {
			return nil, err
		}
		if s != install.LinkAbsent {
			found = append(found, installed{l.Path, s != install.LinkForeign})
		}
	}
	s, _, err := install.InspectDir(plan.Canonical, slug, "")
	if err != nil {
		return nil, err
	}
	if s != install.Absent {
		found = append(found, installed{plan.Canonical, s == install.Ours})
	}
	return found, nil
}
