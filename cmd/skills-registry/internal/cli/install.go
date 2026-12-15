package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/install"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var installOpts = []opt{
	{name: "global", short: 'g', kind: boolOpt},
	{name: "agent", short: 'a', kind: multiOpt},
	{name: "copy", kind: boolOpt},
	{name: "dir", kind: stringOpt},
	{name: "force", kind: boolOpt},
}

// downloads is the number of files downloaded at once.
const downloads = 8

// linkOrCopy is install.LinkOrCopy (replaced in tests).
var linkOrCopy = install.LinkOrCopy

var versionPattern = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// checkSlug refuses a slug that is not kebab-case (it becomes a directory name): a usage error.
func checkSlug(slug string) error {
	if !kit.IsSlug(slug) {
		return usage.Errorf("invalid skill slug \"%s\"", slug)
	}
	return nil
}

// installTarget is one <slug>[@<version>] argument; version 0 = the current one.
type installTarget struct {
	slug    string
	version int
}

func parseTarget(arg string) (installTarget, error) {
	at := strings.LastIndexByte(arg, '@')
	if at < 0 {
		return installTarget{slug: arg}, checkSlug(arg)
	}
	v := arg[at+1:]
	if !versionPattern.MatchString(v) {
		return installTarget{}, usage.Errorf("invalid version in \"%s\"", arg)
	}
	n, _ := strconv.Atoi(v) // nine digits at most
	return installTarget{slug: arg[:at], version: n}, checkSlug(arg[:at])
}

// installDir resolves --dir: "" when it was not given; an empty value is the working directory.
func installDir(p parsed) string {
	dir, ok := p.strings["dir"]
	if ok && dir == "" {
		return "."
	}
	return dir
}

// skillInstaller installs skills from one registry into one set of places.
type skillInstaller struct {
	env       *Env
	client    *registry.Client
	server    string // the connection URL without trailing slashes, recorded in markers (C8)
	agents    []install.Agent
	cwd, home string
	global    bool
	copy      bool
	force     bool
	dir       string
}

// installCmd is `install <slug>[@<version>]... [-g] [-a <agent>]... [--copy] [--dir <path>]
// [--force]`: each skill one after another; exit 1 when any of them failed.
func installCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, installOpts, 1, -1)
	if err != nil {
		return 0, err
	}
	targets := make([]installTarget, len(p.positionals))
	for i, a := range p.positionals {
		if targets[i], err = parseTarget(a); err != nil {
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
	agents, err := install.SelectAgents(p.multi["agent"], home)
	if err != nil {
		return 0, err
	}
	c, err := requireConnection(env)
	if err != nil {
		return 0, err
	}
	in := &skillInstaller{
		env: env, client: env.client(c), server: strings.TrimRight(c.URL, "/"), agents: agents,
		cwd: cwd, home: home, global: p.bools["global"], copy: p.bools["copy"], force: p.bools["force"], dir: installDir(p),
	}
	failed := false
	for _, t := range targets {
		ok, err := in.installOne(ctx, t)
		if ctx.Err() != nil {
			break // Ctrl-C: Run exits 130, no error for this or the remaining skills
		}
		if err != nil {
			reportFor(env, t.slug, err)
		}
		failed = failed || !ok || err != nil
	}
	if failed {
		return 1, nil
	}
	return 0, nil
}

// reportFor prints one skill's error, made terminal-safe, with the login hint on a registry 401.
func reportFor(env *Env, slug string, err error) {
	_, _ = fmt.Fprintf(env.Stderr, "error: %s: %s\n", slug, safe(err.Error()))
	loginHint(env, err)
}

// loginHint prints, for a registry 401, the hint to log in again to that server.
func loginHint(env *Env, err error) {
	var re *registry.Error
	if errors.As(err, &re) && re.Status == http.StatusUnauthorized {
		_, _ = fmt.Fprintf(env.Stderr, "hint: run skills-registry login %s again with a token from this server\n", safe(re.URL))
	}
}

// version is the version to install: the current one of an active skill, or the pinned one (of
// an archived skill too, with a warning); nil (the refusal printed) when there is none.
func (in *skillInstaller) version(ctx context.Context, t installTarget) (*registry.Version, int, error) {
	stderr := in.env.Stderr
	if t.version > 0 {
		v, err := in.client.Version(ctx, registry.KindSkill, t.slug, t.version)
		if err != nil || v == nil {
			if err == nil {
				_, _ = fmt.Fprintf(stderr, "error: %s v%d not found\n", t.slug, t.version)
			}
			return nil, 0, err
		}
		if v.Number == nil {
			_, _ = fmt.Fprintf(stderr, "error: skill %s has no published version\n", t.slug)
			return nil, 0, nil
		}
		// A pin stays reproducible: archiving hides a skill, it deletes no version.
		view, err := in.client.Get(ctx, registry.KindSkill, t.slug)
		if err != nil {
			return nil, 0, err
		}
		if view != nil && view.Status == "archived" {
			_, _ = fmt.Fprintf(stderr, "warning: %s is archived\n", t.slug)
		}
		return v, t.version, nil
	}
	view, err := in.client.Get(ctx, registry.KindSkill, t.slug)
	switch {
	case err != nil:
		return nil, 0, err
	case view == nil:
		_, _ = fmt.Fprintf(stderr, "error: skill %s not found\n", t.slug)
	case view.Status == "archived":
		_, _ = fmt.Fprintf(stderr, "error: skill %s is archived\n", t.slug)
	case view.Current == nil || view.Current.Number == nil:
		_, _ = fmt.Fprintf(stderr, "error: skill %s has no published version\n", t.slug)
	default:
		return view.Current, *view.Current.Number, nil
	}
	return nil, 0, nil
}

// conflict reports paths that are not an intact install of ours.
func conflict(env *Env, paths ...string) {
	for _, p := range paths {
		_, _ = fmt.Fprintf(env.Stderr, "conflict: %s was not installed by skills-registry or was modified; use --force\n", p)
	}
}

// installOne installs one skill: false (with the reason printed) for a refusal or a conflict.
func (in *skillInstaller) installOne(ctx context.Context, t installTarget) (bool, error) {
	env := in.env
	plan := install.PlanInstall(t.slug, in.agents, in.global, in.dir, in.cwd, in.home)
	v, number, err := in.version(ctx, t)
	if err != nil || v == nil {
		return false, err
	}
	manifest := v.Manifest()
	paths := slices.Sorted(maps.Keys(manifest))
	for _, p := range paths {
		if err := install.CheckPath(p); err != nil {
			return false, err
		}
	}

	state, marker, err := install.InspectDir(plan.Canonical, t.slug, in.server)
	if err != nil {
		return false, err
	}
	links := make([]install.LinkState, len(plan.Links))
	for i, l := range plan.Links {
		if install.SharesDir(l.Path, plan.Canonical) {
			continue // the canonical copy itself, seen through the agent's symlinked directory
		}
		if links[i], err = install.InspectLink(l.Path, plan.Canonical, t.slug, in.server); err != nil {
			return false, err
		}
	}
	if !in.force {
		var clashes []string
		if state == install.Foreign {
			clashes = append(clashes, plan.Canonical)
		}
		for i, l := range plan.Links {
			if links[i] == install.LinkForeign {
				clashes = append(clashes, l.Path)
			}
		}
		if len(clashes) > 0 {
			conflict(env, clashes...)
			return false, nil
		}
	}

	current := state == install.Ours && marker.Version == number
	if current {
		_, _ = fmt.Fprintf(env.Stdout, "%s v%d is already installed\n", t.slug, number)
	} else {
		files, err := in.download(ctx, t.slug, number, paths, manifest)
		if err != nil {
			return false, err
		}
		// Looked at again: an edit made while the files downloaded is not overwritten either.
		if again, _, err := install.InspectDir(plan.Canonical, t.slug, in.server); err != nil {
			return false, err
		} else if again == install.Foreign && !in.force {
			conflict(env, plan.Canonical)
			return false, nil
		}
		// Every file matched its manifest hash, so the manifest is the marker's list as is.
		m := install.Marker{Server: in.server, Slug: t.slug, Version: number, Files: manifest}
		var left *install.LeftoverError
		if err := install.WriteSkillDir(plan.Canonical, files, m); errors.As(err, &left) {
			_, _ = fmt.Fprintf(env.Stderr, "warning: %s\n", left.Error())
		} else if err != nil {
			return false, err
		}
		_, _ = fmt.Fprintf(env.Stdout, "installed %s v%d → %s\n", t.slug, number, plan.Canonical)
	}

	for i, l := range plan.Links {
		if install.SharesDir(l.Path, plan.Canonical) {
			_, _ = fmt.Fprintf(env.Stdout, "  shared %s: %s\n", l.Agent, l.Path)
			continue
		}
		switch {
		case links[i] == install.LinkSymlink && !in.copy:
			continue
		case links[i] == install.LinkCopy && in.copy && current:
			continue
		case links[i] != install.LinkAbsent:
			// A symlink is removed as a link: what it points to is never touched.
			if err := os.RemoveAll(l.Path); err != nil {
				return false, err
			}
		}
		made, err := linkOrCopy(plan.Canonical, l.Path, in.copy)
		if err != nil {
			return false, err
		}
		verb := "linked"
		if made == "copy" {
			verb = "copied"
			if !in.copy {
				_, _ = fmt.Fprintf(env.Stderr, "warning: cannot create a symlink at %s; copied instead\n", l.Path)
			}
		}
		_, _ = fmt.Fprintf(env.Stdout, "  %s %s: %s\n", verb, l.Agent, l.Path)
	}
	if !current {
		warnChecks(ctx, env, in.client, registry.KindSkill, t.slug, number)
	}
	return true, nil
}

// download fetches the version's files, at most downloads at once, each checked against its
// manifest sha256 before it is kept; the first failure stops the rest.
func (in *skillInstaller) download(ctx context.Context, slug string, version int, paths []string, manifest map[string]string) (map[string][]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu       sync.Mutex
		files    = make(map[string][]byte, len(paths))
		firstErr error
		wg       sync.WaitGroup
	)
	queue := make(chan string)
	for range min(downloads, len(paths)) {
		wg.Go(func() {
			for p := range queue {
				b, err := in.client.File(ctx, registry.KindSkill, slug, p, version)
				if err == nil && kit.SHA256Hex(b) != manifest[p] {
					err = fmt.Errorf("checksum mismatch for \"%s\"", p)
				}
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = err
					cancel()
				}
				if err == nil {
					files[p] = b
				}
				mu.Unlock()
			}
		})
	}
feed:
	for _, p := range paths {
		select {
		case queue <- p:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return files, nil
}
