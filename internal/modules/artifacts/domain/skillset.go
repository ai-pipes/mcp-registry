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
	selected, folders := selectSkillSet(actor, baselines, subs, hidden)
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

// SkillSetSources is where ResolveSkillSet can take the actor's set from, by the same rules: the
// artifacts it selects by id (a baseline that allows the actor and is required or not hidden, an
// artifact subscription) and the folders whose candidates it takes (a folder subscription), each
// sorted and without repeats. No candidate outside them can be in the set, so a caller loads only
// the candidates with one of those ids or in one of those folders, not every artifact: the set
// resolved from them is the one resolved from every candidate.
func SkillSetSources(actor kernel.Actor, baselines []Baseline, subs []Subscription, hidden map[string]bool) (artifactIDs, folderIDs []string) {
	selected, folders := selectSkillSet(actor, baselines, subs, hidden)
	artifactIDs, folderIDs = make([]string, 0, len(selected)), make([]string, 0, len(folders))
	for id := range selected {
		artifactIDs = append(artifactIDs, id)
	}
	for id := range folders {
		folderIDs = append(folderIDs, id)
	}
	sort.Strings(artifactIDs)
	sort.Strings(folderIDs)
	return artifactIDs, folderIDs
}

// selectSkillSet is the selection ResolveSkillSet and SkillSetSources share: the artifacts chosen
// by id (true when a required baseline chose them) and the subscribed folders.
func selectSkillSet(actor kernel.Actor, baselines []Baseline, subs []Subscription, hidden map[string]bool) (selected, folders map[string]bool) {
	selected = map[string]bool{} // artifact id -> required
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
	folders = map[string]bool{}
	for _, s := range subs {
		switch {
		case s.ArtifactID != "" && s.FolderID == "":
			addOptional(selected, s.ArtifactID)
		case s.FolderID != "" && s.ArtifactID == "":
			folders[s.FolderID] = true
		}
	}
	return selected, folders
}

// addOptional selects id without making it required (a required mark already there stays).
func addOptional(selected map[string]bool, id string) {
	if _, ok := selected[id]; !ok {
		selected[id] = false
	}
}
