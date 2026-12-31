package domain

import (
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Event types written to the outbox (payload keys are part of the contract with search).
const (
	EventToolsChanged  = "catalog.tools_changed"
	EventToolsRemoved  = "catalog.tools_removed"
	EventServerChanged = "catalog.server_changed"
	// EventEcosystemChanged: the set of servers open to the ecosystem, or the title of one, changed.
	EventEcosystemChanged = "catalog.ecosystem_changed"
	// EventBridgeNeedsChanged: what the bridge card must require changed: an a2a server was
	// created or renamed, or its visible tools changed.
	EventBridgeNeedsChanged = "catalog.bridge_needs_changed"
)

// EventTypes lists every event type the catalog may write to the outbox. The repositories refuse
// an event of any other type, so a new emission path fails in tests until it is listed here, and
// the composition checks the outbox handler table against this list (see catalog.EventTypes).
func EventTypes() []string {
	return []string{EventToolsChanged, EventToolsRemoved, EventServerChanged, EventEcosystemChanged, EventBridgeNeedsChanged}
}

// ToolsChangedEvent is raised when tools were added, changed, revived, hidden or unhidden. Payload {server, refs}.
func ToolsChangedEvent(server string, refs []string) kernel.Event {
	return kernel.Event{Type: EventToolsChanged, Payload: map[string]any{"server": server, "refs": slices.Clone(refs)}}
}

// ToolsRemovedEvent is raised when upstream no longer offers these tools. Payload {server, refs}.
func ToolsRemovedEvent(server string, refs []string) kernel.Event {
	return kernel.Event{Type: EventToolsRemoved, Payload: map[string]any{"server": server, "refs": slices.Clone(refs)}}
}

// ServerChangedEvent is raised when the name, description, access or status of a server changed (or it was
// created): the search index must follow. Payload {server}.
func ServerChangedEvent(server string) kernel.Event {
	return kernel.Event{Type: EventServerChanged, Payload: map[string]any{"server": server}}
}

// EcosystemChangedEvent is raised when a server was opened or closed to the ecosystem (or created
// open), or an open one was renamed: the published sections must follow. Payload {server}.
func EcosystemChangedEvent(server string) kernel.Event {
	return kernel.Event{Type: EventEcosystemChanged, Payload: map[string]any{"server": server}}
}

// BridgeNeedsChangedEvent is raised when what the bridge card requires of an a2a server changed.
// Payload {server}.
func BridgeNeedsChangedEvent(server string) kernel.Event {
	return kernel.Event{Type: EventBridgeNeedsChanged, Payload: map[string]any{"server": server}}
}

// WithBridgeNeeds is the events of a change of a server's tools: for an a2a server, whose visible
// tools are the skills the bridge needs, the bridge is told as well. The repository calls it under
// the server's lock, where the kind is read.
func WithBridgeNeeds(kind ServerKind, server string, events []kernel.Event) []kernel.Event {
	if kindOf(kind) != KindA2A || len(events) == 0 {
		return events
	}
	return append(slices.Clone(events), BridgeNeedsChangedEvent(server))
}
