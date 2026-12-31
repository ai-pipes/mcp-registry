package domain

import (
	"slices"
	"time"
)

// VersionState is where a version is in its life.
type VersionState string

// The version states. StateDraft is reserved for editor drafts and unused so far.
const (
	StateDraft     VersionState = "draft"
	StatePending   VersionState = "pending"
	StatePublished VersionState = "published"
	StateRejected  VersionState = "rejected"
)

// Version is an immutable snapshot of an artifact's content. Number is 0 until published.
type Version struct {
	ID          string
	Number      int
	State       VersionState
	BaseVersion int
	Parsed      Parsed
	Manifest    Manifest
	AuthorID    string
	// RecordedAuthor is the author's name as an imported source recorded it, set only when
	// AuthorID is "" (the author matched no user of the registry).
	RecordedAuthor *string
	Message        *string
	RestoredFrom   *int
	SourceCommit   *string
	CreatedAt      time.Time
	PublishedAt    *time.Time
	// RejectedAt is when the version was rejected: set by Reject alone, so nil also for one rejected
	// before the time was recorded.
	RejectedAt *time.Time

	ReviewerID, ReviewNote *string
}

// Content is what an author submits: the parsed entry file, the manifest, who and why.
type Content struct {
	Parsed   Parsed
	Manifest Manifest
	AuthorID string
	Message  *string
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = cloneValue(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cloneValue(e)
		}
		return out
	case []string:
		return slices.Clone(x) // nil stays nil, empty stays empty
	}
	return v
}

func cloneParsed(p Parsed) Parsed {
	if p.Fields != nil {
		p.Fields = cloneValue(p.Fields).(map[string]any)
	}
	return p
}

// clone returns a copy sharing no mutable data with v (Manifest is immutable already).
func (v Version) clone() Version {
	v.Parsed = cloneParsed(v.Parsed)
	v.RecordedAuthor = clonePtr(v.RecordedAuthor)
	v.Message = clonePtr(v.Message)
	v.RestoredFrom = clonePtr(v.RestoredFrom)
	v.SourceCommit = clonePtr(v.SourceCommit)
	v.PublishedAt = clonePtr(v.PublishedAt)
	v.RejectedAt = clonePtr(v.RejectedAt)
	v.ReviewerID = clonePtr(v.ReviewerID)
	v.ReviewNote = clonePtr(v.ReviewNote)
	return v
}

func cloneVersionPtr(v *Version) *Version {
	if v == nil {
		return nil
	}
	c := v.clone()
	return &c
}
