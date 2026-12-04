package domain

import (
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// EventUserDisabled is written to the outbox in the transaction that disables a person. Payload
// {userId, by, at}: the person, the admin who disabled them and the time of the change (RFC 3339
// with nanoseconds, UTC). Subscribers remove what they keep for the person and was created up to
// that time (connections: the person's connections).
const EventUserDisabled = "identity.user_disabled"

// EventTypes lists every event type identity writes to the outbox; the composition checks the
// outbox handler table against it.
func EventTypes() []string { return []string{EventUserDisabled} }

// UserDisabledEvent is the event of disabling userID by the admin by at the time at.
func UserDisabledEvent(userID, by string, at time.Time) kernel.Event {
	return kernel.Event{Type: EventUserDisabled, Payload: map[string]any{
		"userId": userID,
		"by":     by,
		"at":     at.UTC().Format(time.RFC3339Nano),
	}}
}
