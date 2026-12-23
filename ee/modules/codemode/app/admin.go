// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain/typegen"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The results of importing one tool's contract.
const (
	// ImportReady: the server has the tool and the contract fits its installed input schema.
	ImportReady = "ready"
	// ImportStale: the contract was written for another input schema (a neighbouring version).
	ImportStale = "stale"
	// ImportNotFound: the server has no such tool. The contract is stored all the same.
	ImportNotFound = "not_found"
)

// ImportedTool is what importing a contract file did with one tool's contract.
type ImportedTool struct {
	Tool   string
	Result string // ImportReady, ImportStale or ImportNotFound
}

// ContractIssues refuses a contract file with every issue found in it (answered 422).
type ContractIssues struct{ Issues []domain.Issue }

func (e *ContractIssues) Error() string {
	return "the contract file has " + strconv.Itoa(len(e.Issues)) + " issues: " + formatIssues(e.Issues)
}

// EnableCommand enables a tool. The hashes are what the administrator saw; Paging is nil, "none"
// or a Paging object (JSON).
type EnableCommand struct {
	Server, Tool, ContractSHA256, InputSchemaSHA256 string
	ConfirmReadsOnly                                bool
	Paging                                          json.RawMessage
}

// ImportContracts replaces a server's contracts with those of a contract file (administrators
// only). A file with any issue is refused whole (ContractIssues) and nothing is written. A tool the
// server lacks, or whose input schema differs, is stored and reported.
func ImportContracts(ctx context.Context, d Deps, p Principal, server string, file []byte) ([]ImportedTool, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	views, err := d.Catalog.ListServerTools(ctx, p, server)
	if err != nil {
		return nil, err
	}
	pack, issues := domain.ParsePack(file)
	if len(issues) > 0 {
		return nil, &ContractIssues{Issues: issues}
	}
	// Each tool's object as the file has it: ParsePack has read every entry as an object, in order.
	var doc struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(file, &doc); err != nil || len(doc.Tools) != len(pack.Tools) {
		return nil, fmt.Errorf("codemode: the contract file's tools cannot be read again: %v", err)
	}
	inputs := make(map[string][]byte, len(views))
	for _, v := range views {
		inputs[v.Name] = v.InputSchema
	}
	now := d.Clock.Now()
	rows := make([]StoredContract, 0, len(pack.Tools))
	out := make([]ImportedTool, 0, len(pack.Tools))
	stale, notFound := 0, 0
	for i, c := range pack.Tools {
		row, err := storedContract(d.Digest, server, c.Tool, doc.Tools[i])
		if err != nil {
			return nil, err
		}
		row.PackName, row.PackVersion, row.ImportedBy, row.ImportedAt = pack.Name, pack.Version, p.UserID, now
		rows = append(rows, row)
		result, err := importResult(d.Digest, c, inputs)
		if err != nil {
			return nil, err
		}
		switch result {
		case ImportStale:
			stale++
		case ImportNotFound:
			notFound++
		}
		out = append(out, ImportedTool{Tool: c.Tool, Result: result})
	}
	fx := kernel.Effects{Audit: []kernel.AuditEntry{auditOf(p, "codemode.contract_import", server, map[string]any{
		"server": server, "pack": pack.Name, "version": pack.Version,
		"tools": len(rows), "stale": stale, "notFound": notFound,
	})}}
	if err := d.Registry.ReplaceContracts(ctx, server, rows, fx); err != nil {
		return nil, err
	}
	return out, nil
}

// storedContract is a tool's contract as it is stored: its canonical JSON and the hash of it.
func storedContract(dg Digester, server, tool string, raw json.RawMessage) (StoredContract, error) {
	canonical, err := domain.Canonical(raw)
	if err != nil {
		return StoredContract{}, err
	}
	sha, err := dg.DigestJSON(canonical)
	if err != nil {
		return StoredContract{}, err
	}
	return StoredContract{Server: server, Tool: tool, Contract: canonical, SHA256: sha}, nil
}

// importResult is how a contract fits the server's installed tools.
func importResult(dg Digester, c domain.Contract, inputs map[string][]byte) (string, error) {
	input, ok := inputs[c.Tool]
	if !ok {
		return ImportNotFound, nil
	}
	sha, err := dg.DigestJSON(input)
	if err != nil {
		return "", fmt.Errorf("codemode: the input schema of %s: %w", c.Tool, err)
	}
	if sha != c.InputSchemaSHA256 || len(c.CheckInput(input)) > 0 {
		return ImportStale, nil
	}
	return ImportReady, nil
}

// EnableTool enables a tool for scripts (administrators only), against the contract and input
// schema the administrator saw. Enabling a stale or violated tool is the administrator's
// confirmation; one without a contract cannot be enabled.
func EnableTool(ctx context.Context, d Deps, p Principal, c EnableCommand) (ToolStatus, error) {
	if err := requireAdmin(p); err != nil {
		return ToolStatus{}, err
	}
	tools, err := resolveTools(ctx, d, p, c.Server)
	if err != nil {
		return ToolStatus{}, err
	}
	t, ok := findTool(tools, c.Tool)
	if !ok {
		return ToolStatus{}, kernel.NewDomainError(CodeNotFound, fmt.Sprintf("tool %q of server %q not found", c.Tool, c.Server))
	}
	st := t.status
	switch {
	case st.Status == domain.StatusNoContract || t.unfit:
		return ToolStatus{}, kernel.NewDomainError(CodeInvalidState, "the tool cannot be enabled: "+st.Reason)
	case *st.ContractSHA256 != c.ContractSHA256 || st.InputSHA256 != c.InputSchemaSHA256:
		return ToolStatus{}, kernel.NewDomainError(CodeVersionConflict, "the contract or the input schema changed meanwhile: reload and try again")
	case (st.ReadOnlyHint == nil || !*st.ReadOnlyHint) && !c.ConfirmReadsOnly:
		return ToolStatus{}, kernel.NewDomainError(CodeInvalidConfirmation, "the server does not claim the tool only reads: confirm that it only reads")
	}
	paging, err := enablePaging(t, c.Paging)
	if err != nil {
		return ToolStatus{}, err
	}
	if err := checkFunctionNames(ctx, d, c.Server, c.Tool); err != nil {
		return ToolStatus{}, err
	}
	row := EnabledTool{
		Server: c.Server, Tool: c.Tool, ContractSHA256: c.ContractSHA256, InputSHA256: c.InputSchemaSHA256,
		Paging: paging, ConfirmedReadsOnly: c.ConfirmReadsOnly, EnabledBy: p.UserID, EnabledAt: d.Clock.Now(),
	}
	fx := kernel.Effects{Audit: []kernel.AuditEntry{auditOf(p, "codemode.tool_enable", c.Server+"."+c.Tool, map[string]any{
		"server": c.Server, "tool": c.Tool, "contractSha256": c.ContractSHA256, "inputSha256": c.InputSchemaSHA256,
		"previousState": string(st.Status), "confirmedReadsOnly": c.ConfirmReadsOnly,
	})}}
	if err := d.Registry.Enable(ctx, row, fx); err != nil {
		return ToolStatus{}, err
	}
	st.Status, st.Reason = domain.StatusEnabled, ""
	return st, nil
}

func findTool(tools []resolvedTool, name string) (resolvedTool, bool) {
	for _, t := range tools {
		if t.view.Name == name {
			return t, true
		}
	}
	return resolvedTool{}, false
}

// enablePaging checks the paging of an enable command and returns it as stored: nil for a pinned
// contract (which states its own), the canonical "none" or Paging object for an upstream one.
func enablePaging(t resolvedTool, raw json.RawMessage) (json.RawMessage, error) {
	if t.status.Source == domain.SourcePinned {
		if len(raw) != 0 {
			return nil, kernel.NewDomainError(CodeInvalidPaging, "a pinned contract states its own paging: omit paging")
		}
		return nil, nil
	}
	if len(raw) == 0 {
		return nil, kernel.NewDomainError(CodeInvalidPaging, `an upstream contract needs its paging: a paging object or "none"`)
	}
	pg, issues := domain.ParsePaging(raw, t.contract.Variants[0].OutputType)
	if len(issues) > 0 {
		return nil, kernel.NewDomainError(CodeInvalidPaging, "the paging: "+formatIssues(issues))
	}
	if pg != nil {
		// ParsePaging checks the pointers against the output; the arguments it names have to be
		// numeric arguments of the installed input schema.
		in, inIssues := domain.ParseSchema(t.view.InputSchema, domain.ModeInput)
		if len(inIssues) > 0 {
			return nil, kernel.NewDomainError(CodeInvalidPaging, "the tool's input schema: "+formatIssues(inIssues))
		}
		if issues := pg.Check(in, nil); len(issues) > 0 {
			return nil, kernel.NewDomainError(CodeInvalidPaging, "the paging: "+formatIssues(issues))
		}
	}
	return domain.Canonical(raw)
}

// functionNames are the functions a tool may define in the stubs: its own and its _all.
func functionNames(hash typegen.Hash, server, tool string) []string {
	fn := typegen.FunctionName(hash, server, tool)
	return []string{fn, typegen.AllFunctionName(hash, fn)}
}

// checkFunctionNames refuses a tool whose functions another enabled tool (of any server) defines.
func checkFunctionNames(ctx context.Context, d Deps, server, tool string) error {
	others, err := d.Registry.Enabled(ctx, "")
	if err != nil {
		return err
	}
	mine := map[string]bool{}
	for _, n := range functionNames(d.Digest.DigestBytes, server, tool) {
		mine[n] = true
	}
	for _, o := range others {
		if o.Server == server && o.Tool == tool {
			continue
		}
		for _, n := range functionNames(d.Digest.DigestBytes, o.Server, o.Tool) {
			if mine[n] {
				return kernel.NewDomainError(CodeExists, fmt.Sprintf(
					"function %s of %s.%s is also a function of %s.%s, which is enabled", n, server, tool, o.Server, o.Tool))
			}
		}
	}
	return nil
}

// DisableTool disables a tool (administrators only); not_found when it is not enabled.
func DisableTool(ctx context.Context, d Deps, p Principal, server, tool string) error {
	if err := requireAdmin(p); err != nil {
		return err
	}
	fx := kernel.Effects{Audit: []kernel.AuditEntry{auditOf(p, "codemode.tool_disable", server+"."+tool, map[string]any{
		"server": server, "tool": tool,
	})}}
	ok, err := d.Registry.Disable(ctx, server, tool, fx)
	if err != nil {
		return err
	}
	if !ok {
		return kernel.NewDomainError(CodeNotFound, fmt.Sprintf("tool %q of server %q is not enabled", tool, server))
	}
	return nil
}

// auditOf is one audit record of the acting person, handed to the registry with the change.
func auditOf(p Principal, action, target string, meta map[string]any) kernel.AuditEntry {
	actor, tgt := p.UserID, target
	return kernel.AuditEntry{ActorID: &actor, Action: action, Target: &tgt, Meta: meta}
}
