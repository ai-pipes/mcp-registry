package domain

import "fmt"

// Kind is the type of an artifact: every kind has its own entry file and frontmatter rules.
type Kind string

// The known kinds.
const (
	KindSkill    Kind = "skill"
	KindSubagent Kind = "subagent"
)

// Parsed is what a kind's Parse takes out of the entry file's frontmatter. Fields is the kind's
// normalised frontmatter (skill: the whole decoded map; subagent: tools, model, skills).
type Parsed struct {
	Name, Description string
	Fields            map[string]any
}

// KindSpec describes one kind. MaxEntryBytes (0 = only the global file limit) is enforced by
// the application's file builder, not by Parse.
type KindSpec struct {
	Kind          Kind
	EntryFile     string
	ExtraFiles    bool
	MaxEntryBytes int
	OverMCP       bool
	Parse         func(data map[string]any) (Parsed, error)
}

// Kinds lists the known kinds.
func Kinds() []Kind { return []Kind{KindSkill, KindSubagent} }

// SpecFor returns the spec of a kind; an unknown kind is refused with unknown_kind.
func SpecFor(k Kind) (KindSpec, error) {
	switch k {
	case KindSkill:
		return skillSpec, nil
	case KindSubagent:
		return subagentSpec, nil
	}
	return KindSpec{}, newError(CodeUnknownKind, fmt.Sprintf("unknown artifact kind %q", string(k)))
}
