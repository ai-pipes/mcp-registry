package app

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// import-skills-registry copies a skills-registry database (read through tsSource, never written)
// into the artifacts module: folders by slug, then skills, then subagents, each artifact in one
// transaction of the module's import use cases. A re-run compares what exists and writes nothing
// for it, so it doubles as the verification.

const importUsage = `  import-skills-registry <source-database-url> [--dry-run] [--map-author <login>=<sub> ...]
      Import the folders, skills and subagents of a skills-registry database, every version
      with its author, message and time. The source is only read. What exists is compared,
      not written again. --dry-run writes nothing. Exit 1 when anything is refused or differs.
`

const msgMapAuthorShape = "--map-author must be <login>=<sub>"

// commands are the artifacts module's operator commands. import-skills-registry is not in
// usageOrder: an unlisted command follows by name.
func (w artifactsWiring) commands() []CLICommand {
	return []CLICommand{{Name: "import-skills-registry", Usage: importUsage, Guard: GuardWarn, Run: w.importSkillsRegistry}}
}

// importArgs is a parsed command line: the source URL, --dry-run and the --map-author pairs
// (lower-case login → sub).
type importArgs struct {
	url    string
	dryRun bool
	maps   map[string]string
}

func parseImportArgs(args []string) (importArgs, error) {
	p, err := argSpec{Bools: []string{"dry-run"}, Lists: []string{"map-author"}}.parse(args)
	if err != nil {
		return importArgs{}, err
	}
	if err := p.expectPositionals(1); err != nil {
		return importArgs{}, err
	}
	url := p.positionals[0]
	if strings.TrimSpace(url) == "" {
		return importArgs{}, UsageError(msgTSURLEmpty)
	}
	maps, err := parseAuthorMaps(p.lists["map-author"])
	if err != nil {
		return importArgs{}, err
	}
	return importArgs{url: url, dryRun: p.flags["dry-run"], maps: maps}, nil
}

// parseAuthorMaps reads `<login>=<sub>` values (the login is case-insensitive and given once, the
// sub is everything after the first '='); nil for none.
func parseAuthorMaps(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	maps := make(map[string]string, len(values))
	for _, v := range values {
		login, sub, ok := strings.Cut(v, "=")
		if !ok || login == "" || sub == "" {
			return nil, UsageError(msgMapAuthorShape)
		}
		key := strings.ToLower(login)
		if _, given := maps[key]; given {
			return nil, UsageError("--map-author: " + key + " is given twice")
		}
		maps[key] = sub
	}
	return maps, nil
}

// matcherIssuer is the issuer the author matcher compares the source's SSO links with: the
// configured OIDC issuer, or "" (no matching by the SSO link) without OIDC or when people here
// are stored under another claim than sub (skills-registry stored the sub claim).
func matcherIssuer(cfg config.Config) string {
	if cfg.OIDC == nil || (cfg.OIDCSubjectClaim != "" && cfg.OIDCSubjectClaim != "sub") {
		return ""
	}
	return cfg.OIDC.Issuer
}

// authorMatcher answers who wrote a source version, decided once for every source user.
type authorMatcher struct {
	users   map[string]tsUser
	matched map[string]string // source user id → user id here
}

// newAuthorMatcher matches each source user to a person here: by --map-author (maps: lower-case
// login → sub; an unknown login or sub is an error before anything is written), else by the stored
// SSO link when its issuer is issuer (a trailing slash aside), else not at all. people answers the
// person's user id for a sub.
func newAuthorMatcher(ctx context.Context, users map[string]tsUser, maps map[string]string, issuer string,
	people func(ctx context.Context, sub string) (string, bool, error),
) (authorMatcher, error) {
	m := authorMatcher{users: users, matched: map[string]string{}}
	byLogin := make(map[string]string, len(users))
	for id, u := range users {
		byLogin[strings.ToLower(u.Login)] = id
	}
	logins := make([]string, 0, len(maps))
	for login := range maps {
		logins = append(logins, login)
	}
	slices.Sort(logins)
	for _, login := range logins {
		id, ok := byLogin[login]
		if !ok {
			return authorMatcher{}, CommandError("--map-author: skills-registry has no user " + login)
		}
		userID, found, err := people(ctx, maps[login])
		if err != nil {
			return authorMatcher{}, err
		}
		if !found {
			return authorMatcher{}, CommandError("--map-author: no person here has the sub " + maps[login])
		}
		m.matched[id] = userID
	}
	issuer = strings.TrimRight(issuer, "/")
	for id, u := range users {
		if _, mapped := m.matched[id]; mapped || issuer == "" || u.OIDCSub == nil || u.OIDCIss == nil ||
			strings.TrimRight(*u.OIDCIss, "/") != issuer {
			continue
		}
		userID, found, err := people(ctx, *u.OIDCSub)
		if err != nil {
			return authorMatcher{}, err
		}
		if found {
			m.matched[id] = userID
		}
	}
	return m, nil
}

// Author is the author of a version written by the source user tsUserID: the matched user id here
// ("" for none) and the source's name for the author, always set (its login, or
// skills-registry:<id> for an id with no source user).
func (m authorMatcher) Author(tsUserID string) (userID string, recorded *string) {
	name := "skills-registry:" + tsUserID
	if u, ok := m.users[tsUserID]; ok {
		name = u.Login
	}
	return m.matched[tsUserID], &name
}

// importTally makes the output lines and counts them for the summary.
type importTally struct {
	dryRun                                                 bool
	folders, skills, subagents, unchanged, differ, refused int
	matched                                                map[string]bool   // source user ids
	recorded                                               map[string]string // source user id → name
}

func (r *importTally) verb() string {
	if r.dryRun {
		return "would import"
	}
	return "imported"
}

// folderLine is the line of a folder import. sourceArchived is the source folder's status: a merge
// into a folder archived here says so unless the source folder is archived too. A stored folder
// whose fields differ names them (information only: not counted, the exit code is unchanged).
func (r *importTally) folderLine(slug string, res artifacts.FolderImportResult, sourceArchived bool) string {
	text := ""
	switch res.Outcome {
	case artifacts.FolderImported:
		r.folders++
		text = r.verb()
	case artifacts.FolderExists:
		text = "exists"
		if len(res.Differences) > 0 {
			text += " (differs: " + strings.Join(res.Differences, ", ") + ")"
		}
	case artifacts.FolderMerged:
		text = "merged into the existing folder"
		if res.Status == artifacts.FolderArchived && !sourceArchived {
			text += ", which is archived"
		}
	}
	return "folder " + slug + ": " + text
}

// artifactLine is the line of an artifact import. An import into a folder archived here says so
// unless the source folder is archived too.
func (r *importTally) artifactLine(kind artifacts.Kind, slug string, res artifacts.ImportResult, sourceFolderArchived bool) string {
	text := ""
	switch res.Outcome {
	case artifacts.ImportImported:
		if kind == artifacts.KindSkill {
			r.skills++
		} else {
			r.subagents++
		}
		text = fmt.Sprintf("%s (%d version(s))", r.verb(), res.Versions)
		if res.FolderArchived && !sourceFolderArchived {
			text += " into an archived folder"
		}
	case artifacts.ImportUnchanged:
		r.unchanged++
		text = "unchanged"
	case artifacts.ImportDiffers:
		r.differ++
		text = "differs: " + strings.Join(res.Differences, "; ")
	}
	return string(kind) + " " + slug + ": " + text
}

// refusedLine is the line of a refused folder or artifact (label is "folder <slug>" or
// "<kind> <slug>"); err is a refusal (see refusal).
func (r *importTally) refusedLine(label string, err error) string {
	r.refused++
	text, _ := refusal(err)
	return label + ": refused: " + text
}

// author counts the source user tsUserID as an author of an imported version.
func (r *importTally) author(tsUserID, userID string, recorded *string) {
	if r.matched == nil {
		r.matched, r.recorded = map[string]bool{}, map[string]string{}
	}
	if userID != "" {
		r.matched[tsUserID] = true
	} else if recorded != nil {
		r.recorded[tsUserID] = *recorded
	}
}

func (r *importTally) authorsLine() string {
	names := make([]string, 0, len(r.recorded))
	for _, n := range r.recorded {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	line := fmt.Sprintf("authors: %d matched, %d recorded by name", len(r.matched), len(names))
	if len(names) > 0 {
		line += ": " + strings.Join(names, ", ")
	}
	return line
}

func (r *importTally) summaryLine() string {
	return fmt.Sprintf("%s %d folder(s), %d skill(s), %d subagent(s); %d unchanged; %d differ; %d refused",
		r.verb(), r.folders, r.skills, r.subagents, r.unchanged, r.differ, r.refused)
}

// failures counts what makes the command exit 1: artifacts that differ and refused items.
func (r *importTally) failures() int { return r.differ + r.refused }

// refusal is the "<code>: <message>" of a domain error; anything else is not a refusal (a failed
// read or write ends the command).
func refusal(err error) (string, bool) {
	de, ok := kernel.AsDomainError(err)
	if !ok {
		return "", false
	}
	return de.Code + ": " + de.Message, true
}

// importedFolder is where a source folder's artifacts go here.
type importedFolder struct {
	id      string
	status  artifacts.FolderStatus
	pending bool // a dry run's folder import: not stored
}

// importRun is one run of the command.
type importRun struct {
	w       artifactsWiring
	cio     CLIIO
	src     *tsSource
	sources map[string]tsFolder // the source's folders by id
	matcher authorMatcher
	tally   *importTally
	dryRun  bool
	folders map[string]importedFolder // source folder id → here
}

// importSkillsRegistry is `import-skills-registry <url> [--dry-run] [--map-author <login>=<sub> ...]`.
func (w artifactsWiring) importSkillsRegistry(ctx context.Context, cio CLIIO, args []string) error {
	a, err := parseImportArgs(args)
	if err != nil {
		return err
	}
	src, err := openTSSource(ctx, a.url)
	if err != nil {
		return interrupted(ctx, err)
	}
	defer src.Close(context.WithoutCancel(ctx))
	snap, err := src.Snapshot(ctx)
	if err != nil {
		return interrupted(ctx, err)
	}
	people := func(ctx context.Context, sub string) (string, bool, error) {
		v, err := w.id.DirectoryPersonBySub(ctx, sub)
		if err != nil || v == nil {
			return "", false, err
		}
		return v.UserID, true, nil
	}
	matcher, err := newAuthorMatcher(ctx, snap.Users, a.maps, matcherIssuer(w.rt.Config), people)
	if err != nil {
		return interrupted(ctx, err)
	}
	run := &importRun{
		w: w, cio: cio, src: src, sources: make(map[string]tsFolder, len(snap.Folders)), matcher: matcher, dryRun: a.dryRun,
		tally: &importTally{dryRun: a.dryRun}, folders: map[string]importedFolder{},
	}
	for _, f := range snap.Folders {
		run.sources[f.ID] = f
	}
	for _, f := range snap.Folders {
		if ctx.Err() != nil {
			return CommandError(msgInterrupted)
		}
		if err := run.folder(ctx, f); err != nil {
			return interrupted(ctx, err)
		}
	}
	for _, group := range []struct {
		kind artifacts.Kind
		list []tsArtifact
	}{{artifacts.KindSkill, snap.Skills}, {artifacts.KindSubagent, snap.Subagents}} {
		for _, art := range group.list {
			if ctx.Err() != nil {
				return CommandError(msgInterrupted)
			}
			if err := run.artifact(ctx, group.kind, art); err != nil {
				return interrupted(ctx, err)
			}
		}
	}
	out(cio, run.tally.authorsLine())
	out(cio, run.tally.summaryLine())
	if n := run.tally.failures(); n > 0 {
		return CommandError(fmt.Sprintf("%d item(s) refused or differ", n))
	}
	return nil
}

func (r *importRun) folder(ctx context.Context, f tsFolder) error {
	res, err := r.w.service.ImportFolder(ctx, artifacts.ImportFolderCommand{
		ID: f.ID, Slug: f.Slug, Name: f.Name, Description: f.Description, Status: artifacts.FolderStatus(f.Status),
		CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt, DryRun: r.dryRun,
	})
	if err != nil {
		if _, ok := refusal(err); !ok {
			return err
		}
		out(r.cio, r.tally.refusedLine("folder "+f.Slug, err))
		return nil
	}
	r.folders[f.ID] = importedFolder{id: res.FolderID, status: res.Status, pending: r.dryRun && res.Outcome == artifacts.FolderImported}
	out(r.cio, r.tally.folderLine(f.Slug, res, f.Status == string(artifacts.FolderArchived)))
	return nil
}

// artifact imports one artifact: its blobs (this artifact's only), its versions with their
// authors, then the module's import.
func (r *importRun) artifact(ctx context.Context, kind artifacts.Kind, a tsArtifact) error {
	label := string(kind) + " " + a.Slug
	refuse := func(err error) error {
		if _, ok := refusal(err); !ok {
			return err
		}
		out(r.cio, r.tally.refusedLine(label, err))
		return nil
	}
	if err := checkCurrentVersion(a); err != nil {
		return refuse(err)
	}
	folder, ok := r.folders[a.FolderID]
	if !ok {
		return refuse(kernel.NewDomainError(artifacts.CodeInvalidImport, fmt.Sprintf("folder %s was not imported", r.folderSlug(a.FolderID))))
	}
	var hashes []string
	seen := map[string]bool{}
	for _, v := range a.Versions {
		for _, f := range v.Files {
			if !seen[f.SHA256] {
				seen[f.SHA256] = true
				hashes = append(hashes, f.SHA256)
			}
		}
	}
	blobs, err := r.src.Blobs(ctx, hashes)
	if err != nil {
		return refuse(err)
	}
	for _, h := range hashes {
		if _, ok := blobs[h]; !ok {
			return refuse(kernel.NewDomainError(artifacts.CodeInvalidImport, "blob "+h+" is missing from skills-registry"))
		}
	}
	cmd := artifacts.ImportArtifactCommand{
		ID: a.ID, Kind: kind, Slug: a.Slug, FolderID: folder.id, Status: artifacts.Status(a.Status),
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt, DryRun: r.dryRun,
	}
	if folder.pending {
		cmd.PendingFolder = &artifacts.PendingFolder{Slug: r.folderSlug(a.FolderID), Status: folder.status}
	}
	if s := a.Source; s != nil {
		cmd.Source = &artifacts.Source{SourceRef: artifacts.SourceRef{Host: s.Host, Repo: s.Repo, Path: s.Path, Ref: s.Ref}, SyncedVersion: s.SyncedVersion}
	}
	for _, v := range a.Versions {
		authorID, recorded := r.matcher.Author(v.AuthorID)
		iv := artifacts.ImportVersion{
			Number: v.Number, AuthorID: authorID, RecordedAuthor: recorded, Message: v.Message,
			RestoredFrom: v.RestoredFrom, SourceCommit: v.SourceCommit, CreatedAt: v.CreatedAt, Derived: &v.Derived,
		}
		for _, f := range v.Files {
			iv.Files = append(iv.Files, artifacts.ImportFile{Path: f.Path, Bytes: blobs[f.SHA256], SHA256: f.SHA256})
		}
		cmd.Versions = append(cmd.Versions, iv)
	}
	res, err := r.w.service.ImportArtifact(ctx, cmd)
	if err != nil {
		return refuse(err)
	}
	if res.Outcome == artifacts.ImportImported {
		for i, v := range a.Versions {
			r.tally.author(v.AuthorID, cmd.Versions[i].AuthorID, cmd.Versions[i].RecordedAuthor)
		}
	}
	out(r.cio, r.tally.artifactLine(kind, a.Slug, res, r.sourceFolderArchived(a.FolderID)))
	return nil
}

func (r *importRun) folderSlug(id string) string {
	if f, ok := r.sources[id]; ok {
		return f.Slug
	}
	return id
}

func (r *importRun) sourceFolderArchived(id string) bool {
	return r.sources[id].Status == string(artifacts.FolderArchived)
}

// checkCurrentVersion refuses an artifact whose current version is not its last version (the
// number of its versions: the import numbers them 1..n and makes the last one current).
func checkCurrentVersion(a tsArtifact) error {
	if a.CurrentVersion != len(a.Versions) {
		return kernel.NewDomainError(artifacts.CodeInvalidImport,
			fmt.Sprintf("current version %d is not the last version %d", a.CurrentVersion, len(a.Versions)))
	}
	return nil
}
