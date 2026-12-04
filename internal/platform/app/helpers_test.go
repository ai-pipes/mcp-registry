package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idhttp "github.com/ai-pipes/mcp-registry/internal/modules/identity/http"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
)

// catalogEventsDiscarded stands in for the search module in a test composition that leaves it out:
// connections registers an outbox handler, so the table must also cover what the catalog emits.
func catalogEventsDiscarded() Module { return eventsDiscarded(catalog.EventTypes()) }

// eventsDiscarded handles the given outbox event types by doing nothing: it stands in for the
// subscriber of a test composition that leaves it out (search for the catalog's events,
// connections for identity's), so the handler table stays complete.
func eventsDiscarded(types []string) Module {
	h := map[string]outbox.Handler{}
	for _, typ := range types {
		h[typ] = func(context.Context, map[string]any) error { return nil }
	}
	return Module{Handlers: h}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewJSONHandler(io.Discard, nil)) }

// logBuf collects log lines; the app writes to it from several goroutines.
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *logBuf) records(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.String()), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		out = append(out, r)
	}
	return out
}

func (l *logBuf) find(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range l.records(t) {
		if r["msg"] == msg {
			out = append(out, r)
		}
	}
	return out
}

func (l *logBuf) messages(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, r := range l.records(t) {
		out = append(out, r["msg"].(string))
	}
	return out
}

// The cookie names with COOKIE_SECURE off, which the test compositions run with: the session
// (identity.SessionCookieName) and the login binding (idhttp.LoginCookieName), never spelled out.
var (
	sessionCookie = identity.SessionCookieName(false)
	loginCookie   = idhttp.LoginCookieName(false)
)
