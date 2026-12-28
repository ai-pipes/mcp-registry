package subagent

import (
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ToolsText is tools as the user reads it: "all tools" for nil.
func ToolsText(tools []string) string {
	if tools == nil {
		return "all tools"
	}
	return strings.Join(tools, ", ")
}

// ToolsChange is how the permissions move from one tool set to another ("+A -B", or
// "all tools → Read" between inheriting and a list); false when the sets are the same (spec §11.5).
func ToolsChange(from, to []string) (string, bool) {
	if from == nil && to == nil {
		return "", false
	}
	if from == nil || to == nil {
		return ToolsText(from) + " → " + ToolsText(to), true
	}
	var moves []string
	for _, t := range to {
		if !slices.Contains(from, t) {
			moves = append(moves, "+"+t)
		}
	}
	for _, t := range from {
		if !slices.Contains(to, t) {
			moves = append(moves, "-"+t)
		}
	}
	return strings.Join(moves, " "), len(moves) > 0
}

var (
	renderedFile = regexp.MustCompile(`(?s)^---\n(.*?)\n---\n(.*)$`)
	skillsBlock  = regexp.MustCompile(`(?s)^(Before starting, [^\n]*\nIf a skill cannot be loaded[^\n]*\n\n)(.*)$`)
)

// fileParts are the parts of a rendered file that update reports changes in. Scalars are kept as
// written (yaml.Node Value), so that the same value quoted differently by the TypeScript CLI's
// yaml is no change; descriptionSet tells a description from none or null.
type fileParts struct {
	description, model, skills, prompt string
	descriptionSet                     bool
}

// partsOf reads a rendered file. The values of a Codex file are compared as they are escaped: equal
// ones are equal texts.
func partsOf(text string) fileParts {
	if m := codexFile.FindStringSubmatch(text); m != nil {
		p := fileParts{description: m[1], descriptionSet: true, prompt: m[2]}
		p.splitSkills()
		return p
	}
	rest := ""
	var front map[string]*yaml.Node
	if m := renderedFile.FindStringSubmatch(text); m != nil {
		front = frontmatterNodes(m[1])
		rest = m[2]
	}
	p := fileParts{model: "inherit", prompt: rest}
	if d, ok := front["description"]; ok && d.Tag != "!!null" {
		p.description, p.descriptionSet = valueOf(d), true
	}
	if m, ok := front["model"]; ok && m.Tag != "!!null" {
		p.model = valueOf(m)
	}
	p.splitSkills()
	return p
}

// splitSkills moves the skills block out of the prompt.
func (p *fileParts) splitSkills() {
	if b := skillsBlock.FindStringSubmatch(p.prompt); b != nil {
		p.skills, p.prompt = b[1], b[2]
	}
}

// frontmatterNodes are the top-level values of a frontmatter by key (aliases resolved); none when
// it does not parse or is not a mapping.
func frontmatterNodes(src string) map[string]*yaml.Node {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(src), &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	top := doc.Content[0].Content
	out := make(map[string]*yaml.Node, len(top)/2)
	for i := 0; i+1 < len(top); i += 2 {
		v := top[i+1]
		for v.Kind == yaml.AliasNode && v.Alias != nil {
			v = v.Alias
		}
		out[top[i].Value] = v
	}
	return out
}

// valueOf is a scalar as written; anything else is its YAML text after a NUL, so that it never
// equals a scalar.
func valueOf(n *yaml.Node) string {
	if n.Kind == yaml.ScalarNode {
		return n.Value
	}
	b, _ := yaml.Marshal(n) // a decoded node encodes
	return "\x00" + string(b)
}

// ChangedFields is which of description, model, tools, skills and prompt differ between two
// rendered files; tools is listed when toolsMoved.
func ChangedFields(oldText, newText string, toolsMoved bool) []string {
	a, b := partsOf(oldText), partsOf(newText)
	var fields []string
	if a.description != b.description || a.descriptionSet != b.descriptionSet {
		fields = append(fields, "description")
	}
	if a.model != b.model {
		fields = append(fields, "model")
	}
	if toolsMoved {
		fields = append(fields, "tools")
	}
	if a.skills != b.skills {
		fields = append(fields, "skills")
	}
	if a.prompt != b.prompt {
		fields = append(fields, "prompt")
	}
	return fields
}
