package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

type fakeSectionPublisher struct {
	calls [][]app.Section
	err   error
}

func (f *fakeSectionPublisher) PublishSections(_ context.Context, sections []app.Section) error {
	f.calls = append(f.calls, sections)
	return f.err
}

func TestPublishSectionsWithoutAPublisherDoesNothing(t *testing.T) {
	if err := app.PublishSections(context.Background(), app.Deps{}, []app.Section{{Name: "git", Title: "Git"}}); err != nil {
		t.Fatal(err)
	}
}

func TestPublishSectionsHandsTheListToThePort(t *testing.T) {
	boom := errors.New("boom")
	p := &fakeSectionPublisher{err: boom}
	list := []app.Section{{Name: "jira", Title: "Jira"}, {Name: "git", Title: "Git"}}
	if err := app.PublishSections(context.Background(), app.Deps{Sections: p}, list); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(p.calls) != 1 || !slices.Equal(p.calls[0], list) {
		t.Fatalf("calls = %v", p.calls)
	}
}
