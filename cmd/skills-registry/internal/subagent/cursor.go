package subagent

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// cursorBuiltins are the agents Cursor brings itself (its documentation and the application,
// 3.33.34), as cursorName writes them.
var cursorBuiltins = map[string]bool{
	"bash": true, "bestofnrunner": true, "browser": true, "browseruse": true, "bugbot": true, "ciinvestigator": true,
	"claudecodetutor": true, "computeruse": true, "computerusev2": true, "coordinator": true, "cursorblamelearning": true,
	"cursorguide": true, "debug": true, "explore": true, "generalpurpose": true, "grindswarm": true, "mediareview": true,
	"pastconversationexplorer": true, "proofverifier": true, "securityreview": true, "shell": true, "videoreview": true,
	"vmsetuphelper": true, "watchvideo": true, "worker": true,
}

var cursorEnding = regexp.MustCompile(`(.)(?:subagenttype|subagent|agent|mode|type)$`)

// cursorName is slug as Cursor compares the names of agents: without hyphens and such an ending.
func cursorName(slug string) string {
	return cursorEnding.ReplaceAllString(strings.ReplaceAll(slug, "-", ""), "$1")
}

// CursorRefusal is why Cursor cannot take v, nil when it can. It reads tools in the file, but
// outside one mode of its own only tells them to the model (the application, 3.33.34), and its
// documentation does not have the field. A view that is invalid for every agent is not refused
// here: rendering fails on it.
func CursorRefusal(v View) error {
	switch {
	case v.Tools != nil:
		return fmt.Errorf("%s may use only %s, and Cursor's documentation has no list of tools for a subagent: it could get more than its author allowed", v.Slug, ToolsText(v.Tools))
	case cursorBuiltins[cursorName(v.Slug)]:
		return fmt.Errorf("%s is a name that Cursor has for an agent of its own, and it would not tell the two apart", v.Slug)
	}
	if body, err := storedBody(v); err == nil && len(v.Skills) == 0 && strings.TrimSpace(body) == "" {
		return fmt.Errorf("%s has no instructions, and Cursor does not load an agent without them", v.Slug)
	}
	return nil
}

// RenderCursor is the .cursor/agents/<slug>.md text for a registry subagent: a frontmatter of name
// and description, then the skills block and the stored body. Cursor reads the frontmatter line by
// line, not as YAML, so the description is one line, and a name that YAML would quote is left out:
// Cursor then takes the one of the file. The registry's model (a Claude alias) is left out, so the
// agent runs on the model of the session.
func RenderCursor(v View, mcpServer string) (string, error) {
	body, err := prepare(v, mcpServer)
	if err != nil {
		return "", err
	}
	if err := CursorRefusal(v); err != nil {
		return "", err
	}
	front := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if name, err := yaml.Marshal(v.Slug); err == nil && string(name) == v.Slug+"\n" {
		addScalar(front, "name", v.Slug)
	}
	addScalar(front, "description", strings.Join(strings.Fields(v.Description), " "))
	return assemble(front, v, mcpServer, body)
}
