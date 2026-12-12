package upstream

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// ListTools reports whether the upstream announced tools.listChanged: true (design Part H), from
// initialize in the classic era and from server/discover in the modern one; only a JSON true counts.
func TestListToolsReportsListChanged(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*cfg)
		want bool
	}{
		{"legacy true", func(c *cfg) { c.caps = `{"tools":{"listChanged":true}}` }, true},
		{"legacy empty", func(c *cfg) { c.caps = `{"tools":{}}` }, false},
		{"legacy false", func(c *cfg) { c.caps = `{"tools":{"listChanged":false}}` }, false},
		{"legacy a string", func(c *cfg) { c.caps = `{"tools":{"listChanged":"true"}}` }, false},
		{"legacy no tools", func(c *cfg) { c.noTools = true }, false},
		{"modern true", func(c *cfg) { c.modern, c.caps = true, `{"tools":{"listChanged":true}}` }, true},
		{"modern empty", func(c *cfg) { c.modern = true }, false},
		{"dual true", func(c *cfg) { c.dual, c.caps = true, `{"tools":{"listChanged":true}}` }, true},
		// a modern verdict from an error code (-32022 naming 2026-07-28): no capabilities read
		{"modern from an error code", func(c *cfg) {
			c.modern, c.discoverStatus = true, 400
			c.discoverBody = `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"x","data":{"supported":["2026-07-28"]}}}`
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			f.set(func(cf *cfg) { cf.tools = rawTools(1); c.set(cf) })
			listed, err := newClient().ListTools(context.Background(), target(f))
			if err != nil {
				t.Fatal(err)
			}
			if listed.ToolsListChanged != c.want {
				t.Fatalf("ToolsListChanged %v, want %v", listed.ToolsListChanged, c.want)
			}
		})
	}
}

func TestToolsCapsOf(t *testing.T) {
	for raw, want := range map[string][2]bool{
		``:                             {false, false},
		`null`:                         {false, false},
		`{}`:                           {true, false},
		`{"listChanged":true}`:         {true, true},
		`{"listChanged":1}`:            {true, false},
		`{"listChanged":true,"x":[1]}`: {true, true},
		`[]`:                           {true, false},
	} {
		present, changed := toolsCapsOf(json.RawMessage(raw))
		if present != want[0] || changed != want[1] {
			t.Errorf("%q: %v %v, want %v", raw, present, changed, want)
		}
	}
	var _ kernel.UpstreamToolList
}
