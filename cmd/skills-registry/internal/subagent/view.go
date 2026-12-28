// Package subagent renders a registry subagent as Claude Code's .claude/agents/<slug>.md,
// OpenCode's .opencode/agents/<slug>.md, Codex's .codex/agents/<slug>.toml or Cursor's
// .cursor/agents/<slug>.md and keeps the ownership manifest of an agents directory (spec 2026-10-31-subagents-design.md §11).
package subagent

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
)

// View is a subagent's published version as the CLI renders it.
type View struct {
	Slug, Description, Model, Content string   // Content = SUBAGENT.md as stored
	Tools                             []string // nil = inherit all tools; never empty
	Skills                            []string
	Version                           int
}

// The registry's patterns (internal/modules/artifacts/domain/kind_subagent.go and the slug rule).
var (
	builtinToolName = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	mcpToolName     = regexp.MustCompile(`^mcp__[A-Za-z0-9_-]+__[A-Za-z0-9_-]+$`)
	models          = []string{"inherit", "sonnet", "opus", "haiku"}
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("invalid subagent from the registry: "+format, args...)
}

// ViewFrom is the current version of a subagent from GET /api/artifacts/subagent/{slug}.
func ViewFrom(a *registry.Artifact) (View, error) {
	if a.Current == nil || a.Current.Number == nil {
		return View{}, fmt.Errorf("subagent %s has no published version", a.Slug)
	}
	if a.Entry == nil {
		return View{}, invalid("no SUBAGENT.md")
	}
	f := a.Current.Fields
	raw, ok := f["tools"]
	if !ok {
		return View{}, invalid("no tools")
	}
	var tools []string
	if raw != nil {
		list, err := stringList(raw, "tools")
		if err != nil {
			return View{}, err
		}
		tools = list
	}
	model, ok := f["model"].(string)
	if !ok {
		return View{}, invalid("model must be a string")
	}
	skills, err := stringList(f["skills"], "skills")
	if err != nil {
		return View{}, err
	}
	v := View{
		Slug:        a.Slug,
		Description: a.Current.Description,
		Model:       model,
		Content:     a.Entry.Content,
		Tools:       tools,
		Skills:      skills,
		Version:     *a.Current.Number,
	}
	return v, v.check()
}

// stringList reads a JSON list of strings.
func stringList(raw any, field string) ([]string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, invalid("%s must be a list of strings", field)
	}
	list := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, invalid("%s must be a list of strings", field)
		}
		list = append(list, s)
	}
	return list, nil
}

// check holds the view to the registry's rules before anything is rendered from it.
func (v View) check() error {
	if !kit.IsSlug(v.Slug) {
		return invalid(`slug "%s"`, v.Slug)
	}
	if !slices.Contains(models, v.Model) {
		return invalid(`model "%s"`, v.Model)
	}
	if v.Tools != nil && len(v.Tools) == 0 {
		return invalid("empty tools list")
	}
	for _, t := range v.Tools {
		if !builtinToolName.MatchString(t) && !mcpToolName.MatchString(t) {
			return invalid(`tool "%s"`, t)
		}
	}
	for _, s := range v.Skills {
		if !kit.IsSlug(s) {
			return invalid(`skill slug "%s"`, s)
		}
	}
	return nil
}
