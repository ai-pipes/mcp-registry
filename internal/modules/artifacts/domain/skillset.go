package domain

import (
	"sort"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// BaselineMode says whether an admin baseline can be hidden by the user.
type BaselineMode string

// The baseline modes.
const (
	BaselineDefault  BaselineMode = "default"
	BaselineRequired BaselineMode = "required"
)

// Baseline puts an artifact into the skill set of everyone the access allows.
type Baseline struct {
	ArtifactID string
	Access     kernel.Access
	Mode       BaselineMode
}

// ParseBaseline validates a baseline: a known mode and a valid (normalised) access.
func ParseBaseline(b Baseline) (Baseline, error) {
	if b.Mode != BaselineDefault && b.Mode != BaselineRequired {
		return Baseline{}, newError(CodeInvalidPolicy, "unknown baseline mode")
	}
	access, err := kernel.ParseAccess(b.Access)
	if err != nil {
		return Baseline{}, err
	}
	b.Access = access
	return b, nil
}

// Subscription is a user's own choice: one artifact or one folder (exactly one is set).
type Subscription struct {
	ArtifactID, FolderID string
}

// Candidate is an active, published artifact; Visible is already computed for the actor.
type Candidate struct {
	ArtifactID, FolderID string
	Visible              bool
}

// SkillSetItem is one entry of a user's skill set.
type SkillSetItem struct {
	ArtifactID string
	Required   bool
}

// ResolveSkillSet is the actor's skill set: required baselines that allow the actor, default
// baselines that allow the actor and are not hidden, artifact subscriptions and every candidate
// of a subscribed folder, all limited to visible candidates and sorted by artifact id. Required is
// true when a required baseline matches (hiding does not affect it). A subscription that does not
// have exactly one target is ignored.
func ResolveSkillSet(actor kernel.Actor, candidates []Candidate, baselines []Baseline, subs []Subscription, hidden map[string]bool) []SkillSetItem {
	selected := map[string]bool{} // artifact id -> required
	for _, b := range baselines {
		if !b.Access.Allows(actor) {
			continue
		}
		switch {
		case b.Mode == BaselineRequired:
			selected[b.ArtifactID] = true
		case !hidden[b.ArtifactID]:
			addOptional(selected, b.ArtifactID)
		}
	}
	folders := map[string]bool{}
	for _, s := range subs {
		switch {
		case s.ArtifactID != "" && s.FolderID == "":
			addOptional(selected, s.ArtifactID)
		case s.FolderID != "" && s.ArtifactID == "":
			folders[s.FolderID] = true
		}
	}
	var out []SkillSetItem
	for _, c := range candidates {
		if !c.Visible {
			continue
		}
		required, ok := selected[c.ArtifactID]
		if !ok && (c.FolderID == "" || !folders[c.FolderID]) {
			continue
		}
		out = append(out, SkillSetItem{ArtifactID: c.ArtifactID, Required: required})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ArtifactID < out[j].ArtifactID })
	return out
}

// addOptional selects id without making it required (a required mark already there stays).
func addOptional(selected map[string]bool, id string) {
	if _, ok := selected[id]; !ok {
		selected[id] = false
	}
}
