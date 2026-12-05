// Package auditlog writes audit records (platform.audit_log) in the caller's transaction, so they
// commit or roll back with the change they describe, as outbox.Append does for events. It is a
// leaf: a module's infra layer calls Append from its repository, the composition's audit log
// (platform/audit) calls it for a record of its own.
package auditlog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"

	"github.com/jackc/pgx/v5"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Append writes the entries in tx with one statement. IP, RequestID and Via left empty are taken
// from kernel.AuditContextOf(ctx); what is still empty is stored as NULL, and so is an address
// netip.ParseAddr does not read (a zone is dropped). An entry without meta is stored with
// meta = {}. No entries, no query.
func Append(ctx context.Context, tx pgx.Tx, entries []kernel.AuditEntry) error {
	if len(entries) == 0 {
		return nil
	}
	type item struct {
		ActorID   *string        `json:"actor_id"`
		Action    string         `json:"action"`
		Target    *string        `json:"target"`
		Meta      map[string]any `json:"meta"`
		IP        *string        `json:"ip"`
		RequestID *string        `json:"request_id"`
		Via       *string        `json:"via"`
	}
	ac := kernel.AuditContextOf(ctx)
	items := make([]item, len(entries))
	for i, e := range entries {
		meta := e.Meta
		if meta == nil {
			meta = map[string]any{}
		}
		items[i] = item{
			ActorID:   e.ActorID,
			Action:    e.Action,
			Target:    e.Target,
			Meta:      meta,
			IP:        address(or(e.IP, ac.IP)),
			RequestID: nonEmpty(or(e.RequestID, ac.RequestID)),
			Via:       nonEmpty(or(e.Via, ac.Via)),
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return fmt.Errorf("audit: meta is not JSON: %w", err)
	}
	_, err = tx.Exec(ctx, `insert into platform.audit_log (actor_id, action, target, meta, ip, request_id, via)
		select actor_id, action, target, meta, ip, request_id, via
		from jsonb_to_recordset($1::text::jsonb)
		  as x(actor_id uuid, action text, target text, meta jsonb, ip inet, request_id text, via text)`, string(raw))
	return err
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// address is the canonical text of a parseable IP address without its zone, else nil.
func address(s string) *string {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return nil
	}
	text := a.WithZone("").String()
	return &text
}
