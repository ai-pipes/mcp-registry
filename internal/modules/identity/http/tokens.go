package http

import (
	"net/http"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

type createTokenRequest struct {
	Name *string  `json:"name"`
	Days *float64 `json:"days"`
}

// rotateTokenRequest is RotateTokenRequest: both fields optional.
type rotateTokenRequest struct {
	Days       *float64 `json:"days"`
	GraceHours *float64 `json:"graceHours"`
}

type tokenSummary struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Prefix     string  `json:"prefix"`
	CreatedAt  string  `json:"createdAt"`
	LastUsedAt *string `json:"lastUsedAt"`
	RevokedAt  *string `json:"revokedAt"`
	ExpiresAt  string  `json:"expiresAt"`
}

// createTokenResponse is the wire form of a created token: the one response that carries the
// token's plain value, filled from CreatedToken.Token by an explicit Reveal. It is built only to be
// written and is never kept or printed.
type createTokenResponse struct {
	ID        string `json:"id"`
	Prefix    string `json:"prefix"`
	Token     string `json:"token"`
	ExpiresAt string `json:"expiresAt"`
}

func (h *handlers) listTokens(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	rows, err := app.ListTokens(r.Context(), h.d, p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tokenSummaries(rows))
}

// tokenSummaries is the wire form of a token list, shared by a person's own list and an admin's
// view of another person's.
func tokenSummaries(rows []app.TokenSummary) []tokenSummary {
	out := make([]tokenSummary, 0, len(rows))
	for _, t := range rows {
		out = append(out, tokenSummary{
			ID: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: iso(t.CreatedAt),
			LastUsedAt: isoPtr(t.LastUsedAt), RevokedAt: isoPtr(t.RevokedAt), ExpiresAt: iso(t.ExpiresAt),
		})
	}
	return out
}

func (h *handlers) createToken(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	in, err := h.tokenInput(r)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	t, err := app.CreateToken(r.Context(), h.d, p, in)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeCreatedToken(w, t)
}

// tokenInput reads CreateTokenRequest, the body of every route that issues a token: the name
// (trimmed, 1..100) and the optional lifetime within the server's range.
func (h *handlers) tokenInput(r *http.Request) (app.CreateTokenInput, error) {
	var body createTokenRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return app.CreateTokenInput{}, err
	}
	var f httpx.Fields
	name := ""
	if body.Name == nil {
		f.RequiredString("name", nil, 1, 100)
	} else {
		name = f.TrimmedString("name", *body.Name, 1, 100)
	}
	lo, hi := domain.TokenDaysRange(h.d.TokenMaxDays)
	days := f.OptionalInt("days", body.Days, lo, hi)
	if err := f.Err(); err != nil {
		return app.CreateTokenInput{}, err
	}
	return app.CreateTokenInput{Name: name, Days: days}, nil
}

// writeCreatedToken answers 201 with CreateTokenResponse, revealing the value at this boundary only.
func writeCreatedToken(w http.ResponseWriter, t app.CreatedToken) {
	writeJSON(w, http.StatusCreated, createTokenResponse{
		ID: t.ID, Prefix: t.Prefix, Token: t.Token.Reveal(), ExpiresAt: iso(t.ExpiresAt),
	})
}

func (h *handlers) revokeToken(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "token")
	if !ok {
		return
	}
	if err := app.RevokeToken(r.Context(), h.d, p, id); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}

// rotateToken is POST /api/tokens/{id}/rotate: one's own token, or a service account's for an
// admin; anything else is 404. The new token (same name) is answered as CreateTokenResponse; the
// replaced ones keep working for graceHours (default 24, 0..720), never past their own expiry.
func (h *handlers) rotateToken(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "token")
	if !ok {
		return
	}
	var body rotateTokenRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	lo, hi := domain.TokenDaysRange(h.d.TokenMaxDays)
	days := f.OptionalInt("days", body.Days, lo, hi)
	grace := domain.DefaultRotationGrace
	if body.GraceHours != nil {
		glo, ghi := domain.RotationGraceHoursRange()
		grace = time.Duration(f.OptionalInt("graceHours", body.GraceHours, glo, ghi)) * time.Hour
	}
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	t, err := app.RotateTokenByID(r.Context(), h.d, p, id, app.RotateTokenInput{Days: days, Grace: grace})
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeCreatedToken(w, t.CreatedToken)
}
