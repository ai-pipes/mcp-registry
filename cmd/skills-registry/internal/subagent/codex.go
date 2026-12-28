package subagent

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// codexBuiltins are the agents Codex brings itself (codex-rs/core/src/agent/role.rs, 0.180.0). A
// file with such a name takes the place of the built-in one.
var codexBuiltins = []string{"default", "explorer", "worker"}

// CodexRefusal is why Codex cannot take v, nil when it can. What an agent file says of a sandbox,
// approvals or MCP servers has no effect on a spawned agent (role.rs, 0.180.0), so a tools list
// could only be dropped, which would give the agent every tool of the session. A view that is
// invalid for every agent is not refused here: rendering fails on it.
func CodexRefusal(v View) error {
	switch {
	case v.Tools != nil:
		return fmt.Errorf("%s may use only %s, and Codex cannot limit the tools of one agent: it would get more than its author allowed", v.Slug, ToolsText(v.Tools))
	case slices.Contains(codexBuiltins, v.Slug):
		return fmt.Errorf("%s is an agent of Codex itself, which this one would replace", v.Slug)
	case strings.TrimSpace(v.Description) == "":
		return fmt.Errorf("%s has no description, and Codex does not load an agent without one", v.Slug)
	}
	if body, err := storedBody(v); err == nil && len(v.Skills) == 0 && strings.TrimSpace(body) == "" {
		return fmt.Errorf("%s has no instructions, and Codex does not load an agent without them", v.Slug)
	}
	return nil
}

// RenderCodex is the .codex/agents/<slug>.toml text for a registry subagent: name, description and
// developer_instructions (the skills block, then the stored body). Codex names the agent after
// name, not after the file, and refuses a file with a key it does not know. The registry's model
// (a Claude alias) is left out, so the agent runs on the model of the session.
func RenderCodex(v View, mcpServer string) (string, error) {
	body, err := prepare(v, mcpServer)
	if err != nil {
		return "", err
	}
	if err := CodexRefusal(v); err != nil {
		return "", err
	}
	return "name = \"" + tomlEscape(v.Slug, false) + "\"\n" +
		"description = \"" + tomlEscape(v.Description, false) + "\"\n" +
		"developer_instructions = \"\"\"\n" + tomlEscape(skillsText(v, mcpServer)+body, true) + "\"\"\"\n", nil
}

// tomlEscape is s inside a TOML basic string, or a multi-line one, where line ends, tabs and
// quotes stay as they are, except a third quote in a row and one before the closing quotes.
func tomlEscape(s string, multiline bool) string {
	var b strings.Builder
	quotes := 0
	for i, r := range s {
		if r != '"' {
			quotes = 0
		}
		switch {
		case r == '"':
			quotes++
			if !multiline || quotes == 3 || i == len(s)-1 {
				b.WriteByte('\\')
				quotes = 0
			}
			b.WriteByte('"')
		case r == '\\':
			b.WriteString(`\\`)
		case multiline && (r == '\n' || r == '\t'):
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// codexFile is a file of RenderCodex: the description and the instructions, both still escaped.
var codexFile = regexp.MustCompile(`(?s)^name = "[^\n]*"\ndescription = "([^\n]*)"\ndeveloper_instructions = """\n(.*)"""\n$`)
