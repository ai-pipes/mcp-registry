package github

import (
	"regexp"

	"go.yaml.in/yaml/v3"
)

var frontmatter = regexp.MustCompile(`(?s)^\x{FEFF}?---\r?\n(.*?)\r?\n---[ \t]*(?:\r?\n|$)`)

// maxYAMLNodes is the registry's bound on the nodes visited while decoding, aliases followed
// included (internal/modules/artifacts/infra/yaml.go): a document of nested aliases is refused.
const maxYAMLNodes = 10_000

// ParseFrontmatter is the name and description of a SKILL.md's YAML frontmatter; ok is false
// when there is none, the registry would refuse the YAML, name is not a non-empty string or
// description is not a string. The YAML is judged as the registry decodes it
// (internal/modules/artifacts/infra/yaml.go): a mapping whose mappings, nested ones included, have
// unique string keys, every value tagged !!int, !!bool or !!float decodes as one, and at most
// maxYAMLNodes nodes are visited. Scalars are read through yaml.Node, so a timestamp, a !!binary
// value or a custom tag stays the verbatim text and only null, booleans and numbers are not
// strings.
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
	budget := maxYAMLNodes
	if root.Kind != yaml.MappingNode || !valid(root, &budget) {
		return "", "", false
	}
	values := make(map[string]*yaml.Node, len(root.Content)/2) // keys checked by valid
	for i := 0; i+1 < len(root.Content); i += 2 {
		values[resolve(root.Content[i]).Value] = root.Content[i+1]
	}
	name, okName := text(values["name"])
	description, okDesc := text(values["description"])
	if !okName || name == "" || !okDesc {
		return "", "", false
	}
	return name, description, true
}

// valid walks n as the registry's decoder converts it: every node and mapping key counts against
// budget (an alias each time it is followed), mapping keys are unique strings, and a scalar
// tagged !!bool, !!int or !!float decodes as that type.
func valid(n *yaml.Node, budget *int) bool {
	if *budget--; *budget < 0 {
		return false
	}
	switch n.Kind {
	case yaml.AliasNode:
		return n.Alias != nil && valid(n.Alias, budget)
	case yaml.SequenceNode:
		for _, c := range n.Content {
			if !valid(c, budget) {
				return false
			}
		}
		return true
	case yaml.MappingNode:
		seen := make(map[string]bool, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			if *budget--; *budget < 0 {
				return false
			}
			key := resolve(n.Content[i])
			if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || seen[key.Value] {
				return false
			}
			seen[key.Value] = true
			if !valid(n.Content[i+1], budget) {
				return false
			}
		}
		return true
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!bool":
			var v bool
			return n.Decode(&v) == nil
		case "!!int":
			var v int
			return n.Decode(&v) == nil
		case "!!float":
			var v float64
			return n.Decode(&v) == nil
		}
		return true
	default:
		return false
	}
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
