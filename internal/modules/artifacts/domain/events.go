package domain

import "github.com/ai-pipes/mcp-registry/internal/kernel"

// Event types of the artifacts module written to the outbox.
const (
	EventFolderPolicyChanged = "artifacts.folder_policy_changed"
	EventFolderArchived      = "artifacts.folder_archived"
	EventFolderUnarchived    = "artifacts.folder_unarchived"
)

// EventTypes lists every event type the module may write to the outbox.
func EventTypes() []string {
	return []string{EventFolderPolicyChanged, EventFolderArchived, EventFolderUnarchived}
}

func folderEvent(typ, folderID string) kernel.Event {
	return kernel.Event{Type: typ, Payload: map[string]any{"folderId": folderID}}
}
