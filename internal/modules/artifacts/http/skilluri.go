package http

import (
	"net/url"
	"strings"
)

// skillScheme is the URI scheme of the MCP Skills Extension (SEP-2640): skill://<folder>/<slug>/<path>.
const skillScheme = "skill://"

// SkillURI is the skill:// URI of the file at path of the skill slug in folder: each path segment
// percent-encoded (url.PathEscape), the folder and the skill slugs as they are (kebab-case).
func SkillURI(folder, slug, path string) string {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return skillScheme + folder + "/" + slug + "/" + strings.Join(segments, "/")
}

// ParseSkillURI splits a skill:// URI into its folder, slug and file path, each segment unescaped.
// ok is false for another scheme, a query or a fragment, fewer than three segments, an empty
// segment, an invalid escape, or a segment that unescapes to a "/" (one segment would become
// two), or a URI that is not the one SkillURI writes for what it names (an escaped letter, an
// upper-case scheme or escape, a character left unescaped that SkillURI escapes): one file has one
// URI. The path is not cleaned here: the caller puts it through domain.ParsePath.
func ParseSkillURI(uri string) (folder, slug, path string, ok bool) {
	if !strings.HasPrefix(uri, skillScheme) {
		return "", "", "", false
	}
	rest := uri[len(skillScheme):]
	if strings.ContainsAny(rest, "?#") {
		return "", "", "", false
	}
	raw := strings.Split(rest, "/")
	if len(raw) < 3 {
		return "", "", "", false
	}
	segments := make([]string, len(raw))
	for i, r := range raw {
		s, err := url.PathUnescape(r)
		if err != nil || s == "" || strings.Contains(s, "/") {
			return "", "", "", false
		}
		segments[i] = s
	}
	folder, slug, path = segments[0], segments[1], strings.Join(segments[2:], "/")
	if SkillURI(folder, slug, path) != uri {
		return "", "", "", false
	}
	return folder, slug, path, true
}
