// Package github reads skills from GitHub for the client CLI: the source a user names
// (owner/repo or a github.com URL), the REST API (the commit of a ref, the tarball of a commit),
// the bounded extraction of that tarball and the lookup of a skill in it by name or by path.
package github

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// Target is what to import: Repo is owner/name; Ref nil is the default branch; Path nil means
// "find the skill by name", "" is the repository root.
type Target struct {
	Repo string
	Ref  *string
	Path *string
}

var (
	repoName  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	shortForm = regexp.MustCompile(`^([^/]+)/([^/]+)$`)
)

const sourceHint = "use owner/repo or https://github.com/owner/repo/tree/<ref>/<path>"

// hasControl reports a character at or below the space, or DEL.
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r <= 0x20 || r == 0x7f })
}

func checkRepo(owner, name, raw string) (string, error) {
	for _, s := range []string{owner, name} {
		if !repoName.MatchString(s) || s == "." || s == ".." {
			return "", usage.Errorf(`invalid repository in "%s"; %s`, raw, sourceHint)
		}
	}
	repo := owner + "/" + name
	if len(repo) > 200 {
		return "", usage.Errorf(`invalid repository in "%s"; %s`, raw, sourceHint)
	}
	return repo, nil
}

// checkRef accepts a ref of 1 to 255 code points without control characters, spaces or a
// "/"-separated segment equal to "." or "..".
func checkRef(ref string) (*string, error) {
	dots := slices.ContainsFunc(strings.Split(ref, "/"), func(s string) bool { return s == "." || s == ".." })
	if ref == "" || utf8.RuneCountInString(ref) > 255 || hasControl(ref) || dots {
		return nil, usage.Errorf(`invalid ref "%s"`, ref)
	}
	return &ref, nil
}

// CheckRecorded checks a source recorded in the registry (repo owner/name, ref nil = the default
// branch) with the rules ParseSource applies to one a user names: the registry's answer goes into
// GitHub API paths, with GITHUB_TOKEN. false when it would not pass.
func CheckRecorded(repo string, ref *string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return false
	}
	if _, err := checkRepo(owner, name, repo); err != nil {
		return false
	}
	if ref != nil {
		if _, err := checkRef(*ref); err != nil {
			return false
		}
	}
	return true
}

// ParseSource reads owner/repo, https://github.com/owner/repo (the skill at the root) or
// https://github.com/owner/repo/tree/<ref>/<path…> (the first segment after tree is the ref).
// ref (--ref, nil when not given) cannot be combined with a URL that names a ref. Every refusal is
// a usage error.
func ParseSource(raw string, ref *string) (Target, error) {
	var explicitRef *string
	if ref != nil {
		r, err := checkRef(*ref)
		if err != nil {
			return Target{}, err
		}
		explicitRef = r
	}
	if m := shortForm.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, ":") {
		repo, err := checkRepo(m[1], m[2], raw)
		return Target{Repo: repo, Ref: explicitRef}, err
	}
	unsupported := usage.Errorf(`unsupported source "%s"; %s`, raw, sourceHint)
	invalid := usage.Errorf(`invalid source "%s"; %s`, raw, sourceHint)
	u, err := url.Parse(raw)
	if err != nil {
		var esc url.EscapeError
		if errors.As(err, &esc) {
			return Target{}, invalid
		}
		return Target{}, unsupported
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" || (host != "github.com" && host != "www.github.com") || u.Port() != "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return Target{}, unsupported
	}
	var segs []string
	for _, s := range strings.Split(u.EscapedPath(), "/") {
		if s == "" {
			continue
		}
		d, err := url.PathUnescape(s)
		if err != nil || !utf8.ValidString(d) {
			return Target{}, invalid
		}
		segs = append(segs, d)
	}
	if len(segs) < 2 {
		return Target{}, unsupported
	}
	repo, err := checkRepo(segs[0], strings.TrimSuffix(segs[1], ".git"), raw)
	if err != nil {
		return Target{}, err
	}
	root := ""
	if len(segs) == 2 {
		return Target{Repo: repo, Ref: explicitRef, Path: &root}, nil
	}
	if segs[2] != "tree" || len(segs) < 4 {
		return Target{}, unsupported
	}
	if explicitRef != nil {
		return Target{}, usage.Errorf("--ref cannot be used with a URL that names a ref")
	}
	path := segs[4:]
	for _, s := range path {
		if s == "." || s == ".." || strings.Contains(s, `\`) || hasControl(strings.ReplaceAll(s, " ", "")) {
			return Target{}, usage.Errorf(`invalid path in "%s"`, raw)
		}
	}
	urlRef, err := checkRef(segs[3])
	if err != nil {
		return Target{}, err
	}
	joined := strings.Join(path, "/")
	return Target{Repo: repo, Ref: urlRef, Path: &joined}, nil
}
