package domain

import (
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// EventUserDisabled is written to the outbox in the transaction that disables a person. Payload
// {userId, by, at}: the person, the admin who disabled them (absent when nobody did: SCIM) and
// the time of the change (RFC 3339 with nanoseconds, UTC). Subscribers remove what they keep for the person and was created up to
// that time (connections: the person's connections).
const EventUserDisabled = "identity.user_disabled"

// EventTypes lists every event type identity writes to the outbox; the composition checks the
// outbox handler table against it.
func EventTypes() []string { return []string{EventUserDisabled, EventEcosystemLinked} }

// UserDisabledEvent is the event of disabling userID by the admin by at the time at. An empty by
// (the identity provider deactivated the person through SCIM: nobody of the gateway did) leaves
// the key out of the payload, and subscribers record no actor.
func UserDisabledEvent(userID, by string, at time.Time) kernel.Event {
	payload := map[string]any{
		"userId": userID,
		"at":     at.UTC().Format(time.RFC3339Nano),
	}
	if by != "" {
		payload["by"] = by
	}
	return kernel.Event{Type: EventUserDisabled, Payload: payload}
}
