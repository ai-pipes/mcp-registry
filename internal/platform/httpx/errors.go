package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

const errBodyTooLarge = "request body is too large"

// UnstorableText is the answer to an input UnstorableTextError recognises.
const UnstorableText = "the text contains a character that cannot be stored (NUL)"

// UnstorableTextError reports an error of the database that refuses the caller's text: a NUL, which
// Postgres holds neither in text (SQLSTATE 22021) nor in jsonb (22P05). It is the caller's mistake,
// not a failure of the server. Judged by the code alone, so this package needs no database driver.
func UnstorableTextError(err error) bool {
	var db interface{ SQLState() string }
	return errors.As(err, &db) && (db.SQLState() == "22021" || db.SQLState() == "22P05")
}

// StatusFor is the HTTP status of an error code: the table of the reference server
// (v1.0.1:apps/server/src/platform/http/errors.ts), the artifacts module's codes (the skills
// registry's table: conflicts 409, a rejected upload 422), plus internal -> 500 and
// call_token_issuer_unavailable -> 503. Any other invalid_*
// is 422, everything else 400. The link to an agents registry adds two conflicts and two 502.
func StatusFor(code string) int {
	switch code {
	case "not_found":
		return http.StatusNotFound
	case "invalid_token", "unauthenticated":
		return http.StatusUnauthorized
	case "forbidden", "csrf":
		return http.StatusForbidden
	case "limit_exceeded":
		return http.StatusRequestEntityTooLarge
	case "rate_limited":
		return http.StatusTooManyRequests
	case "server_exists", "server_conflict", "service_account_exists", "group_exists", "directory_managed",
		"exists", "version_conflict", "archived", "not_imported", "no_pending",
		"already_linked", "configured_by_environment", "bridge_not_ready":
		return http.StatusConflict
	case "missing_entry_file", "name_mismatch", "duplicate_path", "unknown_kind", "content_refused":
		return http.StatusUnprocessableEntity
	case "sync_failed", "link_code_refused", "registry_unreachable":
		return http.StatusBadGateway
	case "call_token_issuer_unavailable":
		return http.StatusServiceUnavailable
	case "internal":
		return http.StatusInternalServerError
	}
	if strings.HasPrefix(code, "invalid_") {
		return http.StatusUnprocessableEntity
	}
	return http.StatusBadRequest
}

// WriteError writes {"error":{"code","message"}} with the status for code.
func WriteError(w http.ResponseWriter, code, message string) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
	body := bytes.TrimRight(buf.Bytes(), "\n")
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Del("Content-Length")
	w.WriteHeader(StatusFor(code))
	_, _ = w.Write(body)
}

// WriteDomainError answers a DomainError with its code and message. A body cut by BodyLimit
// (*http.MaxBytesError anywhere in the chain) is the same 413 limit_exceeded answer, a text the
// database cannot hold (UnstorableTextError) a 422 invalid_request. Anything
// else is a 500 "internal" / "Internal error" and a log record "unhandled error" with the
// request id and without the error's text (it may quote user input or secrets), written to the
// logger RequestID was built with; without that middleware, to slog's default logger.
func WriteDomainError(w http.ResponseWriter, r *http.Request, err error) {
	if de, ok := kernel.AsDomainError(err); ok {
		WriteError(w, de.Code, de.Message)
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteError(w, "limit_exceeded", errBodyTooLarge)
		return
	}
	if UnstorableTextError(err) {
		WriteError(w, "invalid_request", UnstorableText)
		return
	}
	logger, id := slog.Default(), ""
	if r != nil {
		if s := stateOf(r); s != nil {
			if s.logger != nil {
				logger = s.logger
			}
			id = s.id
		}
	}
	logger.Error("unhandled error", "reqId", id, logging.ErrAttr(err))
	WriteError(w, "internal", "Internal error")
}

// InvalidRequest is the error of a malformed request (code invalid_request, status 422, like every
// invalid_* code):
// the one query and body handlers of modules return for input they cannot use.
func InvalidRequest(message string) error {
	return kernel.NewDomainError("invalid_request", message)
}
