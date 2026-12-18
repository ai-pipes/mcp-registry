package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// Skill is a skill read from a GitHub commit: Path is its directory ("" = the repository root);
// Files are relative to it; Skipped are its non-regular members and the files whose path the
// registry would not store as is, relative to it too.
type Skill struct {
	Repo                            string
	Ref                             *string
	Path, Commit, Name, Description string
	Files                           map[string][]byte
	Skipped                         []string
}

// Result is one skill of FetchSkills: the skill, or why it could not be read.
type Result struct {
	Skill *Skill
	Err   error
}

func prefixOf(dir string) string {
	if dir == "" {
		return ""
	}
	return dir + "/"
}

// under keeps the paths inside dir ("" = everything).
func under(dir string) func(string) bool {
	return func(p string) bool { return dir == "" || strings.HasPrefix(p, prefixOf(dir)) }
}

func label(repo, dir string) string {
	if dir == "" {
		return repo
	}
	return repo + "/" + dir
}

func isSkillMd(p string) bool { return p == "SKILL.md" || strings.HasSuffix(p, "/SKILL.md") }

func dirOfSkillMd(p string) string {
	if p == "SKILL.md" {
		return ""
	}
	return strings.TrimSuffix(p, "/SKILL.md")
}

// storedAsIs reports whether the registry would store p unchanged (its path rule would neither
// refuse nor rewrite it): no \, no empty or "." segment, no C0 control character, and within the
// length limits counted in code points.
func storedAsIs(p string) bool {
	if strings.Contains(p, `\`) || utf8.RuneCountInString(p) > maxPath ||
		strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 }) {
		return false
	}
	for _, s := range strings.Split(p, "/") {
		if s == "" || s == "." || utf8.RuneCountInString(s) > maxSegment {
			return false
		}
	}
	return true
}

// relativeTo is the files and skipped members of dir, relative to it. A file whose path the
// registry would store differently is skipped too, so the manifest of an import matches the one
// an update computes.
func relativeTo(dir string, all Extracted) Extracted {
	cut := len(prefixOf(dir))
	inDir := under(dir)
	out := Extracted{Files: map[string][]byte{}}
	paths := make([]string, 0, len(all.Files))
	for p := range all.Files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		if !inDir(p) {
			continue
		}
		if rel := p[cut:]; storedAsIs(rel) {
			out.Files[rel] = all.Files[p]
		} else {
			out.Skipped = append(out.Skipped, rel)
		}
	}
	for _, p := range all.Skipped {
		if inDir(p) {
			out.Skipped = append(out.Skipped, p[cut:])
		}
	}
	return out
}

// checkLimits checks the registry's limits before anything is uploaded.
func checkLimits(files map[string][]byte) error {
	if len(files) > maxFiles {
		return fmt.Errorf("skill has %d files; the registry allows at most %d", len(files), maxFiles)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	total := 0
	for _, p := range paths {
		if n := len(files[p]); n > maxFileBytes {
			return fmt.Errorf("%s is %d bytes; the registry allows at most %d", p, n, maxFileBytes)
		}
		total += len(files[p])
	}
	if total > maxSkillBytes {
		return fmt.Errorf("skill is %d bytes; the registry allows at most %d", total, maxSkillBytes)
	}
	return nil
}

// toSkill checks the skill read from dir (name "" = any) and builds the result.
func toSkill(t Target, commit, dir string, content Extracted, name string) (Skill, error) {
	md, ok := content.Files["SKILL.md"]
	if !ok {
		return Skill{}, fmt.Errorf("no SKILL.md in %s", label(t.Repo, dir))
	}
	fmName, description, ok := ParseFrontmatter(md)
	if !ok {
		return Skill{}, fmt.Errorf("SKILL.md in %s has no frontmatter with name and description", label(t.Repo, dir))
	}
	if name != "" && fmName != name {
		return Skill{}, fmt.Errorf(`the skill in %s is named "%s", not "%s"`, label(t.Repo, dir), fmName, name)
	}
	if err := checkLimits(content.Files); err != nil {
		return Skill{}, err
	}
	return Skill{
		Repo: t.Repo, Ref: t.Ref, Path: dir, Commit: commit, Name: fmName, Description: description,
		Files: content.Files, Skipped: content.Skipped,
	}, nil
}

type found struct{ dir, name string }

func lastSegment(dir string) string { return dir[strings.LastIndex(dir, "/")+1:] }

// notFound says why name was not found: --skill matches the frontmatter name, not the directory,
// so the skills in directories called name (ignoring case) are suggested. Names and paths come
// from the repository; the caller prints the message through safe().
func notFound(t Target, skills []found, name string) error {
	message := fmt.Sprintf(`skill "%s" not found in %s`, name, t.Repo)
	lower := strings.ToLower(name)
	var near []found
	for _, s := range skills {
		if s.dir != "" && strings.ToLower(lastSegment(s.dir)) == lower {
			near = append(near, s)
		}
	}
	switch len(near) {
	case 0:
		return errors.New(message)
	case 1:
		return fmt.Errorf(`%s; directory %s holds skill "%s"; pass --skill %s`, message, near[0].dir, near[0].name, near[0].name)
	}
	list := make([]string, len(near))
	for i, s := range near {
		list[i] = fmt.Sprintf(`%s holds "%s"`, s.dir, s.name)
	}
	return fmt.Errorf("%s; directories %s; pass --skill with one of these names", message, strings.Join(list, ", "))
}

// dirNamed is the one directory whose SKILL.md is named name.
func dirNamed(t Target, first Extracted, name string) (string, error) {
	var skills []found
	for p, b := range first.Files {
		if !isSkillMd(p) {
			continue
		}
		if n, _, ok := ParseFrontmatter(b); ok {
			skills = append(skills, found{dirOfSkillMd(p), n})
		}
	}
	slices.SortFunc(skills, func(a, b found) int { return strings.Compare(a.dir, b.dir) })
	var dirs []string
	for _, s := range skills {
		if s.name == name {
			dirs = append(dirs, s.dir)
		}
	}
	switch len(dirs) {
	case 0:
		return "", notFound(t, skills, name)
	case 1:
		return dirs[0], nil
	}
	for i, d := range dirs {
		if d == "" {
			dirs[i] = "."
		}
	}
	return "", fmt.Errorf(`skill "%s" is ambiguous: %s; pass a URL with the path`, name, strings.Join(dirs, ", "))
}

// download saves the commit's tarball to a temporary file, at most l.CompressedBytes, and returns
// it with a function that closes and removes it.
func download(ctx context.Context, c *Client, repo, commit string, l Limits) (*os.File, func(), error) {
	body, err := c.tarball(ctx, repo, commit)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = body.Close() }() // read whole or abandoned
	f, err := os.CreateTemp(c.tempDir, "skills-registry-*.tar.gz")
	if err != nil {
		return nil, nil, err
	}
	done := func() {
		_ = f.Close()           // only read from
		_ = os.Remove(f.Name()) // our own temporary file
	}
	n, err := io.Copy(f, io.LimitReader(body, l.CompressedBytes+1))
	switch {
	case err != nil && ctx.Err() != nil:
		done()
		return nil, nil, ctx.Err() // cut short (Ctrl-C), not a broken archive
	case err != nil:
		done()
		return nil, nil, fmt.Errorf("invalid tarball: %w", err)
	case n > l.CompressedBytes:
		done()
		return nil, nil, fmt.Errorf("tarball exceeds %d bytes", l.CompressedBytes)
	}
	return f, done, nil
}

// pass extracts the downloaded tarball from its start.
func pass(f *os.File, keep func(string) bool, l Limits) (Extracted, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Extracted{}, err
	}
	return Extract(f, keep, l)
}

// FetchSkills reads the skills named names (in that order) from one commit of t.Repo, each either
// the skill or why it could not be read; an error is a failure of the whole fetch. The tarball is
// downloaded once: a first pass keeps every SKILL.md and the paths with a segment equal to one of
// the names, and the directories named differently from their skill are read together in one
// second pass over the same file.
func FetchSkills(ctx context.Context, c *Client, t Target, names []string, l Limits) ([]Result, error) {
	commit, err := c.ResolveCommit(ctx, t.Repo, t.Ref)
	if err != nil {
		return nil, err
	}
	f, done, err := download(ctx, c, t.Repo, commit, l)
	if err != nil {
		return nil, err
	}
	defer done()
	first, err := pass(f, func(p string) bool {
		return isSkillMd(p) || slices.ContainsFunc(strings.Split(p, "/"), func(s string) bool { return slices.Contains(names, s) })
	}, l)
	if err != nil {
		return nil, err
	}
	type lookup struct {
		dir      string
		complete bool
		err      error
	}
	lookups := make([]lookup, len(names))
	var rest []func(string) bool
	for i, name := range names {
		dir, err := dirNamed(t, first, name)
		complete := slices.Contains(strings.Split(dir, "/"), name)
		lookups[i] = lookup{dir: dir, complete: complete, err: err}
		if err == nil && !complete {
			rest = append(rest, under(dir))
		}
	}
	second := first
	if len(rest) > 0 {
		second, err = pass(f, func(p string) bool {
			return slices.ContainsFunc(rest, func(inDir func(string) bool) bool { return inDir(p) })
		}, l)
		if err != nil {
			return nil, err
		}
	}
	out := make([]Result, len(names))
	for i, lk := range lookups {
		if lk.err != nil {
			out[i] = Result{Err: lk.err}
			continue
		}
		content := second
		if lk.complete {
			content = first
		}
		s, err := toSkill(t, commit, lk.dir, relativeTo(lk.dir, content), names[i])
		if err != nil {
			out[i] = Result{Err: err}
		} else {
			out[i] = Result{Skill: &s}
		}
	}
	return out, nil
}

// FetchSkill downloads the commit of t and reads one skill from it: the directory t.Path, or
// (without a path) the directory whose SKILL.md is named name (see FetchSkills). name "" is none
// given: a usage error without a path.
func FetchSkill(ctx context.Context, c *Client, t Target, name string, l Limits) (Skill, error) {
	if t.Path == nil {
		if name == "" {
			return Skill{}, usage.Errorf("pass --skill <name> or a URL with the path to the skill")
		}
		got, err := FetchSkills(ctx, c, t, []string{name}, l)
		if err != nil {
			return Skill{}, err
		}
		if got[0].Err != nil {
			return Skill{}, got[0].Err
		}
		return *got[0].Skill, nil
	}
	dir := *t.Path
	commit, err := c.ResolveCommit(ctx, t.Repo, t.Ref)
	if err != nil {
		return Skill{}, err
	}
	f, done, err := download(ctx, c, t.Repo, commit, l)
	if err != nil {
		return Skill{}, err
	}
	defer done()
	all, err := pass(f, under(dir), l)
	if err != nil {
		return Skill{}, err
	}
	return toSkill(t, commit, dir, relativeTo(dir, all), name)
}
