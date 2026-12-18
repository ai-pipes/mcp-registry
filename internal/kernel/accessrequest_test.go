package kernel_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func numberedGroups(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "g" + strconv.Itoa(i)
	}
	return out
}

func TestAccessRequestIssues(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		access kernel.Access
		want   []kernel.AccessIssue
	}{
		{"all", "access", kernel.Access{Kind: kernel.AccessAll}, nil},
		{"unknown kind is the domain's question", "access", kernel.Access{Kind: "nobody"}, nil},
		{"groups", "access", groupsAccess("dev"), nil},
		{"people only", "access", usersAccess([]string{}, alice), nil},
		{"nobody named", "access", groupsAccess(), []kernel.AccessIssue{{Path: "access.groups", Message: "must have 1-100 items"}}},
		{"nobody named under another prefix", "visibility", usersAccess([]string{}), []kernel.AccessIssue{{Path: "visibility.groups", Message: "must have 1-100 items"}}},
		{"101 groups", "access", groupsAccess(numberedGroups(101)...), []kernel.AccessIssue{{Path: "access.groups", Message: "must have 1-100 items"}}},
		{"101 groups with people", "access", usersAccess(numberedGroups(101), alice), []kernel.AccessIssue{{Path: "access.groups", Message: "must have at most 100 items"}}},
		{"blank group", "reviewers", groupsAccess("dev", ""), []kernel.AccessIssue{{Path: "reviewers.groups.1", Message: "must be 1-200 characters"}}},
		{"201 astral characters", "access", groupsAccess(strings.Repeat("\U0001F600", 201)), []kernel.AccessIssue{{Path: "access.groups.0", Message: "must be 1-200 characters"}}},
		{"200 astral characters", "access", groupsAccess(strings.Repeat("\U0001F600", 200)), nil},
		{"not a UUID", "access", usersAccess([]string{"dev"}, alice, "bob"), []kernel.AccessIssue{{Path: "access.users.1", Message: "must be a UUID"}}},
		{"101 people", "access", usersAccess(nil, make([]string, 101)...), []kernel.AccessIssue{{Path: "access.users", Message: "must have at most 100 items"}}},
		{"groups then people, in schema order", "access", usersAccess([]string{""}, "x"), []kernel.AccessIssue{
			{Path: "access.groups.0", Message: "must be 1-200 characters"}, {Path: "access.users.0", Message: "must be a UUID"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := kernel.AccessRequestIssues(tc.prefix, tc.access)
			if len(got) != len(tc.want) || len(got) > 0 && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := (kernel.AccessIssue{Path: "access.groups", Message: "must have 1-100 items"}).Error(); got != "access.groups: must have 1-100 items" {
		t.Fatalf("Error() = %q", got)
	}
}

type fakePeople struct {
	known []string
	asked [][]string
	err   error
}

func (f *fakePeople) Existing(_ context.Context, ids []string) ([]string, error) {
	f.asked = append(f.asked, ids)
	var out []string
	for _, id := range ids {
		for _, k := range f.known {
			if k == id {
				out = append(out, id)
			}
		}
	}
	return out, f.err
}

func TestCheckPeople(t *testing.T) {
	ctx := context.Background()
	carol := "11111111-2222-4333-8444-555555555555"
	t.Run("nobody new asks nothing", func(t *testing.T) {
		p := &fakePeople{}
		stored := []kernel.Access{usersAccess(nil, alice)}
		if err := kernel.CheckPeople(ctx, p, stored, []kernel.Access{usersAccess(nil, alice), {Kind: kernel.AccessAll}}); err != nil || len(p.asked) != 0 {
			t.Fatalf("err %v, asked %v", err, p.asked)
		}
	})
	t.Run("only the added people, once each, in one call", func(t *testing.T) {
		p := &fakePeople{known: []string{bob, carol}}
		stored := []kernel.Access{usersAccess(nil, alice)}
		next := []kernel.Access{usersAccess(nil, alice, bob), usersAccess(nil, bob, carol)}
		if err := kernel.CheckPeople(ctx, p, stored, next); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(p.asked, [][]string{{bob, carol}}) {
			t.Fatalf("asked %v", p.asked)
		}
	})
	t.Run("the first unknown in the order given", func(t *testing.T) {
		p := &fakePeople{known: []string{bob}}
		err := kernel.CheckPeople(ctx, p, nil, []kernel.Access{usersAccess(nil, carol, bob, alice)})
		wantMsg(t, err, "invalid_access", "unknown user "+carol)
	})
	t.Run("a failure is the error", func(t *testing.T) {
		boom := errors.New("boom")
		err := kernel.CheckPeople(ctx, &fakePeople{err: boom}, nil, []kernel.Access{usersAccess(nil, alice)})
		if !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
	})
}
