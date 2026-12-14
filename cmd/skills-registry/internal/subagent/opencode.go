package subagent

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// openCodePermission is the OpenCode permission key of each Claude Code built-in tool a registry
// subagent may name (OpenCode docs, "Permissions" and "Tools", v1.19: the edit key gates write,
// edit and apply_patch; todowrite gates todowrite and todoread). A name not listed has no OpenCode
// equivalent and refuses the install.
var openCodePermission = map[string]string{
	"Read":      "read",
	"Write":     "edit",
	"Edit":      "edit",
	"MultiEdit": "edit",
	"Bash":      "bash",
	"Grep":      "grep",
	"Glob":      "glob",
	"LS":        "list",
	"WebFetch":  "webfetch",
	"WebSearch": "websearch",
	"Task":      "task",
	"Agent":     "task",
	"TodoWrite": "todowrite",
	"Skill":     "skill",
}

// openCodeReadDefaults are OpenCode's own read rules (agent.ts, v1.19: a .env file needs
// approval). An agent's rules come after the user's and the defaults and the last matching one
// wins, so a plain `read: allow` would also allow .env files without asking: read is allowed with
// these rules instead.
var openCodeReadDefaults = [][2]string{
	{"*", "allow"}, {"*.env", "ask"}, {"*.env.*", "ask"}, {"*.env.example", "allow"},
}

// OpenCodeTools is the OpenCode permission keys for a registry tools list, in order and without
// repeats: a built-in through openCodePermission, mcp__<server>__<tool> as <server>_<tool> (the
// name OpenCode gives an MCP tool), then, when the subagent has skills, the MCP server's get_skill
// and search_skills. A built-in without an OpenCode equivalent is an error naming it.
func OpenCodeTools(v View, mcpServer string) ([]string, error) {
	var keys []string
	add := func(k string) {
		if !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	for _, t := range v.Tools {
		if rest, ok := strings.CutPrefix(t, "mcp__"); ok {
			server, tool, _ := strings.Cut(rest, "__")
			add(server + "_" + tool)
			continue
		}
		k, ok := openCodePermission[t]
		if !ok {
			return nil, fmt.Errorf("tool %s has no OpenCode equivalent; subagent %s cannot be installed for opencode", t, v.Slug)
		}
		add(k)
	}
	if len(v.Skills) > 0 {
		add(mcpServer + "_get_skill")
		add(mcpServer + "_search_skills")
	}
	return keys, nil
}

// RenderOpenCode is the .opencode/agents/<slug>.md text for a registry subagent: a frontmatter of
// description, mode: subagent and, when the subagent restricts its tools, a permission map that
// denies every tool ("*" first: OpenCode applies the last matching rule) and allows the mapped
// ones (read with OpenCode's .env rules kept); then the skills block and the stored body. OpenCode
// names the agent after the file, so there is no name, and it takes provider/model ids, so the
// registry's model (a Claude alias) is left out and OpenCode's configured model is used.
func RenderOpenCode(v View, mcpServer string) (string, error) {
	body, err := prepare(v, mcpServer)
	if err != nil {
		return "", err
	}
	front := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	addScalar(front, "description", v.Description)
	addScalar(front, "mode", "subagent")
	if v.Tools != nil {
		keys, err := OpenCodeTools(v, mcpServer)
		if err != nil {
			return "", err
		}
		perm := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		addScalar(perm, "*", "deny")
		for _, k := range keys {
			if k != "read" {
				addScalar(perm, k, "allow")
				continue
			}
			rules := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			for _, r := range openCodeReadDefaults {
				addScalar(rules, r[0], r[1])
			}
			perm.Content = append(perm.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, rules)
		}
		front.Content = append(front.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "permission"}, perm)
	}
	return assemble(front, v, mcpServer, body)
}
