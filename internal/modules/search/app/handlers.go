package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
)

// EventHandler handles one outbox event; it has the shape of the platform's outbox handler, which
// the composition adapts. Delivery is at least once and handlers read the current catalog state,
// so they are idempotent. A handler that returns an error is retried by the outbox.
type EventHandler = func(ctx context.Context, payload map[string]any) error

// ErrBadPayload is an event whose payload is not the shape its module writes.
var ErrBadPayload = errors.New("event payload is malformed")

// EventHandlers is the table of outbox handlers keyed by event type: catalog.EventTypes() without
// catalog.EventEcosystemChanged and catalog.EventBridgeNeedsChanged (they change no searchable row;
// the catalog's wiring handles them) and
// artifacts.EventTypes(). The assembly refuses to start when a type a module emits has no handler.
//
// The catalog events:
//
//   - tools_changed {server, refs}: IndexToolRefs, so a tool the admin hid, or that is gone, is
//     removed.
//   - tools_removed {server, refs}: RemoveTools, which removes the listed documents the catalog
//     does not offer now. Decided deviation stale-removal-rechecks-catalog: the TypeScript server
//     deletes them without asking, so a removal delivered late, after the tool came back, deletes
//     a live document that nothing but the next event for that tool or `reindex` restores.
//   - server_changed {server}: IndexTools for the whole server (name, description and status are
//     part of every passage); a disabled server loses all its documents.
//
// A handler fails (the event is retried, up to the outbox's attempts) when its payload is
// malformed, when the catalog or the index fail, or when the embedder failed for at least one
// tool that had to be indexed; the text rows of that run are written all the same. It does not
// fail when no tool needs a vector.
//
// The artifacts events:
//
//   - version_published, archived, unarchived, moved {artifactId, kind, slug}: IndexArtifact, which
//     indexes the current published version or removes the document of an artifact no longer
//     indexable. It fails as the catalog handlers do (malformed payload, source, index, embedder);
//     an artifact whose content cannot be read loses its document and is logged
//     (MsgArtifactSkipped), not retried.
//   - version_submitted, version_rejected, folder_policy_changed, folder_archived,
//     folder_unarchived: nothing, since none changes a searchable row. Pending content is never
//     indexed, visibility is applied per query by folder id, and archiving a folder writes each
//     of its artifacts' archived event in the same transaction.
func EventHandlers(d Deps) map[string]EventHandler {
	indexArtifact := func(ctx context.Context, p map[string]any) error {
		ev, ok := artifacts.ParseArtifactEvent(p)
		if !ok {
			return ErrBadPayload
		}
		return skipUnreadable(ctx, d, ev.ArtifactID, IndexArtifact(ctx, d, ev.ArtifactID))
	}
	nothing := func(context.Context, map[string]any) error { return nil }
	return map[string]EventHandler{
		artifacts.EventVersionPublished:    indexArtifact,
		artifacts.EventArchived:            indexArtifact,
		artifacts.EventUnarchived:          indexArtifact,
		artifacts.EventMoved:               indexArtifact,
		artifacts.EventVersionSubmitted:    nothing,
		artifacts.EventVersionRejected:     nothing,
		artifacts.EventFolderPolicyChanged: nothing,
		artifacts.EventFolderArchived:      nothing,
		artifacts.EventFolderUnarchived:    nothing,

		catalog.EventToolsChanged: func(ctx context.Context, p map[string]any) error {
			ev, ok := catalog.ParseToolsEvent(p)
			if !ok {
				return ErrBadPayload
			}
			return IndexToolRefs(ctx, d, ev.Server, ev.Refs)
		},
		catalog.EventToolsRemoved: func(ctx context.Context, p map[string]any) error {
			ev, ok := catalog.ParseToolsEvent(p)
			if !ok {
				return ErrBadPayload
			}
			return RemoveTools(ctx, d, ev.Server, ev.Refs)
		},
		catalog.EventServerChanged: func(ctx context.Context, p map[string]any) error {
			server, ok := catalog.ParseServerEvent(p)
			if !ok {
				return ErrBadPayload
			}
			return IndexTools(ctx, d, server)
		},
	}
}

// EventKey names the aggregate an event of EventHandlers belongs to, for the outbox worker, which
// delivers the events of one key one after another in id order and those of different keys at
// once: "server:<slug>" for the catalog events (every handler of a server's events reads and
// writes that server's documents only), "artifact:<id>" for the artifact events that index (each
// touches that artifact's document only). Any other event (a malformed payload, the artifact
// events that change no row, an unknown type) has the empty key: those share one ordered lane.
//
// Ordering one key matters because a handler reads the source's current state and then writes:
// two handlers of one artifact running at once could write the older read last.
func EventKey(typ string, payload map[string]any) string {
	switch typ {
	case catalog.EventToolsChanged, catalog.EventToolsRemoved, catalog.EventServerChanged:
		if server, ok := payload["server"].(string); ok {
			return "server:" + server
		}
	case artifacts.EventVersionPublished, artifacts.EventArchived, artifacts.EventUnarchived, artifacts.EventMoved:
		if id, ok := payload["artifactId"].(string); ok && id != "" {
			return "artifact:" + id
		}
	}
	return ""
}
