package kernel

import "context"

// The ways a request reached the code that writes an audit record (AuditContext.Via, the column
// platform.audit_log.via): set by the path, not by the record. The session and token guards set
// session and token, the OAuth bearer guard (an MCP client's oat_ token) oauth, the CLI cli, the
// scheduler's jobs scheduler, and the outbox handlers and the start hooks system. An anonymous
// HTTP request (a sign-in, a callback) has none.
const (
	AuditViaSession   = "session"
	AuditViaToken     = "token"
	AuditViaCLI       = "cli"
	AuditViaScheduler = "scheduler"
	AuditViaSystem    = "system"
	AuditViaOAuth     = "oauth"
	AuditViaSCIM      = "scim"
)

// AuditContext is what an audit record learns from the context it is written in: the client
// address and the request id of the HTTP request (empty outside one) and Via. None of it is secret.
type AuditContext struct {
	IP        string
	RequestID string
	Via       string
}

type auditCtxKey struct{}

// WithAuditContext returns ctx carrying a (replacing any earlier one).
func WithAuditContext(ctx context.Context, a AuditContext) context.Context {
	return context.WithValue(ctx, auditCtxKey{}, a)
}

// WithAuditVia returns ctx with Via replaced and the address and request id kept.
func WithAuditVia(ctx context.Context, via string) context.Context {
	a := AuditContextOf(ctx)
	a.Via = via
	return WithAuditContext(ctx, a)
}

// AuditContextOf is the context's AuditContext, the zero value when it carries none.
func AuditContextOf(ctx context.Context) AuditContext {
	a, _ := ctx.Value(auditCtxKey{}).(AuditContext)
	return a
}
