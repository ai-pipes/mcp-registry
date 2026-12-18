package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/github"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
)

var updateOpts = []opt{{name: "dry-run", kind: boolOpt}}

// checkSource refuses an explicit <source> that does not name the skill's source: the same
// repository, and the same path and ref when it gives them.
func checkSource(src *registry.Source, raw string) error {
	t, err := github.ParseSource(raw, nil)
	if err != nil {
		return err
	}
	same := t.Repo == src.Repo &&
		(t.Path == nil || *t.Path == src.Path) &&
		(t.Ref == nil || (src.Ref != nil && *t.Ref == *src.Ref))
	if !same {
		return fmt.Errorf("source mismatch: skill comes from %s, not %s", sourceName(src.Repo, src.Path), raw)
	}
	return nil
}

// skillUpdate is one run of update: the skill as the registry has it and its current number
// (0 while nothing is published).
type skillUpdate struct {
	env     *Env
	client  *registry.Client
	view    *registry.Artifact
	current int
}

// syncedView is the version last taken from upstream: the current one when the numbers match,
// else that version when it is at least 1 (nil when the registry has no such version).
func (u *skillUpdate) syncedView(ctx context.Context) (*registry.Version, error) {
	synced := u.view.Source.SyncedVersion
	switch {
	case u.view.Current != nil && synced == u.current:
		return u.view.Current, nil
	case synced >= 1 && synced != u.current:
		return u.client.Version(ctx, registry.KindSkill, u.view.Slug, synced)
	}
	return nil, nil
}

// warnLocalChanges warns on stderr when the current content differs from the synced version's:
// the versions made in the registry since then will be overwritten.
func (u *skillUpdate) warnLocalChanges(ctx context.Context, synced *registry.Version, current map[string]string, label string) error {
	base := map[string]string{}
	if synced != nil {
		base = synced.Manifest()
	}
	if sameManifest(base, current) {
		return nil
	}
	history, err := u.client.History(ctx, registry.KindSkill, u.view.Slug)
	if err != nil {
		return err
	}
	since := u.view.Source.SyncedVersion
	history = slices.DeleteFunc(history, func(v registry.Version) bool {
		return v.Number == nil || *v.Number <= since || *v.Number > u.current
	})
	slices.SortFunc(history, func(a, b registry.Version) int { return *a.Number - *b.Number })
	later := make([]string, len(history))
	for i, v := range history {
		author := "unknown"
		if v.AuthorName != nil {
			author = *v.AuthorName
		}
		later[i] = fmt.Sprintf("v%d (%s)", *v.Number, safe(author))
	}
	added, modified, removed := diffManifests(base, current)
	changed := slices.Sorted(slices.Values(slices.Concat(added, modified, removed)))
	for i, p := range changed {
		changed[i] = safe(p)
	}
	slug := safe(u.view.Slug)
	_, _ = fmt.Fprintf(u.env.Stderr, "warning: %s has changes made in the registry since v%d: %s\n", slug, since, strings.Join(later, ", "))
	_, _ = fmt.Fprintf(u.env.Stderr, "  they will be overwritten by %s\n", safe(label))
	_, _ = fmt.Fprintf(u.env.Stderr, "  changed files: %s\n", strings.Join(changed, ", "))
	_, _ = fmt.Fprintf(u.env.Stderr, "  to restore: roll back to v%d in the UI\n", u.current)
	return nil
}

// noteReview prints, as import's dry run does, that the skill's folder requires review: the real
// run would make a pending version.
func (u *skillUpdate) noteReview(ctx context.Context) error {
	folders, err := u.client.ListFolders(ctx, "all")
	if err != nil {
		return err
	}
	slug := u.view.Folder.Slug
	if i := slices.IndexFunc(folders, func(f registry.Folder) bool { return f.Slug == slug }); i >= 0 && folders[i].Review == "required" {
		_, _ = fmt.Fprintf(u.env.Stdout, "  (folder %s requires review: a reviewer must approve the version)\n", safe(slug))
	}
	return nil
}

// updateCmd is `update <slug> [<source>] [--dry-run]`: a new version from the skill's upstream
// commit. Checked in order (C13): the synced version already holds the commit ("up to date"), a
// pending version already holds it ("waiting for review"), then the commit is downloaded and
// compared.
func updateCmd(ctx context.Context, args []string, env *Env) (int, error) {
	p, err := parseArgs(args, updateOpts, 1, 2)
	if err != nil {
		return 0, err
	}
	slug := p.positionals[0]
	c, err := requireConnection(env)
	if err != nil {
		return 0, err
	}
	client := env.client(c)
	view, err := client.Get(ctx, registry.KindSkill, slug)
	if err != nil {
		return 0, err
	}
	switch {
	case view == nil:
		return 0, fmt.Errorf(`skill "%s" not found`, slug)
	case view.Source == nil:
		return 0, fmt.Errorf(`skill "%s" was not imported; nothing to update from`, slug)
	case view.Status == "archived":
		return 0, fmt.Errorf(`skill "%s" is archived`, slug)
	}
	src := view.Source
	if !github.CheckRecorded(src.Repo, src.Ref) {
		return 0, fmt.Errorf("invalid source recorded for %s", slug)
	}
	if len(p.positionals) == 2 {
		if err := checkSource(src, p.positionals[1]); err != nil {
			return 0, err
		}
	}
	limits, err := github.LimitsFromEnv(env.Getenv)
	if err != nil {
		return 0, err
	}
	u := &skillUpdate{env: env, client: client, view: view}
	if view.Current != nil && view.Current.Number != nil {
		u.current = *view.Current.Number
	}

	gh := githubOf(env)
	commit, err := gh.ResolveCommit(ctx, src.Repo, src.Ref)
	if err != nil {
		return 0, err
	}
	synced, err := u.syncedView(ctx)
	if err != nil {
		return 0, err
	}
	label := sourceLabel(src.Repo, src.Path, commit)
	if synced != nil && synced.SourceCommit != nil && *synced.SourceCommit == commit {
		_, _ = fmt.Fprintf(env.Stdout, "%s is up to date (%s)\n", safe(slug), safe(label))
		if u.current != src.SyncedVersion {
			_, _ = fmt.Fprintf(env.Stdout, "  registry changes since v%d are kept (v%d)\n", src.SyncedVersion, u.current)
		}
		return 0, nil
	}
	if pending := view.Pending; pending != nil && pending.SourceCommit != nil && *pending.SourceCommit == commit {
		_, _ = fmt.Fprintf(env.Stdout, "%s: update from %s is waiting for review\n", safe(slug), safe(label))
		return 0, nil
	}

	// The resolved commit, so that the checks above and the download read the same tree.
	path := src.Path
	upstream, err := github.FetchSkill(ctx, gh, github.Target{Repo: src.Repo, Ref: &commit, Path: &path}, "", limits)
	if err != nil {
		return 0, err
	}
	reportSkipped(env, &upstream)
	if upstream.Name != slug {
		return 0, fmt.Errorf(`upstream renamed the skill to "%s"; update is not supported`, upstream.Name)
	}
	label = sourceLabel(src.Repo, src.Path, upstream.Commit)
	current := map[string]string{}
	if view.Current != nil {
		current = view.Current.Manifest()
	}
	next := hashFiles(upstream.Files)
	if sameManifest(current, next) {
		_, _ = fmt.Fprintf(env.Stdout, "%s is up to date (v%d, %s)\n", safe(slug), u.current, safe(label))
		return 0, nil
	}
	if err := u.warnLocalChanges(ctx, synced, current, label); err != nil {
		return 0, err
	}

	added, modified, removed := diffManifests(current, next)
	var changes []string
	for _, l := range []struct {
		mark  string
		paths []string
	}{{"+", added}, {"~", modified}, {"-", removed}} {
		for _, p := range l.paths {
			changes = append(changes, "  "+l.mark+" "+safe(p))
		}
	}
	printChanges := func() {
		for _, line := range changes {
			_, _ = fmt.Fprintln(env.Stdout, line)
		}
	}
	if p.bools["dry-run"] {
		_, _ = fmt.Fprintf(env.Stdout, "would update %s v%d → v%d from %s\n", safe(slug), u.current, u.current+1, safe(label))
		if err := u.noteReview(ctx); err != nil {
			return 0, err
		}
		printChanges()
		return 0, nil
	}
	res, err := client.Publish(ctx, registry.KindSkill, slug, registry.PublishInput{
		BaseVersion:  u.current,
		Message:      "update from " + label,
		SourceCommit: upstream.Commit,
		Files:        upstream.Files,
	})
	var re *registry.Error
	if errors.As(err, &re) && re.Code == "version_conflict" {
		return 0, fmt.Errorf(`skill "%s" changed while updating; run update again`, slug)
	}
	if err != nil {
		return 0, err
	}
	if isPublished(res.Version) {
		_, _ = fmt.Fprintf(env.Stdout, "updated %s v%d → v%d from %s\n", safe(slug), u.current, *res.Version.Number, safe(label))
	} else {
		_, _ = fmt.Fprintf(env.Stdout, "submitted %s v%d → pending review from %s\n", safe(slug), u.current, safe(label))
	}
	printChanges()
	printChecks(env, slug, res.Checks)
	return 0, nil
}
