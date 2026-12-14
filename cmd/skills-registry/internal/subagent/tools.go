package subagent

import (
	"fmt"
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

// fileParts are the parts of a rendered file that update reports changes in; hasDescription tells
// an empty description from none.
type fileParts struct {
	description, model, skills, prompt string
	hasDescription                     bool
}

func partsOf(text string) fileParts {
	var fm map[string]any
	rest := ""
	if m := renderedFile.FindStringSubmatch(text); m != nil {
		_ = yaml.Unmarshal([]byte(m[1]), &fm) // a file that does not parse has no fields
		rest = m[2]
	}
	p := fileParts{model: "inherit", prompt: rest}
	if d, ok := fm["description"]; ok {
		p.description, p.hasDescription = fmt.Sprint(d), true
	}
	if m, ok := fm["model"]; ok && m != nil {
		p.model = fmt.Sprint(m)
	}
	if b := skillsBlock.FindStringSubmatch(rest); b != nil {
		p.skills, p.prompt = b[1], b[2]
	}
	return p
}

// ChangedFields is which of description, model, tools, skills and prompt differ between two
// rendered files; tools is listed when toolsMoved.
func ChangedFields(oldText, newText string, toolsMoved bool) []string {
	a, b := partsOf(oldText), partsOf(newText)
	var fields []string
	if a.description != b.description || a.hasDescription != b.hasDescription {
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
