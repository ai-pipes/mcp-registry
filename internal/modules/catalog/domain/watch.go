package domain

import "time"

// The watcher's rules (design Part H): the leader follows the tool-list changes of each active
// upstream that announced tools.listChanged at its last successful sync, and syncs the server
// WatchDebounce after a change.
const (
	// WatchDebounce is the wait between the first change of a burst and the sync it triggers;
	// changes during the wait join it.
	WatchDebounce = 10 * time.Second
	// WatchBackoffFirst and WatchBackoffCap bound the wait before reopening a stream that failed or
	// ended: WatchBackoffFirst after the first, doubling up to WatchBackoffCap.
	WatchBackoffFirst = 5 * time.Second
	WatchBackoffCap   = 5 * time.Minute
	// WatchStableAfter: a stream that stayed open this long counts as healthy, so the next
	// reopening starts from WatchBackoffFirst again.
	WatchStableAfter = 30 * time.Second
	// WatchReconcileEvery is how often the watcher compares its streams with the stored servers
	// (edits, syncs and status changes happen on every replica).
	WatchReconcileEvery = 10 * time.Second
)

// WatchBackoff is the wait before the next attempt after failures consecutive failures (0 for none).
func WatchBackoff(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	d := WatchBackoffFirst
	for i := 1; i < failures && d < WatchBackoffCap; i++ {
		d *= 2
	}
	return min(d, WatchBackoffCap)
}

// NextWatchFailures counts an ended stream: one more failure, unless it was established and
// stayed open WatchStableAfter or longer, which starts the count afresh.
func NextWatchFailures(failures int, established bool, lasted time.Duration) int {
	if established && lasted >= WatchStableAfter {
		return 0
	}
	return failures + 1
}

// Watchable reports whether the watcher follows the server: active, an MCP server, and its upstream
// announced tools.listChanged at the last successful sync that learned its protocol.
func Watchable(s *Server) bool {
	return s.Status() == StatusActive && s.Kind() == KindMCP && s.ToolsListChanged()
}

// WatchKey is what a stream depends on: the upstream and its auth configuration and secret (an
// edit moves Version and UpdatedAt), the sync owner whose credential a personal-auth stream sends,
// the status and the stored capability. When it changes the stream is reopened with the server's
// current configuration and credentials. A synchronisation that changes none of them (only
// last_sync_at) keeps the stream: an upstream that announces a change whenever a stream opens
// would otherwise be synced again and again.
type WatchKey struct {
	URL         string
	Version     int64
	UpdatedAt   time.Time
	SyncOwner   string // "" = none
	Status      ServerStatus
	ListChanged bool
}

// WatchKeyOf is the server's WatchKey.
func WatchKeyOf(s *Server) WatchKey {
	k := WatchKey{URL: s.URL(), Version: s.Version(), UpdatedAt: s.UpdatedAt(), Status: s.Status(), ListChanged: s.ToolsListChanged()}
	if owner := s.SyncUserID(); owner != nil {
		k.SyncOwner = *owner
	}
	return k
}
