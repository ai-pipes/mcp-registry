package http

import (
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// callsSummary is CallsSummary (packages/contracts/src/calls.ts).
type callsSummary struct {
	Days     []usageDay       `json:"days"`
	Outcomes []summaryOutcome `json:"outcomes"`
	Servers  []summaryServer  `json:"servers"`
	Callers  []summaryCaller  `json:"callers"`
}

type summaryOutcome struct {
	Outcome string `json:"outcome"`
	Calls   int    `json:"calls"`
}

type summaryServer struct {
	Server string `json:"server"`
	Calls  int    `json:"calls"`
	Failed int    `json:"failed"`
}

type summaryCaller struct {
	UserID string `json:"userId"`
	Calls  int    `json:"calls"`
	Failed int    `json:"failed"`
}

// failingServer is one entry of FailingServers (packages/contracts/src/calls.ts).
type failingServer struct {
	Server string `json:"server"`
	Calls  int    `json:"calls"`
	Failed int    `json:"failed"`
	Reason string `json:"reason"`
}

// callsSummaryHandler is `GET /api/calls/summary`: the calls of everyone. The session and admin
// guards are the prefix middleware of /api/calls, so they answer before the query is read.
type callsSummaryHandler struct {
	g  Guards
	gw Gateway
}

func (h *callsSummaryHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p, ok := h.g.Principal(r)
	if !ok {
		httpx.WriteError(w, "unauthenticated", "sign in required")
		return
	}
	var f httpx.Fields
	zone := queryZone(&f, httpx.QueryValues(r.URL.RawQuery))
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	s, err := h.gw.SummarizeCalls(r.Context(), gateway.CallsSummaryQuery{Principal: p, Zone: zone})
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := callsSummary{
		Days: make([]usageDay, 0, len(s.Days)), Outcomes: make([]summaryOutcome, 0, len(s.Outcomes)),
		Servers: make([]summaryServer, 0, len(s.Servers)), Callers: make([]summaryCaller, 0, len(s.Callers)),
	}
	for _, d := range s.Days {
		out.Days = append(out.Days, usageDay(d))
	}
	for _, o := range s.Outcomes {
		out.Outcomes = append(out.Outcomes, summaryOutcome{Outcome: string(o.Outcome), Calls: o.Calls})
	}
	for _, v := range s.Servers {
		out.Servers = append(out.Servers, summaryServer(v))
	}
	for _, c := range s.Callers {
		out.Callers = append(out.Callers, summaryCaller(c))
	}
	body, err := httpx.MarshalJS(out)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// failingServersHandler is `GET /api/calls/failing`: the servers whose calls fail now, behind the
// same guards.
type failingServersHandler struct {
	g  Guards
	gw Gateway
}

func (h *failingServersHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p, ok := h.g.Principal(r)
	if !ok {
		httpx.WriteError(w, "unauthenticated", "sign in required")
		return
	}
	servers, err := h.gw.ListFailingServers(r.Context(), p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]failingServer, 0, len(servers))
	for _, s := range servers {
		out = append(out, failingServer{Server: s.Server, Calls: s.Calls, Failed: s.Failed, Reason: string(s.Reason)})
	}
	body, err := httpx.MarshalJS(out)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}
