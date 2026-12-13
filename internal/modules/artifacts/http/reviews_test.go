package http_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
)

func (f *fakeService) ApproveVersion(ctx context.Context, cmd artifacts.ReviewCommand) (artifacts.VersionView, error) {
	f.written(ctx, "ApproveVersion")
	f.review = cmd
	return sampleVersion(), f.err
}

func (f *fakeService) RejectVersion(ctx context.Context, cmd artifacts.ReviewCommand) (artifacts.VersionView, error) {
	f.written(ctx, "RejectVersion")
	f.review = cmd
	v := sampleVersion()
	v.Number, v.State, v.PublishedAt = 0, artifacts.StateRejected, nil
	return v, f.err
}

func (f *fakeService) PendingReviews(_ context.Context, p artifacts.Principal) ([]artifacts.ReviewItem, error) {
	f.calls = append(f.calls, "PendingReviews")
	f.asked = p
	return f.pendingItems, f.err
}

const versionID = "0b9f7c1e-2d4a-4c6b-9e8f-1a2b3c4d5e6f"

func TestPendingReviews(t *testing.T) {
	e := newEnv(t)
	pending := sampleVersion()
	pending.Number, pending.State, pending.PublishedAt, pending.BaseVersion = 0, artifacts.StatePending, nil, 1
	a := sampleView()
	a.Pending = &pending
	e.svc.pendingItems = []artifacts.ReviewItem{{Artifact: a, Pending: pending}}
	got := e.do("GET", "/api/reviews", nil)
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	validList(t, "ReviewItem", got.Body)
	if e.svc.asked.UserID != member.UserID {
		t.Fatalf("principal %+v", e.svc.asked)
	}
	if !strings.Contains(got.Body, `"artifact":{"kind":"skill","slug":"deploy"`) || !strings.Contains(got.Body, `"hasPending":true`) ||
		!strings.Contains(got.Body, `"pending":{"id":"`) || !strings.Contains(got.Body, `"state":"pending"`) || strings.Contains(got.Body, `"current"`) {
		t.Fatalf("body %s", got.Body)
	}
	e.svc.pendingItems = nil
	wantReply(t, e.do("GET", "/api/reviews", nil), 200, `[]`)
}

// TestApproveStale: a stale review is the use case's version_conflict (409); review rights are the
// folder's, so a member's call reaches the use case.
func TestApproveStale(t *testing.T) {
	e := newEnv(t)
	note := "looks good"
	got := e.do("POST", "/api/artifacts/skill/deploy/approve", map[string]any{"versionId": versionID, "note": note})
	if got.Status != 200 {
		t.Fatalf("got %d %s", got.Status, got.Body)
	}
	valid(t, "ArtifactVersionResponse", got.Body)
	r := e.svc.review
	if r.UserID != member.UserID || r.Kind != artifacts.KindSkill || r.Slug != "deploy" || r.VersionID != versionID || r.Note == nil || *r.Note != note {
		t.Fatalf("command %+v", r)
	}
	if !strings.Contains(got.Body, `"kind":"skill","slug":"deploy"`) {
		t.Fatalf("body %s", got.Body)
	}

	t.Run("reject without a note", func(t *testing.T) {
		got := e.do("POST", "/api/artifacts/subagent/deploy/reject", map[string]any{"versionId": versionID})
		if got.Status != 200 {
			t.Fatalf("got %d %s", got.Status, got.Body)
		}
		valid(t, "ArtifactVersionResponse", got.Body)
		if r := e.svc.review; r.Kind != artifacts.KindSubagent || r.Note != nil || e.svc.calls[len(e.svc.calls)-1] != "RejectVersion" {
			t.Fatalf("command %+v (%v)", r, e.svc.calls)
		}
		if !strings.Contains(got.Body, `"state":"rejected"`) || !strings.Contains(got.Body, `"number":null`) {
			t.Fatalf("body %s", got.Body)
		}
	})
	t.Run("stale", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("version_conflict", `skill "deploy" changed: the pending version is another one`)
		defer func() { e.svc.err = nil }()
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/approve", map[string]any{"versionId": versionID}), 409, "version_conflict")
	})
	t.Run("the folder's refusal", func(t *testing.T) {
		e.svc.err = kernel.NewDomainError("forbidden", `you may not review in folder "general"`)
		defer func() { e.svc.err = nil }()
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/approve", map[string]any{"versionId": versionID}), 403, "forbidden")
	})
	e.svc.calls = nil
	t.Run("bad bodies", func(t *testing.T) {
		wantReply(t, e.do("POST", "/api/artifacts/skill/deploy/approve", map[string]any{"versionId": versionID, "note": strings.Repeat("x", 2001)}), 422,
			errBody("invalid_request", "note: must be at most 2000 characters"))
		wantReply(t, e.do("POST", "/api/artifacts/skill/deploy/approve", map[string]any{}), 422, errBody("invalid_request", "versionId: is required"))
		wantReply(t, e.do("POST", "/api/artifacts/skill/deploy/reject", map[string]any{"versionId": "v1"}), 422, errBody("invalid_request", "versionId: must be a UUID"))
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/approve", map[string]any{"versionId": 1}), 422, "invalid_request")
		wantCode(t, e.do("POST", "/api/artifacts/skill/deploy/approve", `{bad`), 422, "invalid_request")
	})
	if len(e.svc.calls) != 0 {
		t.Fatalf("the service was reached: %v", e.svc.calls)
	}
	t.Run("the write is detached", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		e.svc.onWrite = cancel
		defer func() { e.svc.onWrite = nil }()
		e.send(newRequest(t, "POST", "/api/artifacts/skill/deploy/approve", map[string]any{"versionId": versionID}).WithContext(ctx))
		if e.svc.writeCtxErr != nil {
			t.Fatalf("ctx %v", e.svc.writeCtxErr)
		}
	})
}
