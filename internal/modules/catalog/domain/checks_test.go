package domain_test

import (
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func TestToolTextsAreWhatAnAgentReads(t *testing.T) {
	title := "Title"
	s := domain.ToolSnapshot{
		Name: "create", Title: &title, Description: "Creates",
		InputSchema: []byte(`{"type":"object","properties":{"b":{"enum":["x",1,null]},"a":{"description":"hid\u202Eden"}}}`),
	}
	want := []domain.ToolText{
		{"name", "create"},
		{"title", "Title"},
		{"description", "Creates"},
		{"inputSchema", "properties\na\ndescription\nhid\u202Eden\nb\nenum\nx\ntype\nobject"},
	}
	if got := s.Texts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("texts = %q", got)
	}
}
