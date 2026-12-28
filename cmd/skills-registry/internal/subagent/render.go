package subagent

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// storedFrontmatter is the shape the registry stores (the frontmatter block, then the body):
// group 1 is the body.
var storedFrontmatter = regexp.MustCompile(`(?s)^---\n(?:.*?\n)?---(?:\n(.*))?$`)

// mcpServerName is an MCP server name as Claude Code accepts it in mcp__<name>__<tool>.
var mcpServerName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// bom is the UTF-8 byte order mark.
const bom = "\xef\xbb\xbf"

// Render is the .claude/agents/<slug>.md text for a registry subagent (spec §11.2): a frontmatter
// of name, description, tools (one comma-separated string; the MCP server's get_skill and
// search_skills appended when there are skills) and model (left out for inherit), encoded by the
// YAML library, never concatenated; then the skills block and the stored body.
func Render(v View, mcpServer string) (string, error) {
	body, err := prepare(v, mcpServer)
	if err != nil {
		return "", err
	}
	front := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	addScalar(front, "name", v.Slug)
	addScalar(front, "description", v.Description)
	if v.Tools != nil {
		tools := slices.Clone(v.Tools)
		if len(v.Skills) > 0 {
			for _, extra := range []string{"mcp__" + mcpServer + "__get_skill", "mcp__" + mcpServer + "__search_skills"} {
				if !slices.Contains(tools, extra) {
					tools = append(tools, extra)
				}
			}
		}
		addScalar(front, "tools", strings.Join(tools, ", "))
	}
	if v.Model != "inherit" {
		addScalar(front, "model", v.Model)
	}
	return assemble(front, v, mcpServer, body)
}

// prepare checks v and mcpServer and returns the stored body (after the frontmatter).
func prepare(v View, mcpServer string) (string, error) {
	if err := v.check(); err != nil {
		return "", err
	}
	if !mcpServerName.MatchString(mcpServer) {
		return "", fmt.Errorf(`invalid MCP server name "%s"`, mcpServer)
	}
	return storedBody(v)
}

// storedBody is the body of v's SUBAGENT.md.
func storedBody(v View) (string, error) {
	normalized := strings.ReplaceAll(strings.TrimPrefix(v.Content, bom), "\r\n", "\n")
	m := storedFrontmatter.FindStringSubmatch(normalized)
	if m == nil {
		return "", invalid("SUBAGENT.md has no frontmatter")
	}
	return m[1], nil
}

// addScalar appends key: value (a string) to a mapping node.
func addScalar(n *yaml.Node, key, value string) {
	n.Content = append(n.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
}

// assemble is the file: the encoded frontmatter, the skills block naming mcpServer, the body.
func assemble(front *yaml.Node, v View, mcpServer, body string) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(front); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return "---\n" + buf.String() + "---\n" + skillsText(v, mcpServer) + body, nil
}

// skillsText is the skills block: what to load, and from which MCP server; "" without skills.
func skillsText(v View, mcpServer string) string {
	if len(v.Skills) == 0 {
		return ""
	}
	quoted := make([]string, len(v.Skills))
	for i, s := range v.Skills {
		quoted[i] = "`" + s + "`"
	}
	return "Before starting, load each of these skills with the `get_skill` tool of the `" + mcpServer +
		"` MCP server and follow them: " + strings.Join(quoted, ", ") + ".\n" +
		"If a skill cannot be loaded, stop and report it instead of improvising.\n\n"
}
