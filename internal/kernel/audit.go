package kernel

import "context"

// AuditEntry is one audit record. IP, RequestID and Via left empty are taken from the context the
// record is written in (AuditContextOf); an empty one there is stored as NULL.
type AuditEntry struct {
	ActorID   *string
	Action    string
	Target    *string
	Meta      map[string]any
	IP        string
	RequestID string
	Via       string
}

// AuditLog records audit entries on their own, for a record that goes with no database change of
// the use case (a refused sign-in, a scheduled run, a CLI report). A use case that changes data
// hands its records to the repository in Effects instead, so they commit with the change.
type AuditLog interface {
	Record(ctx context.Context, e AuditEntry) error
}

// Effects is what a write of an aggregate produces besides the rows of its own tables: the outbox
// events and the audit records, both written by the repository in the transaction of the change.
type Effects struct {
	Events []Event
	Audit  []AuditEntry
}
