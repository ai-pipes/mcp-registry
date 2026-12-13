package http_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
)

func (f *fakeService) SetBaseline(ctx context.Context, cmd artifacts.SetBaselineCommand) error {
	f.written(ctx, "SetBaseline")
	f.baseline = cmd
	return f.err
}

func (f *fakeService) RemoveBaseline(ctx context.Context, cmd artifacts.BaselineCommand) error {
	f.written(ctx, "RemoveBaseline")
	f.baselineCmd = cmd
	return f.err
}

func (f *fakeService) ListBaselines(_ context.Context, p artifacts.Principal) ([]artifacts.BaselineView, error) {
	f.calls = append(f.calls, "ListBaselines")
	f.asked = p
	return f.baselines, f.err
}

func (f *fakeService) Subscribe(ctx context.Context, cmd artifacts.SubscriptionCommand) error {
	f.written(ctx, "Subscribe")
	f.subscription = cmd
	return f.err
}

func (f *fakeService) Unsubscribe(ctx context.Context, cmd artifacts.SubscriptionCommand) error {
	f.written(ctx, "Unsubscribe")
	f.subscription = cmd
	return f.err
}

func (f *fakeService) SetHidden(ctx context.Context, cmd artifacts.HideCommand) error {
	f.written(ctx, "SetHidden")
	f.hide = cmd
	return f.err
}

func (f *fakeService) SkillSetFor(_ context.Context, p artifacts.Principal) ([]artifacts.SkillSetEntry, error) {
	f.calls = append(f.calls, "SkillSetFor")
	f.asked = p
	return f.skillSet, f.err
}

func (f *fakeService) MyChoices(_ context.Context, p artifacts.Principal) (artifacts.Choices, error) {
	f.calls = append(f.calls, "MyChoices")
	f.asked = p
	return f.choices, f.err
}

func TestSkillSetAndChoices(t *testing.T) {
	e := newEnv(t)
	v := artifacts.Version{Number: 3, State: artifacts.StatePublished}
	v.Parsed.Name, v.Parsed.Description = "deploy", "Deploys"
	e.svc.skillSet = []artifacts.SkillSetEntry{
		{Slug: "deploy", FolderSlug: "general", FolderName: "General", Required: true, Current: v},
	}
	got := e.do("GET", "/api/skill-set", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	validList(t, "SkillSetEntry", got.Body)
	if got.Body != `[{"slug":"deploy","folder":{"slug":"general","name":"General"},"name":"deploy","description":"Deploys","version":3,"required":true}]` {
		t.Fatalf("body %s", got.Body)
	}
	if e.svc.asked.UserID != member.UserID {
		t.Fatalf("principal %+v", e.svc.asked)
	}
	e.svc.skillSet = nil
	wantReply(t, e.do("GET", "/api/skill-set", nil), 200, `[]`)

	e.svc.choices = artifacts.Choices{Skills: []string{"deploy"}, Folders: []string{"team-a"}}
	got = e.do("GET", "/api/skill-set/choices", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "SkillSetChoices", got.Body)
	wantReply(t, got, 200, `{"skills":["deploy"],"folders":["team-a"],"hidden":[]}`)
	e.svc.choices = artifacts.Choices{}
	wantReply(t, e.do("GET", "/api/skill-set/choices", nil), 200, `{"skills":[],"folders":[],"hidden":[]}`)
}

func TestSubscriptionRequestExactlyOne(t *testing.T) {
	e := newEnv(t)
	wantReply(t, e.do("POST", "/api/skill-set/subscribe", map[string]any{"folder": "b"}), 204, "")
	if s := e.svc.subscription; !reflect.DeepEqual(s, artifacts.SubscriptionCommand{Principal: member, FolderSlug: "b"}) {
		t.Fatalf("command %+v", s)
	}
	wantReply(t, e.do("POST", "/api/skill-set/unsubscribe", map[string]any{"skill": "a"}), 204, "")
	if s := e.svc.subscription; !reflect.DeepEqual(s, artifacts.SubscriptionCommand{Principal: member, SkillSlug: "a"}) || e.svc.calls[len(e.svc.calls)-1] != "Unsubscribe" {
		t.Fatalf("command %+v (%v)", s, e.svc.calls)
	}
	e.svc.calls = nil
	for _, body := range []string{`{}`, `{"skill":"a","folder":"b"}`, `{"skill":null}`} {
		wantReply(t, e.do("POST", "/api/skill-set/subscribe", body), 422, errBody("invalid_request", "skill: give exactly one of skill or folder"))
	}
	wantCode(t, e.do("POST", "/api/skill-set/subscribe", `{"skill":"A b"}`), 422, "invalid_request")
	wantCode(t, e.do("POST", "/api/skill-set/unsubscribe", `{"folder":"../x"}`), 422, "invalid_request")
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	t.Run("the use case's refusal", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("not_found", `skill "a" not found`)
		defer func() { e.svc.err = nil }()
		wantReply(t, e.do("POST", "/api/skill-set/subscribe", map[string]any{"skill": "a"}), 404, errBody("not_found", `skill "a" not found`))
	})
}

func TestSetHidden(t *testing.T) {
	e := newEnv(t)
	wantReply(t, e.do("PUT", "/api/skill-set/hidden/deploy", map[string]any{"hidden": true}), 204, "")
	if h := e.svc.hide; !reflect.DeepEqual(h, artifacts.HideCommand{Principal: member, Slug: "deploy", Hidden: true}) {
		t.Fatalf("command %+v", h)
	}
	e.svc.calls = nil
	wantReply(t, e.do("PUT", "/api/skill-set/hidden/deploy", map[string]any{}), 422, errBody("invalid_request", "hidden: is required"))
	wantReply(t, e.do("PUT", "/api/skill-set/hidden/deploy", map[string]any{"hidden": "yes"}), 422, errBody("invalid_request", "hidden: invalid type"))
	wantReply(t, e.do("PUT", "/api/skill-set/hidden/Deploy", map[string]any{"hidden": true}), 404, errBody("not_found", `skill "Deploy" not found`))
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
}

func TestBaselines(t *testing.T) {
	e := newEnv(t)
	asAdmin := func(method, path string, body any) reply { return e.do(method, path, body, who, "admin") }

	wantReply(t, asAdmin("PUT", "/api/baselines/deploy", map[string]any{"access": map[string]any{"kind": "groups", "groups": []string{"dev"}}, "mode": "required"}), 204, "")
	want := artifacts.SetBaselineCommand{Principal: admin, Slug: "deploy", Access: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}}, Mode: artifacts.BaselineRequired}
	if b := e.svc.baseline; !reflect.DeepEqual(b, want) {
		t.Fatalf("command %+v", b)
	}
	wantReply(t, asAdmin("DELETE", "/api/baselines/deploy", nil), 204, "")
	if b := e.svc.baselineCmd; !reflect.DeepEqual(b, artifacts.BaselineCommand{Principal: admin, Slug: "deploy"}) {
		t.Fatalf("command %+v", b)
	}

	e.svc.baselines = []artifacts.BaselineView{
		{Slug: "deploy", FolderSlug: "general", FolderName: "General", Access: kernel.Access{Kind: kernel.AccessAll}, Mode: artifacts.BaselineDefault},
		{Slug: "review", FolderSlug: "team-a", FolderName: "Team A", Access: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}, Users: []string{member.UserID}}, Mode: artifacts.BaselineRequired},
	}
	got := asAdmin("GET", "/api/baselines", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	validList(t, "Baseline", got.Body)
	if got.Body != `[{"skill":"deploy","folder":"general","access":{"kind":"all"},"mode":"default"},`+
		`{"skill":"review","folder":"team-a","access":{"kind":"groups","groups":["dev"],"users":["`+member.UserID+`"]},"mode":"required"}]` {
		t.Fatalf("body %s", got.Body)
	}
	if e.svc.asked.UserID != admin.UserID {
		t.Fatalf("principal %+v", e.svc.asked)
	}
	e.svc.baselines = nil
	wantReply(t, asAdmin("GET", "/api/baselines", nil), 200, `[]`)

	t.Run("a member is refused", func(t *testing.T) {
		e.svc.calls = nil
		wantReply(t, e.do("PUT", "/api/baselines/deploy", map[string]any{"access": map[string]any{"kind": "all"}, "mode": "required"}), 403, errBody("forbidden", "admin only"))
		if len(e.svc.calls) != 0 {
			t.Fatalf("the service was reached: %v", e.svc.calls)
		}
	})
	t.Run("bad bodies", func(t *testing.T) {
		e.svc.calls = nil
		wantReply(t, asAdmin("PUT", "/api/baselines/deploy", map[string]any{"access": map[string]any{"kind": "groups", "groups": []string{}}, "mode": "default"}), 422,
			errBody("invalid_request", "access.groups: must have 1-100 items"))
		wantReply(t, asAdmin("PUT", "/api/baselines/deploy", map[string]any{"mode": "default"}), 422, errBody("invalid_request", "access: is required"))
		wantReply(t, asAdmin("PUT", "/api/baselines/deploy", map[string]any{"access": map[string]any{"kind": "all"}}), 422, errBody("invalid_request", "mode: is required"))
		wantReply(t, asAdmin("PUT", "/api/baselines/deploy", map[string]any{"access": map[string]any{"kind": "all"}, "mode": "always"}), 422,
			errBody("invalid_request", "mode: must be one of default, required"))
		wantReply(t, asAdmin("PUT", "/api/baselines/Deploy", map[string]any{"access": map[string]any{"kind": "all"}, "mode": "default"}), 404, errBody("not_found", `skill "Deploy" not found`))
		if len(e.svc.calls) != 0 {
			t.Fatalf("the service was reached: %v", e.svc.calls)
		}
	})
	t.Run("an unknown person is the use case's invalid_access", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("invalid_access", "unknown user "+admin.UserID)
		defer func() { e.svc.err = nil }()
		got := asAdmin("PUT", "/api/baselines/deploy", map[string]any{"access": map[string]any{"kind": "groups", "groups": []string{}, "users": []string{admin.UserID}}, "mode": "default"})
		wantCode(t, got, 422, "invalid_access")
		if !strings.Contains(got.Body, admin.UserID) {
			t.Fatalf("body %s", got.Body)
		}
	})
}
