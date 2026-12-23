// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain/typegen"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
)

// ErrNotLicensed refuses describe_functions and execute_code while the licence does not count or
// does not list code_mode.
var ErrNotLicensed = errors.New("codemode: not licensed")

// The reasons a tool is unavailable to scripts (design 7.1).
const (
	// ReasonNotFound: no such tool, or one the person may not see (the same answer, as describe_tool).
	ReasonNotFound = "not_found"
	// ReasonNoContract: the tool has no contract.
	ReasonNoContract = "no_contract"
	// ReasonNotEnabled: an administrator has not enabled it, or its stubs collide with another's.
	ReasonNotEnabled = "not_enabled"
	ReasonStale      = "stale"
	ReasonViolated   = "violated"
)

// Unavailable is a tool a script cannot call, and why.
type Unavailable struct{ Tool, Reason string }

// Described is the stubs of the tools a script may call and the tools it may not.
type Described struct {
	Stubs       string
	Unavailable []Unavailable
}

// DescribeFunctions is the stubs of the tools refs names that the person may call from a script
// now, and why each other one is unavailable, in the order of refs. The http layer checks there are
// 1 to domain.MaxDescribeTools refs.
func DescribeFunctions(ctx context.Context, d Deps, p Principal, refs []string) (Described, error) {
	if !d.Licensed() {
		return Described{}, ErrNotLicensed
	}
	reg := newRegistryView(d)
	now := d.Clock.Now()
	out := Described{Unavailable: []Unavailable{}}
	var callable []resolvedTool
	asked := map[string]string{} // "<server>.<tool>" -> the ref as given
	for _, ref := range refs {
		view, ok, err := visibleTool(ctx, d, p, ref)
		if err != nil {
			return Described{}, err
		}
		if !ok {
			out.Unavailable = append(out.Unavailable, Unavailable{Tool: ref, Reason: ReasonNotFound})
			continue
		}
		owner := view.Server + "." + view.Name
		if _, seen := asked[owner]; seen {
			continue
		}
		asked[owner] = ref
		t, err := reg.resolve(ctx, view, now)
		if err != nil {
			return Described{}, err
		}
		if t.status.Status != domain.StatusEnabled {
			out.Unavailable = append(out.Unavailable, Unavailable{Tool: ref, Reason: unavailableReason(t.status.Status)})
			continue
		}
		callable = append(callable, t)
	}
	gen, left, err := generate(d, callable)
	if err != nil {
		return Described{}, err
	}
	for _, t := range callable {
		if owner := t.view.Server + "." + t.view.Name; left[owner] {
			out.Unavailable = append(out.Unavailable, Unavailable{Tool: asked[owner], Reason: ReasonNotEnabled})
		}
	}
	out.Stubs = gen.Stubs
	return out, nil
}

// unavailableReason is the reason a tool in status s (not enabled) is given.
func unavailableReason(s domain.ToolStatus) string {
	switch s {
	case domain.StatusNoContract:
		return ReasonNoContract
	case domain.StatusStale:
		return ReasonStale
	case domain.StatusViolated:
		return ReasonViolated
	}
	return ReasonNotEnabled
}

// visibleTool is the tool ref names when the person may use it now. One they may not see, one
// that does not exist and a malformed ref are all false, with no error, as describe_tool answers.
func visibleTool(ctx context.Context, d Deps, p Principal, ref string) (catalog.ToolView, bool, error) {
	view, err := d.Catalog.GetToolFor(ctx, p, ref)
	if err != nil {
		if de, ok := kernel.AsDomainError(err); ok && (de.Code == catalog.CodeNotFound || de.Code == catalog.CodeInvalidToolRef) {
			return catalog.ToolView{}, false, nil
		}
		return catalog.ToolView{}, false, err
	}
	return view, true, nil
}

// registryView reads each server's contracts and enablements once for one use case.
type registryView struct {
	d         Deps
	contracts map[string]map[string]*StoredContract // by server, by tool
	enabled   map[string]map[string]*EnabledTool    // by server, by tool
}

func newRegistryView(d Deps) *registryView {
	return &registryView{
		d:         d,
		contracts: map[string]map[string]*StoredContract{},
		enabled:   map[string]map[string]*EnabledTool{},
	}
}

// setEnabled takes the enablements of every server, read at once (Registry.Enabled("")).
func (r *registryView) setEnabled(rows []EnabledTool) {
	for i := range rows {
		byTool, ok := r.enabled[rows[i].Server]
		if !ok {
			byTool = map[string]*EnabledTool{}
			r.enabled[rows[i].Server] = byTool
		}
		byTool[rows[i].Tool] = &rows[i]
	}
}

// resolve is a tool's status as the administrator's list shows it (resolveTool).
func (r *registryView) resolve(ctx context.Context, view catalog.ToolView, now time.Time) (resolvedTool, error) {
	server := view.Server
	contracts, ok := r.contracts[server]
	if !ok {
		rows, err := r.d.Registry.Contracts(ctx, server)
		if err != nil {
			return resolvedTool{}, err
		}
		contracts = make(map[string]*StoredContract, len(rows))
		for i := range rows {
			contracts[rows[i].Tool] = &rows[i]
		}
		r.contracts[server] = contracts
	}
	enabled, ok := r.enabled[server]
	if !ok {
		rows, err := r.d.Registry.Enabled(ctx, server)
		if err != nil {
			return resolvedTool{}, err
		}
		r.setEnabled(rows)
		if enabled = r.enabled[server]; enabled == nil {
			enabled = map[string]*EnabledTool{}
			r.enabled[server] = enabled
		}
	}
	return resolveTool(r.d.Digest, server, view, contracts[view.Name], enabled[view.Name], now)
}

// generate writes the stubs of tools, with the header of Stubs (stubsDigest). left are the tools
// ("<server>.<tool>") the generator left out, a collision or a refusal of their own; each is
// logged by name.
func generate(d Deps, tools []resolvedTool) (typegen.Output, map[string]bool, error) {
	gen := make([]typegen.Tool, 0, len(tools))
	keys := make([]string, 0, len(tools))
	for _, t := range tools {
		c, err := t.callContract()
		if err != nil {
			return typegen.Output{}, nil, err
		}
		gen = append(gen, typegen.Tool{Server: t.view.Server, InputSchema: t.view.InputSchema, Contract: c})
		keys = append(keys, stubsKey(t.view.Server, t.view.Name, *t.status.ContractSHA256))
	}
	digest, err := stubsDigest(d.Digest, keys)
	if err != nil {
		return typegen.Output{}, nil, err
	}
	out, collisions := typegen.Generate(gen, digest, d.Digest.DigestBytes)
	left := map[string]bool{}
	for _, c := range collisions {
		for _, owner := range c.Tools {
			left[owner] = true
		}
		d.Logger.Warn("codemode: tool left out of the stubs", "tools", c.Tools, "name", c.Name, "reason", "collision")
	}
	for _, r := range out.Refused {
		left[r.Tool] = true
		d.Logger.Warn("codemode: tool left out of the stubs", "tools", []string{r.Tool}, "reason", r.Reason)
	}
	return out, left, nil
}
