package http

import (
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

type expiringServiceToken struct {
	TokenID    string  `json:"tokenId"`
	UserID     string  `json:"userId"`
	UserName   string  `json:"userName"`
	Name       string  `json:"name"`
	ExpiresAt  string  `json:"expiresAt"`
	LastUsedAt *string `json:"lastUsedAt"`
}

// expiringServiceTokens lists the tokens of service accounts that expire soon or just did.
func (h *handlers) expiringServiceTokens(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	rows, err := app.ExpiringServiceTokens(r.Context(), h.d, p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]expiringServiceToken, 0, len(rows))
	for _, t := range rows {
		out = append(out, expiringServiceToken{
			TokenID: t.TokenID, UserID: t.UserID, UserName: t.UserName, Name: t.Name,
			ExpiresAt: iso(t.ExpiresAt), LastUsedAt: isoPtr(t.LastUsedAt),
		})
	}
	writeJSON(w, http.StatusOK, out)
}
