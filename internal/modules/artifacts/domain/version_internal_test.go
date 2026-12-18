package domain

import (
	"encoding/json"
	"testing"
)

// The fields are stored as JSON: an empty list that became nil would be null, and the client CLI
// refuses a subagent whose skills are not a list. An absent list (tools: inherit all) stays null.
func TestCloneParsedKeepsEmptyAndAbsentListsApart(t *testing.T) {
	p := cloneParsed(Parsed{Fields: map[string]any{"skills": []string{}, "tools": []string(nil)}})
	got, err := json.Marshal(p.Fields)
	if err != nil || string(got) != `{"skills":[],"tools":null}` {
		t.Fatalf("%s, %v", got, err)
	}
}
