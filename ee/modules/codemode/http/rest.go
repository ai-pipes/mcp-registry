// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The paths of the admin API (design 11).
const (
	toolsPath     = "/api/codemode/tools"
	contractsPath = "/api/codemode/contracts/{server}"
	stubsPath     = "/api/codemode/stubs"
	toolPath      = "/api/codemode/tools/{server}/{tool}"
	runsPath      = "/api/codemode/runs"
)

// The run log's page size: the default and the most one page holds (the call log's).
const (
	defaultRunsLimit = 100
	maxRunsLimit     = 500
)

// maxServerSlug bounds the server query parameter.
const maxServerSlug = 200

// rest serves the admin API.
type rest struct {
	d         app.Deps
	principal func(*http.Request) (identity.Principal, bool)
}

// Routes are the admin API of design 11. They expect RequireSession, RequireAdmin and the
// licence's gate on the prefix; the use cases refuse anyone but an administrator again.
func Routes(d app.Deps) []httpx.Route { return routes(d, identity.PrincipalOf) }

func routes(d app.Deps, principal func(*http.Request) (identity.Principal, bool)) []httpx.Route {
	h := &rest{d: d, principal: principal}
	return []httpx.Route{
		{Method: http.MethodGet, Path: toolsPath, Handler: h.as(h.listTools)},
		{Method: http.MethodPut, Path: contractsPath, Handler: h.as(h.importContracts)},
		{Method: http.MethodGet, Path: stubsPath, Handler: h.as(h.stubs)},
		{Method: http.MethodPut, Path: toolPath, Handler: h.as(h.enable)},
		{Method: http.MethodDelete, Path: toolPath, Handler: h.as(h.disable)},
		{Method: http.MethodGet, Path: runsPath, Handler: h.as(h.listRuns)},
		{Method: http.MethodGet, Path: settingsPath, Handler: h.as(h.getSettings)},
		{Method: http.MethodPut, Path: settingsPath, Handler: h.as(h.putSettings)},
	}
}

// as is a handler of the request's principal; without one, 401 (the guards answer first).
func (h *rest) as(serve func(w http.ResponseWriter, r *http.Request, p identity.Principal)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := h.principal(r)
		if !ok {
			httpx.WriteError(w, "unauthenticated", "sign in required")
			return
		}
		serve(w, r, p)
	})
}

// writeJSON answers v as JSON, <, > and & unescaped (as the core's REST handlers write it).
func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		httpx.WriteError(w, "internal", "Internal error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

// serverQuery is the required server query parameter.
func serverQuery(r *http.Request) (string, error) {
	var f httpx.Fields
	server := f.String("server", httpx.QueryValues(r.URL.RawQuery).Get("server"), 1, maxServerSlug)
	return server, f.Err()
}

// checksJSON is the content checks' findings as the catalog's admin API writes them.
type checksJSON struct {
	High     int           `json:"high"`
	Warnings int           `json:"warnings"`
	Findings []findingJSON `json:"findings"`
}

type findingJSON struct {
	Rule        string `json:"rule"`
	Severity    string `json:"severity"`
	Path        string `json:"path"`
	Line        *int   `json:"line"`
	Description string `json:"description"`
}

// toolStatusJSON is ToolStatus of design 11, plus the installed input schema's hash (what enabling
// sends back) and the content checks (absent when they found nothing).
type toolStatusJSON struct {
	Server            string            `json:"server"`
	Tool              string            `json:"tool"`
	Function          string            `json:"function"`
	Source            *domain.Source    `json:"source"`
	Status            domain.ToolStatus `json:"state"`
	Reason            string            `json:"reason,omitempty"`
	ReadOnlyHint      *bool             `json:"readOnlyHint"`
	ContractSHA256    *string           `json:"contractSha256"`
	InputSchemaSHA256 string            `json:"inputSchemaSha256"`
	Checks            *checksJSON       `json:"checks,omitempty"`
}

func toolStatusOf(s app.ToolStatus) toolStatusJSON {
	out := toolStatusJSON{
		Server: s.Server, Tool: s.Tool, Function: s.Function, Status: s.Status, Reason: s.Reason,
		ReadOnlyHint: s.ReadOnlyHint, ContractSHA256: s.ContractSHA256, InputSchemaSHA256: s.InputSHA256,
	}
	if s.Source != domain.SourceNone {
		src := s.Source
		out.Source = &src
	}
	if c := s.Checks; c.High+c.Warnings > 0 {
		out.Checks = &checksJSON{High: c.High, Warnings: c.Warnings, Findings: make([]findingJSON, 0, len(c.Findings))}
		for _, f := range c.Findings {
			out.Checks.Findings = append(out.Checks.Findings, findingJSON{Rule: f.Rule, Severity: f.Severity, Path: f.Field, Description: f.Description})
		}
	}
	return out
}

// listTools is GET /api/codemode/tools?server=: every tool of the server.
func (h *rest) listTools(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	server, err := serverQuery(r)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	got, err := app.ListTools(r.Context(), h.d, p, server)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]toolStatusJSON, 0, len(got))
	for _, s := range got {
		out = append(out, toolStatusOf(s))
	}
	writeJSON(w, http.StatusOK, out)
}

type importedJSON struct {
	Tool   string `json:"tool"`
	Result string `json:"result"`
}

type issueJSON struct {
	Pointer string `json:"pointer"`
	Reason  string `json:"reason"`
}

// contractErrorJSON is the 422 of a refused contract file: every issue.
type contractErrorJSON struct {
	Error struct {
		// Kind is the error's code (a field named Code would read as a secret to the archtest).
		Kind    string      `json:"code"`
		Message string      `json:"message"`
		Issues  []issueJSON `json:"issues"`
	} `json:"error"`
}

// codeInvalidContract is the 422 of a contract file with issues.
const codeInvalidContract = "invalid_contract"

// importContracts is PUT /api/codemode/contracts/{server}: the body is a ContractFile (at most the
// REST body limit, 1 MiB).
func (h *rest) importContracts(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	file, err := io.ReadAll(r.Body)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	got, err := app.ImportContracts(r.Context(), h.d, p, httpx.PathParam(r, "server"), file)
	var issues *app.ContractIssues
	if errors.As(err, &issues) {
		var body contractErrorJSON
		body.Error.Kind, body.Error.Message = codeInvalidContract, issues.Error()
		body.Error.Issues = make([]issueJSON, 0, len(issues.Issues))
		for _, is := range issues.Issues {
			body.Error.Issues = append(body.Error.Issues, issueJSON{is.Pointer, is.Reason})
		}
		writeJSON(w, http.StatusUnprocessableEntity, body)
		return
	}
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]importedJSON, 0, len(got))
	for _, t := range got {
		out = append(out, importedJSON{t.Tool, t.Result})
	}
	writeJSON(w, http.StatusOK, struct {
		Tools []importedJSON `json:"tools"`
	}{out})
}

// stubs is GET /api/codemode/stubs?server=: the stubs as plain text.
func (h *rest) stubs(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	server, err := serverQuery(r)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	text, err := app.Stubs(r.Context(), h.d, p, server)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	// Set here too, not only by SecurityHeaders: the stubs quote the server's tool names and
	// schemas and must never be sniffed into markup, and should a browser render them anyway, they
	// run sandboxed with nothing allowed and may not be framed.
	hd := w.Header()
	hd.Set("Content-Type", "text/plain; charset=utf-8")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(text)) //nolint:gosec // G705: generated stubs served as text/plain with nosniff and a sandbox CSP; never as HTML
}

// enableRequest is EnableTool of design 11.
type enableRequest struct {
	ContractSHA256    *string         `json:"contractSha256"`
	InputSchemaSHA256 *string         `json:"inputSchemaSha256"`
	ConfirmReadsOnly  *bool           `json:"confirmReadsOnly"`
	Paging            json.RawMessage `json:"paging"`
}

// maxHash bounds the hashes of an enable request (a SHA-256 is 64 hex characters).
const maxHash = 128

// enable is PUT /api/codemode/tools/{server}/{tool}: 200 and the tool's status.
func (h *rest) enable(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	var body enableRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	c := app.EnableCommand{Server: httpx.PathParam(r, "server"), Tool: httpx.PathParam(r, "tool"), Paging: body.Paging}
	c.ContractSHA256 = f.RequiredString("contractSha256", body.ContractSHA256, 1, maxHash)
	c.InputSchemaSHA256 = f.RequiredString("inputSchemaSha256", body.InputSchemaSHA256, 1, maxHash)
	// confirmReadsOnly?: true — when given, it is true.
	f.Check(body.ConfirmReadsOnly == nil || *body.ConfirmReadsOnly, "confirmReadsOnly", "must be true")
	c.ConfirmReadsOnly = body.ConfirmReadsOnly != nil && *body.ConfirmReadsOnly
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	st, err := app.EnableTool(r.Context(), h.d, p, c)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toolStatusOf(st))
}

// disable is DELETE /api/codemode/tools/{server}/{tool}: 204.
func (h *rest) disable(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	if err := app.DisableTool(r.Context(), h.d, p, httpx.PathParam(r, "server"), httpx.PathParam(r, "tool")); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// runJSON is one run of the run log (design 10, camelCase): never the script or its values.
type runJSON struct {
	ID         string   `json:"id"`
	UserID     string   `json:"userId"`
	TokenID    *string  `json:"tokenId"`
	RequestID  *string  `json:"requestId"`
	StartedAt  string   `json:"startedAt"`
	DurationMs int64    `json:"durationMs"`
	CodeSHA256 string   `json:"codeSha256"`
	CodeBytes  int      `json:"codeBytes"`
	Functions  []string `json:"functions"`
	Calls      int      `json:"calls"`
	Outcome    string   `json:"outcome"`
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// listRuns is GET /api/codemode/runs?before=&beforeId=&limit=: one page, newest first. The cursor
// is the last run of the previous page (startedAt and id); beforeId needs before.
func (h *rest) listRuns(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	q := httpx.QueryValues(r.URL.RawQuery)
	var f httpx.Fields
	before, hasBefore := f.QueryOffsetDateTime("before", q, "before")
	beforeID, hasBeforeID := f.QueryUUID("beforeId", q, "beforeId")
	limit := f.QueryInt("limit", q, "limit", 1, maxRunsLimit, defaultRunsLimit)
	f.Check(!hasBeforeID || hasBefore, "beforeId", "needs before")
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	query := app.ListRunsQuery{Limit: limit}
	if hasBefore {
		query.Before = &before
	}
	if hasBeforeID {
		query.BeforeID = &beforeID
	}
	rows, err := app.ListRuns(r.Context(), h.d, p, query)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]runJSON, 0, len(rows))
	for _, e := range rows {
		fns := e.Functions
		if fns == nil {
			fns = []string{}
		}
		out = append(out, runJSON{
			ID: e.ID, UserID: e.UserID, TokenID: orNull(e.TokenID), RequestID: orNull(e.RequestID),
			StartedAt:  e.StartedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
			DurationMs: e.Duration.Milliseconds(), CodeSHA256: e.CodeSHA256, CodeBytes: e.CodeBytes,
			Functions: fns, Calls: e.Calls, Outcome: string(e.Outcome),
		})
	}
	writeJSON(w, http.StatusOK, struct {
		Runs []runJSON `json:"runs"`
	}{out})
}
