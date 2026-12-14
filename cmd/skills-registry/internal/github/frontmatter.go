package github

import (
	"regexp"

	"go.yaml.in/yaml/v3"
)

var frontmatter = regexp.MustCompile(`(?s)^\x{FEFF}?---\r?\n(.*?)\r?\n---[ \t]*(?:\r?\n|$)`)

// ParseFrontmatter is the name and description of a SKILL.md's YAML frontmatter; ok is false
// when there is none, the YAML is not a mapping with unique string keys, name is not a non-empty
// string or description is not a string. It reads scalars as the registry does
// (internal/modules/artifacts/infra/yaml.go): through yaml.Node, so a timestamp, a !!binary value
// or a custom tag stays the verbatim text and only null, booleans and numbers are not strings.
func ParseFrontmatter(md []byte) (name, description string, ok bool) {
	m := frontmatter.FindSubmatch(md)
	if m == nil {
		return "", "", false
	}
	var doc yaml.Node
	if yaml.Unmarshal(m[1], &doc) != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return "", "", false
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return "", "", false
	}
	values := make(map[string]*yaml.Node, len(root.Content)/2)
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := resolve(root.Content[i])
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
			return "", "", false
		}
		if _, dup := values[key.Value]; dup {
			return "", "", false
		}
		values[key.Value] = root.Content[i+1]
	}
	name, okName := text(values["name"])
	description, okDesc := text(values["description"])
	if !okName || name == "" || !okDesc {
		return "", "", false
	}
	return name, description, true
}

// resolve follows aliases to the node they name.
func resolve(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// text is a scalar the registry keeps as a string: any tag but null, bool, int and float.
func text(n *yaml.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	n = resolve(n)
	if n.Kind != yaml.ScalarNode {
		return "", false
	}
	switch n.ShortTag() {
	case "!!null", "!!bool", "!!int", "!!float":
		return "", false
	}
	return n.Value, true
}
