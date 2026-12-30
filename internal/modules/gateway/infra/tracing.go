package infra

import (
	"crypto/rand"
	"encoding/hex"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
)

// Tracing is app.Tracing with random ids.
type Tracing struct {
	read func([]byte)
}

var _ app.Tracing = Tracing{}

// NewTracing builds the tracing over crypto/rand.
func NewTracing() Tracing { return Tracing{read: func(b []byte) { _, _ = rand.Read(b) }} }

// NewTrace draws a trace id and a span id.
func (t Tracing) NewTrace() (traceID, traceparent string) {
	traceID = t.id(16)
	return traceID, "00-" + traceID + "-" + t.id(8) + "-01"
}

// id is n random bytes in hex; an all zero id is invalid in W3C Trace Context and is redrawn.
func (t Tracing) id(n int) string {
	b := make([]byte, n)
	for !slices.ContainsFunc(b, func(c byte) bool { return c != 0 }) {
		t.read(b)
	}
	return hex.EncodeToString(b)
}
