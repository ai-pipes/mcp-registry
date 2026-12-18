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

// openCodeBuiltins are OpenCode's built-in permission keys (OpenCode docs, "Permissions", v1.19),
// in the order a restricted subagent denies the ones it does not list. question has no Claude
// Code equivalent here and is always denied.
var openCodeBuiltins = []string{
	"read", "edit", "glob", "grep", "list", "bash", "task", "todowrite", "webfetch", "websearch", "lsp", "skill", "question",
}

// openCodeMCPTools matches every MCP tool: OpenCode names one <server>_<tool> and matches
// permission keys as wildcards (docs: `"mymcp_*": "deny"`). It also matches the guards
// external_directory and doom_loop, which a restricted subagent therefore denies too.
const openCodeMCPTools = "*_*"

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
// description, mode: subagent and, when the subagent restricts its tools, a permission map; then
// the skills block and the stored body. OpenCode names the agent after the file, so there is no
// name, and it takes provider/model ids, so the registry's model (a Claude alias) is left out and
// OpenCode's configured model is used.
//
// The permission map only narrows: in Claude Code a tools list removes tools and the user's own
// permission prompts still apply, while an OpenCode agent's "allow" would approve without asking
// (an agent's rules come after the user's, the last matching one wins). So the built-in keys the
// subagent does not list are denied by name and the listed ones are left out (the user's rules
// decide); every MCP tool is denied with openCodeMCPTools and the listed ones are put back as
// "ask". The one exception, with skills: the MCP server's get_skill and search_skills are "allow",
// so that loading the subagent's skills never prompts (or blocks a headless run); they only read
// skills the token may already see.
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
		for _, k := range openCodeBuiltins {
			if !slices.Contains(keys, k) {
				addScalar(perm, k, "deny")
			}
		}
		addScalar(perm, openCodeMCPTools, "deny")
		skillTools := []string{mcpServer + "_get_skill", mcpServer + "_search_skills"}
		for _, k := range keys {
			switch {
			case slices.Contains(openCodeBuiltins, k):
			case len(v.Skills) > 0 && slices.Contains(skillTools, k):
				addScalar(perm, k, "allow")
			default:
				addScalar(perm, k, "ask")
			}
		}
		front.Content = append(front.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "permission"}, perm)
	}
	return assemble(front, v, mcpServer, body)
}
