// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// ContentType is the media type of every SCIM body this module writes (RFC 7644 section 3.1).
const ContentType = "application/scim+json"

// errorSchema is the URN of a SCIM error body.
const errorSchema = "urn:ietf:params:scim:api:messages:2.0:Error"

// writeError answers e as a SCIM error body (RFC 7644 section 3.12): schemas, status as a string,
// scimType when set and detail; a 429 carries Retry-After.
func writeError(w http.ResponseWriter, e domain.Error) {
	body := map[string]any{"schemas": []string{errorSchema}, "status": strconv.Itoa(e.Status), "detail": e.Detail}
	if e.ScimType != "" {
		body["scimType"] = e.ScimType
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
	h := w.Header()
	h.Set("Content-Type", ContentType)
	h.Del("Content-Length")
	if e.Status == http.StatusTooManyRequests {
		h.Set("Retry-After", strconv.Itoa(max(e.RetryAfterSec, 1)))
	}
	w.WriteHeader(e.Status)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

// writeInternal answers an unexpected failure with a 500 SCIM error and logs it with the request
// id, without the error's text (it may quote values).
func writeInternal(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	logger.ErrorContext(r.Context(), "scim: unhandled error", "reqId", httpx.RequestIDOf(r), logging.ErrAttr(err))
	writeError(w, domain.Error{Status: http.StatusInternalServerError, Detail: "Internal error"})
}
