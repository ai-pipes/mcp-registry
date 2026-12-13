package domain

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
)

const (
	maxSubagentEntryBytes = 65536
	maxSubagentSkills     = 20
)

var (
	subagentModels  = []string{"inherit", "sonnet", "opus", "haiku"}
	subagentKeys    = map[string]bool{"name": true, "description": true, "tools": true, "model": true, "skills": true}
	builtinToolName = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	mcpToolName     = regexp.MustCompile(`^mcp__[A-Za-z0-9_-]+__[A-Za-z0-9_-]+$`)
)

var subagentSpec = KindSpec{
	Kind:          KindSubagent,
	EntryFile:     "SUBAGENT.md",
	MaxEntryBytes: maxSubagentEntryBytes,
	Parse:         parseSubagent,
}

// stringList reads a YAML list (decoded as []any) of unique strings; field names it in errors.
func stringList(v any, field string) ([]string, error) {
	items, ok := v.([]any)
	if !ok {
		return nil, invalidFrontmatter(fmt.Sprintf(`frontmatter %q must be a list of strings`, field))
	}
	list := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, invalidFrontmatter(fmt.Sprintf(`frontmatter %q must be a list of strings`, field))
		}
		if slices.Contains(list, s) {
			return nil, invalidFrontmatter(fmt.Sprintf(`frontmatter %q has duplicates`, field))
		}
		list = append(list, s)
	}
	return list, nil
}

// parseSubagent checks the SUBAGENT.md frontmatter: only the known keys; tools absent = inherit
// all (nil), present = non-empty; model defaults to inherit; skills are valid slugs.
func parseSubagent(data map[string]any) (Parsed, error) {
	var unknown []string
	for k := range data {
		if !subagentKeys[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return Parsed{}, invalidFrontmatter(fmt.Sprintf("unknown frontmatter key %q", unknown[0]))
	}
	name, description, err := ParseNameAndDescription(data)
	if err != nil {
		return Parsed{}, err
	}

	var tools []string
	if raw, present := data["tools"]; present {
		if tools, err = stringList(raw, "tools"); err != nil {
			return Parsed{}, err
		}
		if len(tools) == 0 {
			return Parsed{}, invalidFrontmatter(`frontmatter "tools" must not be empty`)
		}
		for _, t := range tools {
			if !builtinToolName.MatchString(t) && !mcpToolName.MatchString(t) {
				return Parsed{}, invalidFrontmatter(fmt.Sprintf(`frontmatter "tools" has an invalid tool name %q`, t))
			}
		}
	}

	model := "inherit"
	if raw, present := data["model"]; present {
		m, ok := raw.(string)
		if !ok || !slices.Contains(subagentModels, m) {
			return Parsed{}, invalidFrontmatter(`frontmatter "model" must be one of inherit, sonnet, opus, haiku`)
		}
		model = m
	}

	skills := []string{}
	if raw, present := data["skills"]; present {
		if skills, err = stringList(raw, "skills"); err != nil {
			return Parsed{}, err
		}
		if len(skills) > maxSubagentSkills {
			return Parsed{}, invalidFrontmatter(fmt.Sprintf(`frontmatter "skills" has more than %d entries`, maxSubagentSkills))
		}
		for _, s := range skills {
			if _, err := ParseSlug(s); err != nil {
				return Parsed{}, invalidFrontmatter(fmt.Sprintf(`frontmatter "skills" has an invalid slug %q`, s))
			}
		}
	}

	return Parsed{
		Name:        name,
		Description: description,
		Fields:      map[string]any{"tools": tools, "model": model, "skills": skills},
	}, nil
}
