package domain

import (
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestParseBaseline(t *testing.T) {
	b, err := ParseBaseline(Baseline{ArtifactID: "a", Access: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{" dev ", "dev"}}, Mode: BaselineRequired})
	if err != nil || !slices.Equal(b.Access.Groups, []string{"dev"}) || b.Mode != BaselineRequired {
		t.Fatalf("got %+v, %v", b, err)
	}
	if _, err := ParseBaseline(Baseline{ArtifactID: "a", Access: kernel.Access{Kind: kernel.AccessAll}, Mode: BaselineDefault}); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseBaseline(Baseline{ArtifactID: "a", Access: kernel.Access{Kind: kernel.AccessAll}, Mode: "x"}); code(t, err) != CodeInvalidPolicy {
		t.Fatal("unknown mode")
	}
	if _, err := ParseBaseline(Baseline{ArtifactID: "a", Access: kernel.Access{Kind: "x"}, Mode: BaselineDefault}); err == nil {
		t.Fatal("bad access")
	}
}

func TestResolveSkillSet(t *testing.T) {
	dev := kernel.Actor{UserID: "u1", Groups: []string{"dev"}}
	vis := func(ids ...string) []Candidate {
		out := make([]Candidate, 0, len(ids))
		for _, id := range ids {
			out = append(out, Candidate{ArtifactID: id, Visible: true})
		}
		return out
	}
	tests := []struct {
		name   string
		actor  kernel.Actor
		cands  []Candidate
		bases  []Baseline
		subs   []Subscription
		hidden map[string]bool
		want   []SkillSetItem
	}{
		{"required hidden still in", dev, vis("a"), []Baseline{{"a", groups("dev"), BaselineRequired}}, nil, map[string]bool{"a": true}, []SkillSetItem{{"a", true}}},
		{"default hidden out", dev, vis("a"), []Baseline{{"a", groups("dev"), BaselineDefault}}, nil, map[string]bool{"a": true}, nil},
		{"default not hidden in", dev, vis("a"), []Baseline{{"a", groups("dev"), BaselineDefault}}, nil, nil, []SkillSetItem{{"a", false}}},
		{"folder sub two candidates", dev, []Candidate{{"b", "f", true}, {"a", "f", true}, {"c", "g", true}}, nil, []Subscription{{FolderID: "f"}}, nil, []SkillSetItem{{"a", false}, {"b", false}}},
		{"invisible candidate inside a subscribed folder is excluded", dev, []Candidate{{"a", "f", true}, {"b", "f", false}}, nil, []Subscription{{FolderID: "f"}}, nil, []SkillSetItem{{"a", false}}},
		{"sub to invisible out", dev, []Candidate{{"a", "", false}}, nil, []Subscription{{ArtifactID: "a"}}, nil, nil},
		{"invisible default out", dev, []Candidate{{"a", "", false}}, []Baseline{{"a", groups("dev"), BaselineDefault}}, nil, nil, nil},
		{"other group out", dev, vis("a"), []Baseline{{"a", groups("ops"), BaselineRequired}}, nil, nil, nil},
		{"admin matches all", kernel.Actor{Admin: true}, vis("a"), []Baseline{{"a", groups("ops"), BaselineRequired}}, nil, nil, []SkillSetItem{{"a", true}}},
		{"dedupe baseline and sub", dev, vis("a"), []Baseline{{"a", groups("dev"), BaselineDefault}}, []Subscription{{ArtifactID: "a"}}, nil, []SkillSetItem{{"a", false}}},
		{"required plus default plus sub", dev, vis("a"), []Baseline{{"a", groups("dev"), BaselineDefault}, {"a", groups("dev"), BaselineRequired}}, []Subscription{{ArtifactID: "a"}}, map[string]bool{"a": true}, []SkillSetItem{{"a", true}}},
		{"malformed subs ignored", dev, vis("a"), nil, []Subscription{{}, {ArtifactID: "a", FolderID: "f"}}, nil, nil},
		{"baseline for unknown candidate", dev, vis("a"), []Baseline{{"zz", groups("dev"), BaselineRequired}}, nil, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveSkillSet(tc.actor, tc.cands, tc.bases, tc.subs, tc.hidden)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
			// Only the candidates SkillSetSources names are needed: the set from them is the same.
			if fromSources := ResolveSkillSet(tc.actor, fromSources(tc.actor, tc.cands, tc.bases, tc.subs, tc.hidden), tc.bases, tc.subs, tc.hidden); !slices.Equal(fromSources, tc.want) {
				t.Fatalf("from the sources got %+v want %+v", fromSources, tc.want)
			}
		})
	}
}

// fromSources keeps the candidates with an id or in a folder SkillSetSources names.
func fromSources(actor kernel.Actor, cands []Candidate, bases []Baseline, subs []Subscription, hidden map[string]bool) []Candidate {
	ids, folders := SkillSetSources(actor, bases, subs, hidden)
	var out []Candidate
	for _, c := range cands {
		if slices.Contains(ids, c.ArtifactID) || (c.FolderID != "" && slices.Contains(folders, c.FolderID)) {
			out = append(out, c)
		}
	}
	return out
}

func TestSkillSetSources(t *testing.T) {
	dev := kernel.Actor{UserID: "u1", Groups: []string{"dev"}}
	tests := []struct {
		name             string
		actor            kernel.Actor
		bases            []Baseline
		subs             []Subscription
		hidden           map[string]bool
		wantIDs, wantFdr []string
	}{
		{"nothing", dev, nil, nil, nil, []string{}, []string{}},
		{"required hidden is a source", dev, []Baseline{{"a", groups("dev"), BaselineRequired}}, nil, map[string]bool{"a": true}, []string{"a"}, []string{}},
		{"default hidden is not", dev, []Baseline{{"a", groups("dev"), BaselineDefault}}, nil, map[string]bool{"a": true}, []string{}, []string{}},
		{"default hidden but subscribed is", dev, []Baseline{{"a", groups("dev"), BaselineDefault}}, []Subscription{{ArtifactID: "a"}}, map[string]bool{"a": true}, []string{"a"}, []string{}},
		{"baseline of another group is not", dev, []Baseline{{"a", groups("ops"), BaselineRequired}}, nil, nil, []string{}, []string{}},
		{"admin gets every baseline", kernel.Actor{Admin: true}, []Baseline{{"b", groups("ops"), BaselineDefault}, {"a", groups("ops"), BaselineRequired}}, nil, nil, []string{"a", "b"}, []string{}},
		{"baseline and folder overlap", dev, []Baseline{{"a", groups("dev"), BaselineDefault}}, []Subscription{{FolderID: "f"}, {ArtifactID: "a"}, {FolderID: "g"}, {FolderID: "f"}}, nil, []string{"a"}, []string{"f", "g"}},
		{"malformed subs ignored", dev, nil, []Subscription{{}, {ArtifactID: "a", FolderID: "f"}}, nil, []string{}, []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ids, folders := SkillSetSources(tc.actor, tc.bases, tc.subs, tc.hidden)
			if !slices.Equal(ids, tc.wantIDs) || !slices.Equal(folders, tc.wantFdr) {
				t.Fatalf("got %v %v want %v %v", ids, folders, tc.wantIDs, tc.wantFdr)
			}
		})
	}
}
