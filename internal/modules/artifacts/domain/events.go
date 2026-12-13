package domain

import "github.com/ai-pipes/mcp-registry/internal/kernel"

// Event types of the artifacts module written to the outbox.
const (
	EventVersionPublished    = "artifacts.version_published"
	EventVersionSubmitted    = "artifacts.version_submitted"
	EventVersionRejected     = "artifacts.version_rejected"
	EventArchived            = "artifacts.archived"
	EventUnarchived          = "artifacts.unarchived"
	EventMoved               = "artifacts.moved"
	EventFolderPolicyChanged = "artifacts.folder_policy_changed"
	EventFolderArchived      = "artifacts.folder_archived"
	EventFolderUnarchived    = "artifacts.folder_unarchived"
)

// EventTypes lists every event type the module may write to the outbox.
func EventTypes() []string {
	return []string{
		EventVersionPublished, EventVersionSubmitted, EventVersionRejected,
		EventArchived, EventUnarchived, EventMoved,
		EventFolderPolicyChanged, EventFolderArchived, EventFolderUnarchived,
	}
}

func folderEvent(typ, folderID string) kernel.Event {
	return kernel.Event{Type: typ, Payload: map[string]any{"folderId": folderID}}
}

func artifactEvent(typ string, id string, kind Kind, slug string, extra map[string]any) kernel.Event {
	p := map[string]any{"artifactId": id, "kind": string(kind), "slug": slug}
	for k, v := range extra {
		p[k] = v
	}
	return kernel.Event{Type: typ, Payload: p}
}
