package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// SetToolHiddenCommand hides or unhides a tool by its reference.
type SetToolHiddenCommand struct {
	Principal Principal
	Ref       string
	Hidden    bool
}

// SetToolHidden is for admins only. A malformed ref is invalid_tool_ref; an unknown tool, or one the
// upstream no longer offers, is not_found `tool "<ref>" not found` (also for an unknown server).
// Only a real change is saved, with its tools_changed event in the same write, and audited as
// tool.hide / tool.unhide (target: the ref).
func SetToolHidden(ctx context.Context, deps Deps, cmd SetToolHiddenCommand) error {
	if err := requireAdmin(cmd.Principal); err != nil {
		return err
	}
	server, name, err := domain.ParseToolRef(cmd.Ref)
	if err != nil {
		return err
	}
	tool, err := deps.Tools.Find(ctx, server, name)
	if err != nil {
		return err
	}
	if tool == nil {
		return toolNotFound(cmd.Ref)
	}
	changed, err := tool.SetHidden(cmd.Hidden, deps.Clock.Now())
	if err != nil || !changed {
		return err
	}
	return deps.Tools.Save(ctx, tool, kernel.Effects{Events: tool.PullEvents(), Audit: []kernel.AuditEntry{auditOf(cmd.Principal, hideAction(cmd.Hidden), tool.Ref(), nil)}})
}

// SetToolsAccessCommand gives several tools of one server the same access rule. A nil Access, or one
// open to all, removes the rules: the server's access applies again.
type SetToolsAccessCommand struct {
	Principal Principal
	Server    string
	Tools     []string // names, not refs
	Access    *domain.Access
}

// SetToolsAccess is for admins only. The rule is judged like a server's access (invalid_access, every
// named person must exist). One transaction: an unknown server or tool, or a tool the upstream no
// longer offers, is not_found and changes nothing. Each tool whose rule really changed is audited as
// tool.access {from, to} (target: the ref).
func SetToolsAccess(ctx context.Context, deps Deps, cmd SetToolsAccessCommand) error {
	if err := requireAdmin(cmd.Principal); err != nil {
		return err
	}
	rule, err := domain.ParseToolRule(cmd.Access)
	if err != nil {
		return err
	}
	if rule != nil {
		if err := checkPeople(ctx, deps, *rule, domain.Access{}); err != nil {
			return err
		}
	}
	return deps.Tools.EditTools(ctx, cmd.Server, distinct(cmd.Tools), func(tools []*domain.Tool) ([]*domain.Tool, kernel.Effects, error) {
		var changed []*domain.Tool
		var eff kernel.Effects
		for _, t := range tools {
			from := t.Access()
			ok, err := t.SetAccess(rule)
			if err != nil {
				return nil, kernel.Effects{}, err
			}
			if ok {
				changed = append(changed, t)
				eff.Audit = append(eff.Audit, auditOf(cmd.Principal, "tool.access", t.Ref(), map[string]any{
					"from": domain.AuditToolRule(from), "to": domain.AuditToolRule(rule),
				}))
			}
		}
		return changed, eff, nil
	})
}

// SetToolsHiddenCommand hides or unhides several tools of one server.
type SetToolsHiddenCommand struct {
	Principal Principal
	Server    string
	Tools     []string // names, not refs
	Hidden    bool
}

// SetToolsHidden is SetToolHidden for several tools in one transaction: an unknown server or tool, or
// one the upstream no longer offers, is not_found and changes nothing. The really changed tools share
// one tools_changed event; each is audited as tool.hide / tool.unhide.
func SetToolsHidden(ctx context.Context, deps Deps, cmd SetToolsHiddenCommand) error {
	if err := requireAdmin(cmd.Principal); err != nil {
		return err
	}
	return deps.Tools.EditTools(ctx, cmd.Server, distinct(cmd.Tools), func(tools []*domain.Tool) ([]*domain.Tool, kernel.Effects, error) {
		var changed []*domain.Tool
		var refs []string
		var eff kernel.Effects
		for _, t := range tools {
			ok, err := t.SetHidden(cmd.Hidden, deps.Clock.Now())
			if err != nil {
				return nil, kernel.Effects{}, err
			}
			if ok {
				changed, refs = append(changed, t), append(refs, t.Ref())
				eff.Audit = append(eff.Audit, auditOf(cmd.Principal, hideAction(cmd.Hidden), t.Ref(), nil))
			}
		}
		if len(refs) > 0 {
			eff.Events = []kernel.Event{domain.ToolsChangedEvent(cmd.Server, refs)}
		}
		return changed, eff, nil
	})
}

func hideAction(hidden bool) string {
	if hidden {
		return "tool.hide"
	}
	return "tool.unhide"
}

// distinct keeps the first of every name, in order.
func distinct(names []string) []string {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}
