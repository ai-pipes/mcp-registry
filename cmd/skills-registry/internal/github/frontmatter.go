package github

import (
	"regexp"

	"go.yaml.in/yaml/v3"
)

var frontmatter = regexp.MustCompile(`(?s)^\x{FEFF}?---\r?\n(.*?)\r?\n---[ \t]*(?:\r?\n|$)`)

// ParseFrontmatter is the name and description of a SKILL.md's YAML frontmatter; ok is false
// when there is none, the YAML is not a mapping, name is not a non-empty string or description
// is not a string.
func ParseFrontmatter(md []byte) (name, description string, ok bool) {
	m := frontmatter.FindSubmatch(md)
	if m == nil {
		return "", "", false
	}
	var data map[string]any
	if yaml.Unmarshal(m[1], &data) != nil {
		return "", "", false
	}
	name, okName := data["name"].(string)
	description, okDesc := data["description"].(string)
	if !okName || name == "" || !okDesc {
		return "", "", false
	}
	return name, description, true
}
