package domain

import (
	"fmt"
	"regexp"
	"unicode"
	"unicode/utf8"
)

const (
	sourceHost = "github.com"
	maxRepo    = 200
	maxRef     = 255
)

var (
	repoPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// SourceRef is where an imported artifact lives upstream: a folder ("" = the root) of a public
// GitHub repo. Ref is nil for the default branch.
type SourceRef struct {
	Host, Repo, Path string
	Ref              *string
}

// Source is an artifact's source plus the last version taken from upstream.
type Source struct {
	SourceRef
	SyncedVersion int
}

func invalidSource(message string) error { return newError(CodeInvalidSource, message) }

// badRefChar: whitespace, C0 controls and DEL are not allowed in a ref.
func badRefChar(ref string) bool {
	for _, r := range ref {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// ParseSourceRef validates and normalizes a source reference.
func ParseSourceRef(raw SourceRef) (SourceRef, error) {
	if raw.Host != sourceHost {
		return SourceRef{}, invalidSource("source host must be github.com")
	}
	if len(raw.Repo) > maxRepo || !repoPattern.MatchString(raw.Repo) {
		return SourceRef{}, invalidSource(`source repo must be "<owner>/<repo>"`)
	}
	path := ""
	if raw.Path != "" {
		p, err := ParsePath(raw.Path)
		if err != nil {
			return SourceRef{}, invalidSource("source path is invalid: " + err.Error())
		}
		path = p
	}
	if raw.Ref != nil {
		n := utf8.RuneCountInString(*raw.Ref)
		if n == 0 || n > maxRef || badRefChar(*raw.Ref) {
			return SourceRef{}, invalidSource(fmt.Sprintf("source ref must be 1-%d characters without spaces", maxRef))
		}
	}
	return SourceRef{Host: sourceHost, Repo: raw.Repo, Path: path, Ref: raw.Ref}, nil
}

// ParseSourceCommit checks a full commit sha.
func ParseSourceCommit(raw string) (string, error) {
	if !commitPattern.MatchString(raw) {
		return "", invalidSource("source commit must be 40 lowercase hex characters")
	}
	return raw, nil
}
