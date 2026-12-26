package http

import (
	"net/http"
	"net/url"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// usageResponse is UsageResponse (packages/contracts/src/calls.ts).
type usageResponse struct {
	HasCalls bool          `json:"hasCalls"`
	Days     []usageDay    `json:"days"`
	Servers  []usageServer `json:"servers"`
}

type usageDay struct {
	Day    string `json:"day"`
	Calls  int    `json:"calls"`
	Failed int    `json:"failed"`
}

type usageServer struct {
	Server  string `json:"server"`
	Calls   int    `json:"calls"`
	Failed  int    `json:"failed"`
	SignIn  int    `json:"signIn"`
	Timeout int    `json:"timeout"`
}

// usageHandler is `GET /api/usage`: the summary of the signed-in person's own calls. The session
// guard is the prefix middleware, so it answers before the query is read.
type usageHandler struct {
	g  Guards
	gw Gateway
}

func (h *usageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	u, err := h.gw.OwnUsage(r.Context(), gateway.OwnUsageQuery{Principal: p, Zone: zone})
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := usageResponse{HasCalls: u.HasCalls, Days: make([]usageDay, 0, len(u.Days)), Servers: make([]usageServer, 0, len(u.Servers))}
	for _, d := range u.Days {
		out.Days = append(out.Days, usageDay(d))
	}
	for _, s := range u.Servers {
		out.Servers = append(out.Servers, usageServer(s))
	}
	body, err := httpx.MarshalJS(out)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// maxZoneName is well above the longest IANA name.
const maxZoneName = 100

// queryZone is the required parameter tz, an IANA time zone. Go's "" (UTC) and "Local" (the
// server's own zone) are no names of zones.
func queryZone(f *httpx.Fields, q url.Values) *time.Location {
	name := f.OptionalQueryString("tz", q, "tz", 1, maxZoneName)
	if name == nil {
		f.Check(false, "tz", "is required")
	}
	if f.Err() != nil {
		return nil
	}
	zone, err := time.LoadLocation(*name)
	if err != nil || *name == "Local" {
		f.Check(false, "tz", "must be an IANA time zone")
		return nil
	}
	return zone
}
