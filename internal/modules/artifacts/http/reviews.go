package http

import (
	"context"
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

type reviewItemDTO struct {
	Artifact summaryDTO `json:"artifact"`
	Pending  versionDTO `json:"pending"`
}

func (h *handlers) pendingReviews(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	items, err := h.art.PendingReviews(r.Context(), p)
	if err != nil {
		fail(w, r, err)
		return
	}
	out := make([]reviewItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, reviewItemDTO{Artifact: toSummaryDTO(it.Artifact), Pending: toVersionDTO(it.Pending)})
	}
	writeJSON(w, http.StatusOK, out)
}

// reviewBody is ReviewRequest: the pending version the reviewer saw, so that a decision on a
// version replaced meanwhile is the use case's version_conflict.
type reviewBody struct {
	VersionID *string `json:"versionId"`
	Note      *string `json:"note"`
}

func (h *handlers) approve(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.art.ApproveVersion)
}

func (h *handlers) reject(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.art.RejectVersion)
}

// decide reads a ReviewRequest and hands it to the use case: whether the caller may review there
// (or withdraw their own version) is the folder's question, answered by the use case.
func (h *handlers) decide(w http.ResponseWriter, r *http.Request, use func(ctx context.Context, cmd artifacts.ReviewCommand) (artifacts.VersionView, error)) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	var body reviewBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	versionID := ""
	if body.VersionID == nil {
		f.Check(false, "versionId", "is required")
	} else {
		versionID = *body.VersionID
		f.Check(kernel.IsUserID(versionID), "versionId", "must be a UUID")
	}
	note := f.OptionalString("note", body.Note, maxMessage)
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	v, err := use(detached(r), artifacts.ReviewCommand{Principal: p, Kind: kind, Slug: slug, VersionID: versionID, Note: note})
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toVersionResponse(kind, slug, v))
}
