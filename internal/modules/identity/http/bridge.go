package http

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// The routes of the bridge (the gateway as an agent of the agents registry): its administration,
// the card the registry reads, and the page on which a person allows it to act for them.

type bridgeView struct {
	Configured bool             `json:"configured"`
	Usable     bool             `json:"usable"`
	AgentID    *string          `json:"agentId"`
	Thumbprint *string          `json:"thumbprint"`
	Lifecycle  *string          `json:"state"`
	CardStatus *string          `json:"cardStatus"`
	Problem    *string          `json:"problem"`
	Needs      []bridgeNeedView `json:"needs"`
}

type bridgeNeedView struct {
	Server   string   `json:"server"`
	AgentID  string   `json:"agentId"`
	Skills   []string `json:"skills"`
	Approved bool     `json:"approved"`
}

func bridgeViewOf(s app.BridgeStatus) bridgeView {
	orNull := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	v := bridgeView{
		Configured: s.Configured, Usable: s.Usable, AgentID: orNull(s.AgentID), Thumbprint: orNull(s.Thumbprint),
		Lifecycle: orNull(string(s.State)), CardStatus: orNull(string(s.CardStatus)), Problem: orNull(s.Problem),
		Needs: []bridgeNeedView{},
	}
	for _, n := range s.Needs {
		v.Needs = append(v.Needs, bridgeNeedView{Server: n.Server, AgentID: n.AgentID, Skills: n.Skills, Approved: n.Approved})
	}
	return v
}

// bridgeStatus is GET /api/ecosystem/bridge.
func (h *handlers) bridgeStatus(w http.ResponseWriter, r *http.Request) {
	s, err := app.GetBridgeStatus(r.Context(), h.d)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, bridgeViewOf(s))
}

type registerBridgeRequest struct {
	AgentID *string `json:"agentId"`
}

// registerBridge is POST /api/ecosystem/bridge.
func (h *handlers) registerBridge(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var body registerBridgeRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	f.Check(body.AgentID != nil && kernel.JSTrim(*body.AgentID) != "", "agentId", "is required")
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	s, err := app.RegisterBridge(r.Context(), h.d, kernel.JSTrim(*body.AgentID), &p.UserID)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, bridgeViewOf(s))
}

// removeBridge is DELETE /api/ecosystem/bridge.
func (h *handlers) removeBridge(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	if err := app.RemoveBridge(r.Context(), h.d, &p.UserID); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}

type registryAgentView struct {
	ID               string              `json:"id"`
	Label            string              `json:"label"`
	Protocol         string              `json:"protocol"`
	AcceptsDelegated bool                `json:"acceptsDelegated"`
	Skills           []registrySkillView `json:"skills"`
}

type registrySkillView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// registryAgents is GET /api/ecosystem/agents.
func (h *handlers) registryAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := app.ListRegistryAgents(r.Context(), h.d)
	var failed *app.RegistryError
	switch {
	case errors.Is(err, app.ErrBridgeNotReady):
		httpx.WriteError(w, domain.CodeBridgeNotReady, app.ErrBridgeNotReady.Error())
		return
	case errors.As(err, &failed):
		h.o.Logger.Warn("agents registry bridge failed", "reqId", httpx.RequestIDOf(r), "reason", failed.Reason)
		httpx.WriteError(w, domain.CodeRegistryUnreachable, "the agents registry cannot be reached")
		return
	case err != nil:
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := []registryAgentView{}
	for _, a := range agents {
		v := registryAgentView{ID: a.ID, Label: a.Label, Protocol: a.Protocol, AcceptsDelegated: a.AcceptsDelegated, Skills: []registrySkillView{}}
		for _, s := range a.Skills {
			v.Skills = append(v.Skills, registrySkillView{ID: s.ID, Name: s.Name})
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": out})
}

// manifestURI is the agents registry's card extension that says what an agent calls.
const manifestURI = "https://tech-pioneer.info/a2a/ext/agents-registry/requires/v1"

// needReason is what the manifest says of every requirement. The card is public, so it names no
// server of the gateway.
const needReason = "on behalf of people of mcp-registry"

type cardRequirement struct {
	Agent  string   `json:"agent"`
	Skills []string `json:"skills"`
	Modes  []string `json:"modes"`
	Reason string   `json:"reason"`
}

// bridgeCard is GET /bridge/agent-card.json: an A2A 1.0 card with the manifest of what the gateway
// calls. The registry refuses a card without a skill, so it has one that takes no calls.
func (h *handlers) bridgeCard(w http.ResponseWriter, r *http.Request) {
	needs, found, err := app.BridgeCardNeeds(r.Context(), h.d)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	if !found {
		httpx.WriteError(w, domain.CodeNotFound, "not found")
		return
	}
	requires := []cardRequirement{}
	for _, n := range needs {
		requires = append(requires, cardRequirement{
			Agent: n.AgentID, Skills: n.Skills, Modes: []string{"on_behalf"}, Reason: needReason,
		})
	}
	version := h.o.Version
	if version == "" {
		version = "dev"
	}
	text := []string{"text/plain"}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"name":        "mcp-registry bridge",
		"description": "mcp-registry calls agents on behalf of its people.",
		"version":     version,
		"supportedInterfaces": []map[string]string{{
			"url": strings.TrimRight(h.d.PublicURL, "/") + "/bridge/a2a", "protocolBinding": "JSONRPC", "protocolVersion": "1.0",
		}},
		"capabilities": map[string]any{
			"extensions": []map[string]any{{"uri": manifestURI, "params": map[string]any{"requires": requires}}},
		},
		"defaultInputModes":  text,
		"defaultOutputModes": text,
		"skills": []map[string]any{{
			"id": "bridge", "name": "mcp-registry bridge",
			"description": "Takes no calls. mcp-registry uses this agent only to call other agents on behalf of its people.",
			"tags":        []string{"bridge"},
		}},
	})
}

const bridgeA2ABodyLimit = 64 << 10

// bridgeA2A is POST /bridge/a2a: the interface the card must name. It takes no calls.
func (h *handlers) bridgeA2A(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bridgeA2ABodyLimit))
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var call struct {
		ID json.RawMessage `json:"id"`
	}
	id := json.RawMessage("null")
	// A JSON-RPC id is a string, a number or null; anything else is not echoed.
	if json.Unmarshal(raw, &call) == nil && len(call.ID) > 0 && call.ID[0] != '{' && call.ID[0] != '[' && call.ID[0] != 't' && call.ID[0] != 'f' {
		id = call.ID
	}
	writeJSON(w, http.StatusOK, struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   map[string]any  `json:"error"`
	}{"2.0", id, map[string]any{"code": -32601, "message": "The bridge takes no calls."}})
}

const delegatePath = "/delegate/"

// delegate is GET /delegate/{server}: it starts a fresh sign-in of the signed-in person. A browser
// that came from another site sends no SameSite=Strict session, so it first gets a page that opens
// this one again (without that, the way back from the sign-in would loop); only then is it sent to
// sign in.
func (h *handlers) delegate(w http.ResponseWriter, r *http.Request) {
	server := httpx.PathParam(r, "server")
	path := delegatePath + url.PathEscape(server)
	p, ok, err := h.svc.SessionPrincipal(r)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	if !ok {
		if _, resumed := httpx.QueryParam(r.URL.RawQuery, "resumed"); !resumed && len(r.Header.Values("Authorization")) == 0 {
			writeResumePage(w, path+"?resumed=1")
			return
		}
		redirect(w, "/api/auth/login?returnTo="+url.QueryEscape(path))
		return
	}
	if !h.o.OIDCConfigured {
		writePage(w, http.StatusBadRequest, "This needs sign-in through an identity provider.")
		return
	}
	authURL, state, err := app.StartDelegation(r.Context(), h.d, p, server)
	if err != nil {
		h.delegationFailed(w, r, err)
		return
	}
	setLoginBindingCookie(w, state.Reveal(), h.secure)
	redirect(w, authURL.String())
}

// delegationCallback is the sign-in of /delegate coming back. The browser brings no session here and
// gets none: the pending attempt and the binding cookie are what it is judged by.
func (h *handlers) delegationCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f httpx.Fields
	state := f.String("state", q.Get("state"), 1, 256)
	code := f.String("code", q.Get("code"), 1, 4096)
	var iss *string
	if q.Has("iss") {
		v := q.Get("iss")
		iss = f.OptionalString("iss", &v, 2048)
	}
	bound, hasBinding := loginBindingOf(r, h.secure)
	// As for a sign-in: neither the attempt nor another attempt's cookie is touched.
	if f.Err() != nil || !hasBinding || bound != state {
		writePage(w, http.StatusBadRequest, "The sign-in was not completed. Open the page again.")
		return
	}
	clearLoginBindingCookie(w, h.secure)
	out, err := app.CompleteDelegation(r.Context(), h.d, kernel.NewSecret(state), kernel.NewSecret(code), iss)
	switch {
	case err != nil:
		h.delegationFailed(w, r, err)
	case out.RedirectTo != "":
		redirect(w, out.RedirectTo)
	case out.Done:
		writePage(w, http.StatusOK, "Done. The gateway may now call "+out.ServerName+
			" on your behalf. Go back to your client and call the tool again.")
	default:
		writePage(w, http.StatusOK, out.Text)
	}
}

// delegationFailed tells a refusal of the module on a page; its messages are fixed texts.
func (h *handlers) delegationFailed(w http.ResponseWriter, r *http.Request, err error) {
	if de, ok := domain.AsError(err); ok {
		writePage(w, httpx.StatusFor(de.Code), de.Message)
		return
	}
	h.o.Logger.Error("auth: delegation failed", "reqId", httpx.RequestIDOf(r), logging.ErrAttr(err))
	writePage(w, http.StatusInternalServerError, "Something went wrong. Try again later.")
}

const pageHead = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
`

// writePage answers with a page that says text: no script, no style, nothing loaded.
func writePage(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, pageHead+`<title>Agent access</title>
</head>
<body>
<p>`+html.EscapeString(text)+`</p>
</body>
</html>
`)
}

// writeResumePage answers with a page that opens address again, without scripts.
func writeResumePage(w http.ResponseWriter, address string) {
	address = html.EscapeString(address)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, pageHead+`<meta http-equiv="refresh" content="0;url=`+address+`">
<title>Agent access</title>
</head>
<body>
<p>One moment. <a href="`+address+`">Continue</a></p>
</body>
</html>
`) //nolint:gosec // G705: the address is a path with a percent-encoded segment, escaped for an attribute
}
