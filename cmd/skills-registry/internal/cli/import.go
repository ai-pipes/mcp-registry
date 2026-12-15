package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/github"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var importOpts = []opt{
	{name: "skill", kind: multiOpt},
	{name: "folder", kind: stringOpt},
	{name: "ref", kind: stringOpt},
	{name: "dry-run", kind: boolOpt},
}

// defaultFolder is where the registry puts an artifact created without a folder.
const defaultFolder = "general"

// githubOf is the GitHub API client of GITHUB_API_URL (default https://api.github.com) and the
// optional GITHUB_TOKEN.
func githubOf(env *Env) *github.Client {
	apiURL := env.Getenv("GITHUB_API_URL")
	if apiURL == "" {
		apiURL = "https://api.github.com"
	}
	return github.NewClient(apiURL, env.Getenv("GITHUB_TOKEN"), "skills-registry/"+env.Version, env.HTTP).WithTempDir(env.TempDir)
}

// reportSkipped prints the skill's skipped members (non-regular, or a path the registry would
// change) on stderr.
func reportSkipped(env *Env, s *github.Skill) {
	for _, p := range s.Skipped {
		_, _ = fmt.Fprintf(env.Stderr, "skipped (not a regular file or path the registry would change): %s\n", safe(p))
	}
}

// isPublished reports a version the registry published at once (not pending review).
func isPublished(v registry.Version) bool { return v.State == "published" && v.Number != nil }

type importer struct {
	env    *Env
	client *registry.Client
	folder registry.Folder
	sent   string // the folder field: "" without --folder
	dryRun bool
}

// checkFolder finds the target folder (general without --folder) and refuses one that is missing,
// archived or closed to the caller, before anything is downloaded.
func checkFolder(ctx context.Context, client *registry.Client, slug string) (registry.Folder, error) {
	folders, err := client.ListFolders(ctx, "all")
	if err != nil {
		return registry.Folder{}, err
	}
	i := slices.IndexFunc(folders, func(f registry.Folder) bool { return f.Slug == slug })
	switch {
	case i < 0:
		return registry.Folder{}, fmt.Errorf(`folder "%s" not found`, slug)
	case folders[i].Status == "archived":
		return registry.Folder{}, fmt.Errorf(`folder "%s" is archived`, slug)
	case !folders[i].CanPublish:
		return registry.Folder{}, fmt.Errorf(`you cannot publish into folder "%s"`, slug)
	}
	return folders[i], nil
}

// importOne creates one skill; created is false for a conflict (the skill exists).
func (im *importer) importOne(ctx context.Context, s *github.Skill) (created bool, err error) {
	env := im.env
	reportSkipped(env, s)
	slug := s.Name
	existing, err := im.client.Get(ctx, registry.KindSkill, slug)
	if err != nil {
		return false, err
	}
	if existing != nil {
		_, _ = fmt.Fprintf(env.Stderr, "conflict: skill \"%s\" already exists\n", safe(slug))
		return false, nil
	}
	label := sourceLabel(s.Repo, s.Path, s.Commit)
	where := "in folder " + safe(im.folder.Slug)
	if im.dryRun {
		_, _ = fmt.Fprintf(env.Stdout, "would create %s %s from %s\n", safe(slug), where, safe(label))
		if im.folder.Review == "required" {
			_, _ = fmt.Fprintf(env.Stdout, "  (folder %s requires review: a reviewer must approve the version)\n", safe(im.folder.Slug))
		}
		for _, p := range slices.Sorted(maps.Keys(s.Files)) {
			_, _ = fmt.Fprintf(env.Stdout, "  %s\t%d\n", safe(p), len(s.Files[p]))
		}
		return true, nil
	}
	res, err := im.client.Create(ctx, registry.KindSkill, registry.CreateInput{
		Slug:    slug,
		Folder:  im.sent,
		Message: "import from " + label,
		Source:  &registry.SourceInput{Host: "github.com", Repo: s.Repo, Path: s.Path, Ref: s.Ref, Commit: s.Commit},
		Files:   s.Files,
	})
	if err != nil {
		return false, err
	}
	if isPublished(res.Version) {
		_, _ = fmt.Fprintf(env.Stdout, "created %s v%d %s from %s (%d files)\n", safe(slug), *res.Version.Number, where, safe(label), len(s.Files))
	} else {
		_, _ = fmt.Fprintf(env.Stdout, "submitted %s for review %s from %s (%d files)\n", safe(slug), where, safe(label), len(s.Files))
	}
	printChecks(env, slug, res.Checks)
	return true, nil
}

// importCmd is `import <source> [--skill <name>]... [--folder <slug>] [--ref <ref>] [--dry-run]`:
// new skills from a GitHub commit, in an existing folder (general by default).
func importCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, importOpts, 1, 1)
	if err != nil {
		return 0, err
	}
	var ref *string
	if r, ok := p.strings["ref"]; ok {
		ref = &r
	}
	target, err := github.ParseSource(p.positionals[0], ref)
	if err != nil {
		return 0, err
	}
	names := p.multi["skill"]
	if target.Path == nil && len(names) == 0 {
		return 0, usage.Errorf("pass --skill <name> or a URL with the path to the skill")
	}
	if target.Path != nil && len(names) > 1 {
		return 0, usage.Errorf("a URL with a path names one skill; pass at most one --skill")
	}
	c, err := requireConnection(env)
	if err != nil {
		return 0, err
	}
	limits, err := github.LimitsFromEnv(env.Getenv)
	if err != nil {
		return 0, err
	}
	im := &importer{env: env, client: env.client(c), dryRun: p.bools["dry-run"]}
	slug, given := p.strings["folder"]
	if given {
		im.sent = slug // an empty --folder is not found below
	} else {
		slug = defaultFolder
	}
	if im.folder, err = checkFolder(ctx, im.client, slug); err != nil {
		return 0, err
	}
	gh := githubOf(env)
	if len(names) <= 1 {
		name := ""
		if len(names) == 1 {
			name = names[0]
		}
		s, err := github.FetchSkill(ctx, gh, target, name, limits)
		if err != nil {
			return 0, err
		}
		if created, err := im.importOne(ctx, &s); err != nil || !created {
			return 1, err
		}
		return 0, nil
	}
	// All skills from one commit and one download, one after another so the output stays in order.
	results, err := github.FetchSkills(ctx, gh, target, names, limits)
	if err != nil {
		return 0, err
	}
	var created, conflicts, failed int
	for _, r := range results {
		err := r.Err
		ok := false
		if err == nil {
			ok, err = im.importOne(ctx, r.Skill)
		}
		if ctx.Err() != nil {
			return 0, ctx.Err() // Ctrl-C: Run exits 130
		}
		var u *usage.Error
		switch {
		case errors.As(err, &u):
			return 0, err
		case err != nil:
			_, _ = fmt.Fprintf(env.Stderr, "error: %s\n", safe(err.Error()))
			loginHint(env, err)
			failed++
		case ok:
			created++
		default:
			conflicts++
		}
	}
	verb := "created"
	if im.dryRun {
		verb = "would create"
	}
	_, _ = fmt.Fprintf(env.Stdout, "%s %d, conflicts %d, failed %d\n", verb, created, conflicts, failed)
	if conflicts+failed > 0 {
		return 1, nil
	}
	return 0, nil
}
