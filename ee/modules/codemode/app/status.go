// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain/typegen"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// The codes of the errors the admin use cases answer with (besides ContractIssues and the
// catalog's own not_found for an unknown server).
const (
	CodeForbidden           = "forbidden"
	CodeNotFound            = "not_found"
	CodeInvalidState        = "invalid_state"
	CodeVersionConflict     = "version_conflict"
	CodeInvalidConfirmation = "invalid_confirmation"
	CodeInvalidPaging       = "invalid_paging"
	CodeExists              = "exists"
)

// ToolStatus is one tool of a server as the administrator sees it for code mode (design 11).
type ToolStatus struct {
	Server, Tool, Function string
	Source                 domain.Source
	Status                 domain.ToolStatus
	// Reason says why no_contract, stale or violated; "" otherwise.
	Reason string
	// ReadOnlyHint is the server's claim, nil when it makes none.
	ReadOnlyHint *bool
	// ContractSHA256 is the current contract's hash, nil without one.
	ContractSHA256 *string
	// InputSHA256 is the hash of the installed input schema.
	InputSHA256 string
	Checks      catalog.ToolChecks
}

// ListTools is the code mode status of every tool of a server (administrators only).
func ListTools(ctx context.Context, d Deps, p Principal, server string) ([]ToolStatus, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	tools, err := resolveTools(ctx, d, p, server)
	if err != nil {
		return nil, err
	}
	out := make([]ToolStatus, len(tools))
	for i, t := range tools {
		out[i] = t.status
	}
	return out, nil
}

// Stubs are the stubs of a server's enabled and ready tools (administrators only), to read before
// enabling: the text a script of those tools would be checked against.
func Stubs(ctx context.Context, d Deps, p Principal, server string) (string, error) {
	if err := requireAdmin(p); err != nil {
		return "", err
	}
	tools, err := resolveTools(ctx, d, p, server)
	if err != nil {
		return "", err
	}
	var gen []typegen.Tool
	keys := []string{}
	for _, t := range tools {
		if t.status.Status != domain.StatusEnabled && t.status.Status != domain.StatusReady {
			continue
		}
		c, err := t.callContract()
		if err != nil {
			return "", err
		}
		gen = append(gen, typegen.Tool{Server: server, InputSchema: t.view.InputSchema, Contract: c})
		keys = append(keys, stubsKey(server, t.view.Name, *t.status.ContractSHA256))
	}
	digest, err := stubsDigest(d.Digest, keys)
	if err != nil {
		return "", err
	}
	out, _ := typegen.Generate(gen, digest, d.Digest.DigestBytes)
	return out.Stubs, nil
}

// stubsKey is a tool's entry in the stubs digest.
func stubsKey(server, tool, contractSHA256 string) string {
	return server + "." + tool + ":" + contractSHA256
}

// stubsDigest is the digest the stubs' header names: DigestJSON of the JSON array of the tools'
// stubsKey, sorted. It depends on the set of tools and their contracts only. (Design 6 names the
// digest of the canonical contracts; the contracts' own hashes stand for them here.)
func stubsDigest(dg Digester, keys []string) (string, error) {
	sorted := append([]string{}, keys...)
	sort.Strings(sorted)
	raw, err := json.Marshal(sorted)
	if err != nil {
		return "", err
	}
	return dg.DigestJSON(raw)
}

// resolvedTool is a tool of the catalog with its contract and its enablement.
type resolvedTool struct {
	view   catalog.ToolView
	status ToolStatus
	// contract is the current contract (zero without one); an upstream one without paging.
	contract domain.Contract
	enabled  *EnabledTool
	// unfit is true for a pinned contract that does not fit the installed input schema (a when or
	// a paging argument it lacks): stale whatever the hashes say, and it cannot be enabled.
	unfit bool
}

// callContract is the contract a call of the tool goes by: an upstream contract gets the paging
// stated when it was enabled.
func (t resolvedTool) callContract() (domain.Contract, error) {
	c := t.contract
	// The paging was stated for the contract enabled then: a row of another contract (the upstream
	// output schema changed since) says nothing about this one.
	if t.status.Source != domain.SourceUpstream || t.enabled == nil || len(t.enabled.Paging) == 0 ||
		t.enabled.ContractSHA256 != *t.status.ContractSHA256 {
		return c, nil
	}
	v := c.Variants[0]
	pg, issues := domain.ParsePaging(t.enabled.Paging, v.OutputType)
	if len(issues) > 0 {
		return domain.Contract{}, fmt.Errorf("codemode: the stored paging of %s.%s: %s", t.view.Server, t.view.Name, formatIssues(issues))
	}
	v.Paging = pg
	c.Variants = []domain.Variant{v}
	return c, nil
}

// resolveTools reads a server's tools from the catalog and their contracts and enablements from
// the registry, and works out each one's status.
func resolveTools(ctx context.Context, d Deps, p Principal, server string) ([]resolvedTool, error) {
	views, err := d.Catalog.ListServerTools(ctx, p, server)
	if err != nil {
		return nil, err
	}
	stored, err := d.Registry.Contracts(ctx, server)
	if err != nil {
		return nil, err
	}
	contracts := make(map[string]*StoredContract, len(stored))
	for i := range stored {
		contracts[stored[i].Tool] = &stored[i]
	}
	rows, err := d.Registry.Enabled(ctx, server)
	if err != nil {
		return nil, err
	}
	enabled := make(map[string]*EnabledTool, len(rows))
	for i := range rows {
		enabled[rows[i].Tool] = &rows[i]
	}
	now := d.Clock.Now()
	out := make([]resolvedTool, 0, len(views))
	for _, v := range views {
		t, err := resolveTool(d.Digest, server, v, contracts[v.Name], enabled[v.Name], now)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// resolveTool works out one tool's source, contract and status. A pinned contract wins; then the
// upstream output schema when it makes a usable contract; otherwise there is none.
func resolveTool(dg Digester, server string, v catalog.ToolView, stored *StoredContract, en *EnabledTool, now time.Time) (resolvedTool, error) {
	inputSHA, err := dg.DigestJSON(v.InputSchema)
	if err != nil {
		return resolvedTool{}, fmt.Errorf("codemode: the input schema of %s.%s: %w", server, v.Name, err)
	}
	t := resolvedTool{view: v, enabled: en}
	in := domain.StateInput{InstalledInputSHA256: inputSHA, Now: now}
	reason := ""
	switch {
	case stored != nil:
		c, issues := domain.ParseContract(stored.Contract)
		if len(issues) > 0 {
			return resolvedTool{}, fmt.Errorf("codemode: the stored contract of %s.%s: %s", server, v.Name, formatIssues(issues))
		}
		t.contract = c
		// The stored hash: the contract is jsonb, its bytes are not kept.
		in.Source, in.ContractSHA256, in.ContractInputSHA256 = domain.SourcePinned, stored.SHA256, c.InputSchemaSHA256
		if unfit := c.CheckInput(v.InputSchema); len(unfit) > 0 {
			t.unfit, reason = true, "the contract does not fit the installed input schema: "+formatIssues(unfit)
		}
	case v.OutputSchema != nil:
		c, issues := domain.UpstreamContract(v.Name, inputSHA, v.OutputSchema, nil)
		if len(issues) > 0 {
			reason = upstreamReason(issues[0])
			break
		}
		sha, err := dg.DigestJSON(v.OutputSchema)
		if err != nil {
			return resolvedTool{}, err
		}
		t.contract = c
		in.Source, in.ContractSHA256, in.ContractInputSHA256 = domain.SourceUpstream, sha, inputSHA
	}
	if en != nil {
		in.Enabled = &domain.Enablement{
			ContractSHA256: en.ContractSHA256, InputSHA256: en.InputSHA256, Violated: en.ViolatedAt != nil,
			ConfirmedReadsOnly: en.ConfirmedReadsOnly,
		}
	}
	in.ClaimsReadOnly = v.Annotations.ReadOnlyHint != nil && *v.Annotations.ReadOnlyHint
	status, why := domain.StatusOf(in)
	switch {
	case t.unfit:
		status = domain.StatusStale
	case reason == "":
		reason = why
	}
	t.status = ToolStatus{
		Server: server, Tool: v.Name, Function: typegen.FunctionName(dg.DigestBytes, server, v.Name),
		Source: in.Source, Status: status, Reason: reason,
		ReadOnlyHint: v.Annotations.ReadOnlyHint, InputSHA256: inputSHA, Checks: v.Checks,
	}
	if in.ContractSHA256 != "" {
		sha := in.ContractSHA256
		t.status.ContractSHA256 = &sha
	}
	return t, nil
}

// upstreamReason says why a tool's own output schema makes no usable contract.
func upstreamReason(is domain.Issue) string {
	reason := "the output schema cannot be used: " + is.Reason
	if at := strings.TrimPrefix(is.Pointer, "/variants/0/output"); at != "" {
		reason += " (at " + at + ")"
	}
	return reason
}

// formatIssues is issues as one line: "<pointer>: <reason>; ...".
func formatIssues(issues []domain.Issue) string {
	parts := make([]string, len(issues))
	for i, is := range issues {
		parts[i] = is.Reason
		if is.Pointer != "" {
			parts[i] = is.Pointer + ": " + is.Reason
		}
	}
	return strings.Join(parts, "; ")
}

// RequireAdmin refuses anyone but an administrator (CodeForbidden), as every admin use case does:
// for a handler that must refuse before it reads a request's body.
func RequireAdmin(p Principal) error { return requireAdmin(p) }

// requireAdmin refuses anyone but an administrator.
func requireAdmin(p Principal) error {
	if p.Role == identity.RoleAdmin {
		return nil
	}
	return kernel.NewDomainError(CodeForbidden, "administrators only")
}
