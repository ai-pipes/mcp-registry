package app

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// errBadUserDisabled is an identity.user_disabled event whose payload is not the shape identity
// writes. The outbox retries it and gives up after its attempts; nothing is deleted.
var errBadUserDisabled = errors.New("connections: bad identity.user_disabled payload")

// EventHandlers is the table of outbox handlers of this module, keyed by event type: identity's
// identity.user_disabled -> OnUserDisabled.
func EventHandlers(d Deps) map[string]func(context.Context, map[string]any) error {
	return map[string]func(context.Context, map[string]any) error{
		identity.EventUserDisabled: func(ctx context.Context, p map[string]any) error { return OnUserDisabled(ctx, d, p) },
	}
}

// OnUserDisabled handles identity.user_disabled {userId, by, at}. It asks identity whether the
// person is still disabled (or gone): then every connection of theirs is deleted, one stored after
// at too (a connect that passed its session check before the disable committed); a person enabled
// again keeps what they connected after at (created_at and at are both the database's clock), and
// only the connections made up to at are deleted. Each removed connection is audited in the
// delete's transaction: connection.disconnect (actor by, the disabling admin; target the server;
// meta {via: user_disabled, userId}); then, after the commit, it is revoked at the provider where
// Disconnect would (revokeRemoved). Delivery is at least once: a repeat finds nothing and does
// nothing. A failed delete, or a failed audit insert (which rolls the delete back, so the retry
// finds the rows and writes their records), is returned and the outbox retries. A revoke that fails
// for any reason is ignored, as Disconnect ignores the revoke call's failure (the local credentials
// are gone; the upstream token runs out on its own). A payload without a userId, or whose at is not
// RFC 3339, is refused before anything is deleted, and so is a failed person check.
func OnUserDisabled(ctx context.Context, d Deps, payload map[string]any) error {
	userID, ok := payload["userId"].(string)
	if !ok || userID == "" {
		return errBadUserDisabled
	}
	atText, ok := payload["at"].(string)
	if !ok {
		return errBadUserDisabled
	}
	at, err := time.Parse(time.RFC3339Nano, atText)
	if err != nil {
		return errBadUserDisabled
	}
	var actor *string
	if raw, present := payload["by"]; present {
		admin, ok := raw.(string)
		if !ok {
			return errBadUserDisabled
		}
		actor = &admin
	}
	enabled, err := d.People.IsUserEnabled(ctx, userID)
	if err != nil {
		return err
	}
	audit := func(removed []*domain.Connection) []kernel.AuditEntry {
		out := make([]kernel.AuditEntry, 0, len(removed))
		for _, c := range removed {
			out = append(out, auditOf(actor, "connection.disconnect", c.Server(), map[string]any{"via": "user_disabled", "userId": userID}))
		}
		return out
	}
	var removed []*domain.Connection
	if enabled {
		removed, err = d.Connections.DeleteCreatedUpTo(ctx, userID, at, audit)
	} else {
		removed, err = d.Connections.DeleteForUser(ctx, userID, audit)
	}
	if err != nil {
		return err
	}
	for _, c := range removed {
		_ = revokeRemoved(ctx, d, c)
	}
	return nil
}
