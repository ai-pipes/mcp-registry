package http

import (
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// EcosystemStatusView is the status of the link to the agents registry as the web API and the CLI
// (`ecosystem status`) write it; a value there is none of is null.
type EcosystemStatusView struct {
	Source       *string           `json:"source"`
	State        *domain.LinkState `json:"state"`
	Issuer       *string           `json:"issuer"`
	ResourceID   *string           `json:"resourceId"`
	ResourceName *string           `json:"resourceName"`
	Feed         ecosystemFeedView `json:"feed"`
}

type ecosystemFeedView struct {
	Enabled       bool    `json:"enabled"`
	LastSuccessAt *string `json:"lastSuccessAt"`
}

// EcosystemStatusViewOf is s as it is written.
func EcosystemStatusViewOf(s app.EcosystemStatus) EcosystemStatusView {
	orNull := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	var state *domain.LinkState
	if s.State != "" {
		state = &s.State
	}
	return EcosystemStatusView{
		Source: orNull(s.Source), State: state, Issuer: orNull(s.Issuer),
		ResourceID: orNull(s.ResourceID), ResourceName: orNull(s.ResourceName),
		Feed: ecosystemFeedView{Enabled: s.FeedEnabled, LastSuccessAt: isoPtr(s.FeedLastSuccessAt)},
	}
}

// linkEcosystemRequest is the body of POST /api/ecosystem/link.
type linkEcosystemRequest struct {
	Link *string `json:"link"`
}

// ecosystemStatus is GET /api/ecosystem.
func (h *handlers) ecosystemStatus(w http.ResponseWriter, r *http.Request) {
	s, err := app.GetEcosystemStatus(r.Context(), h.d)
	h.writeEcosystem(w, r, s, err)
}

// linkEcosystem is POST /api/ecosystem/link: the body (422), then the use case. The link string
// holds a one-time code, so no answer repeats it.
func (h *handlers) linkEcosystem(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var body linkEcosystemRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	f.Check(body.Link != nil && kernel.JSTrim(*body.Link) != "", "link", "is required")
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	s, err := app.LinkEcosystem(r.Context(), h.d, kernel.NewSecret(*body.Link), &p.UserID)
	h.writeEcosystem(w, r, s, err)
}

// unlinkEcosystem is POST /api/ecosystem/unlink.
func (h *handlers) unlinkEcosystem(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	s, err := app.UnlinkEcosystem(r.Context(), h.d, &p.UserID)
	h.writeEcosystem(w, r, s, err)
}

func (h *handlers) writeEcosystem(w http.ResponseWriter, r *http.Request, s app.EcosystemStatus, err error) {
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, EcosystemStatusViewOf(s))
}
