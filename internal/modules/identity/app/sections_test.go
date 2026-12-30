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
	as    []string
	err   error
}

func (f *fakeSectionPublisher) PublishSections(_ context.Context, c app.ResourceCredentials, sections []app.Section) error {
	f.as = append(f.as, c.ID)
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
	if err := app.PublishSections(context.Background(), app.Deps{Sections: p, Trust: &fakeTrust{Snap: app.EcosystemSnapshot{
		Resource: &app.ResourceCredentials{ID: "res-1"},
	}}}, list); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(p.calls) != 1 || !slices.Equal(p.calls[0], list) || !slices.Equal(p.as, []string{"res-1"}) {
		t.Fatalf("calls = %v", p.calls)
	}
}

func TestPublishSectionsNeedsTheSnapshotsKey(t *testing.T) {
	p := &fakeSectionPublisher{}
	for _, trust := range []app.EcosystemTrust{nil, &fakeTrust{Snap: app.EcosystemSnapshot{Configured: true}}} {
		if err := app.PublishSections(context.Background(), app.Deps{Sections: p, Trust: trust}, nil); err != nil {
			t.Fatal(err)
		}
	}
	boom := errors.New("boom")
	err := app.PublishSections(context.Background(), app.Deps{Sections: p, Trust: &fakeTrust{Err: boom}}, nil)
	if !errors.Is(err, boom) || len(p.calls) != 0 {
		t.Fatalf("err = %v, calls = %v", err, p.calls)
	}
}
