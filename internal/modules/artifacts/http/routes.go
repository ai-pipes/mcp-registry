package http

import (
	"context"
	"fmt"
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// TokenPrefixes are the paths where an `sk_` token opens the REST API (as well as a session): the
// composition gives them to httpx.CSRF, and every one carries the Auth guard here.
var TokenPrefixes = []string{"/api/artifacts", "/api/folders", "/api/reviews", "/api/skill-set", "/api/baselines"}

// UploadPrefix is where artifact uploads arrive: the composition gives it the large body limit.
const UploadPrefix = "/api/artifacts"

// jsonBodyLimit caps a JSON request body under /api/artifacts (restore, move, approve, reject):
// the upload prefix's 11 MiB cap covers every route there, so these handlers cut their own bodies
// at the REST default of 1 MiB (413 limit_exceeded beyond). The other prefixes have that default.
const jsonBodyLimit = 1 << 20

// decodeJSON is httpx.DecodeJSON over the body cut at jsonBodyLimit.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, jsonBodyLimit)
	}
	return httpx.DecodeJSON(r, dst)
}

// searchLimit is how many hits a REST search answers with: the most the artifacts search allows
// (its candidate count), so a caller never asks for more than the re-check can fill.
const searchLimit = 50

// The page size of a listing: packages/contracts/src/artifacts.ts.
const (
	defaultListLimit = 100
	maxListLimit     = 500
)

// Guards are what the routes take from the identity module: the middleware that demands a session
// or an `sk_` token, the one that demands an admin (run after Auth), the one that demands that
// the principal came with a signed-in session rather than a token (run after Auth; SessionOnly)
// and the way to read the principal Auth stored.
type Guards struct {
	Auth, Admin, Session httpx.Middleware
	Principal            func(*http.Request) (identity.Principal, bool)
}

// SessionOnly refuses, with 403 forbidden "this action needs a signed-in session", a principal
// that did not come with a signed-in session (an `sk_` token's): administration and review are
// never open to tokens, an admin's included (least privilege; 2.x tokens never reach an admin
// route). A request without a principal is 401 unauthenticated `sign in required`, as the routes
// answer it (the guard does not rely on running after Auth).
func SessionOnly(principal func(*http.Request) (identity.Principal, bool)) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := principal(r)
			if !ok {
				httpx.WriteError(w, "unauthenticated", "sign in required")
				return
			}
			if p.Via != identity.ViaSession {
				httpx.WriteError(w, "forbidden", "this action needs a signed-in session")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Service is what the handlers call of the artifacts root (*artifacts.Service), so that tests can
// put a fake behind the routes.
type Service interface {
	CreateArtifact(ctx context.Context, cmd artifacts.CreateArtifactCommand) (artifacts.VersionView, error)
	SubmitVersion(ctx context.Context, cmd artifacts.SubmitVersionCommand) (artifacts.VersionView, error)
	RestoreVersion(ctx context.Context, cmd artifacts.RestoreVersionCommand) (artifacts.VersionView, error)
	ArchiveArtifact(ctx context.Context, cmd artifacts.ArtifactCommand) error
	UnarchiveArtifact(ctx context.Context, cmd artifacts.ArtifactCommand) error
	MoveArtifact(ctx context.Context, cmd artifacts.MoveArtifactCommand) error
	GetArtifact(ctx context.Context, p artifacts.Principal, kind artifacts.Kind, slug string) (artifacts.ArtifactView, error)
	ListArtifacts(ctx context.Context, q artifacts.ListQuery) (artifacts.ArtifactPage, error)
	History(ctx context.Context, p artifacts.Principal, kind artifacts.Kind, slug string) ([]artifacts.VersionView, error)
	GetVersion(ctx context.Context, p artifacts.Principal, kind artifacts.Kind, slug string, number int) (artifacts.VersionView, error)
	GetFile(ctx context.Context, p artifacts.Principal, kind artifacts.Kind, slug string, version int, path string) ([]byte, artifacts.ManifestEntry, error)
	DiffVersions(ctx context.Context, q artifacts.DiffQuery) ([]artifacts.FileDiff, error)
	CheckVersion(ctx context.Context, q artifacts.ChecksQuery) (artifacts.CheckReport, error)
	SearchArtifacts(ctx context.Context, q artifacts.SearchQuery) (artifacts.SearchResult, error)

	PendingReviews(ctx context.Context, p artifacts.Principal) ([]artifacts.ReviewItem, error)
	ApproveVersion(ctx context.Context, cmd artifacts.ReviewCommand) (artifacts.VersionView, error)
	RejectVersion(ctx context.Context, cmd artifacts.ReviewCommand) (artifacts.VersionView, error)

	ListFolders(ctx context.Context, p artifacts.Principal, status string) ([]artifacts.FolderListing, error)
	CreateFolder(ctx context.Context, cmd artifacts.CreateFolderCommand) (artifacts.FolderListing, error)
	EditFolder(ctx context.Context, cmd artifacts.EditFolderCommand) (artifacts.FolderListing, error)
	SetFolderPolicy(ctx context.Context, cmd artifacts.SetFolderPolicyCommand) (artifacts.FolderListing, error)
	ArchiveFolder(ctx context.Context, cmd artifacts.FolderCommand) (artifacts.FolderListing, error)
	UnarchiveFolder(ctx context.Context, cmd artifacts.FolderCommand) (artifacts.FolderListing, error)

	SkillSetFor(ctx context.Context, p artifacts.Principal) ([]artifacts.SkillSetEntry, error)
	MyChoices(ctx context.Context, p artifacts.Principal) (artifacts.Choices, error)
	Subscribe(ctx context.Context, cmd artifacts.SubscriptionCommand) error
	Unsubscribe(ctx context.Context, cmd artifacts.SubscriptionCommand) error
	SetHidden(ctx context.Context, cmd artifacts.HideCommand) error
	ListBaselines(ctx context.Context, p artifacts.Principal) ([]artifacts.BaselineView, error)
	SetBaseline(ctx context.Context, cmd artifacts.SetBaselineCommand) error
	RemoveBaseline(ctx context.Context, cmd artifacts.BaselineCommand) error
	CheckBaseline(ctx context.Context, q artifacts.BaselineCheckQuery) (artifacts.BaselineCheck, error)
	ExplainAccess(ctx context.Context, q artifacts.AccessQuery) (artifacts.ArtifactAccess, error)
}

// Routes is everything the artifacts module serves under /api, guarded by identity's
// RequireSessionOrToken.
func Routes(svc *identity.Service, art *artifacts.Service) ([]httpx.Route, []httpx.Prefix) {
	return RoutesWith(Guards{
		Auth: svc.RequireSessionOrToken(), Admin: identity.RequireAdmin(), Session: SessionOnly(identity.PrincipalOf),
		Principal: identity.PrincipalOf,
	}, art)
}

// RoutesWith is Routes over the given guards and service. Every token prefix carries g.Auth, so
// an unknown path under one gets the guard's answer before the 404. The administration routes
// (folder changes, baselines, who may see an artifact) carry g.Admin too, so a member is refused before the body or the
// slug is read; reviewing is the folder's right, not an admin's, and is decided by the use case.
// Both kinds also carry g.Session (before g.Admin): a token never administers or reviews.
func RoutesWith(g Guards, art Service) ([]httpx.Route, []httpx.Prefix) {
	h := &handlers{g: g, art: art}
	fn := func(f func(http.ResponseWriter, *http.Request)) http.Handler { return http.HandlerFunc(f) }
	session := func(f func(http.ResponseWriter, *http.Request)) http.Handler { return httpx.Chain(fn(f), g.Session) }
	admin := func(f func(http.ResponseWriter, *http.Request)) http.Handler {
		return httpx.Chain(fn(f), g.Session, g.Admin)
	}
	routes := []httpx.Route{
		{Method: "GET", Path: "/api/artifacts/{kind}", Handler: fn(h.list)},
		{Method: "POST", Path: "/api/artifacts/{kind}", Handler: fn(h.create)},
		{Method: "GET", Path: "/api/artifacts/{kind}/{slug}", Handler: fn(h.get)},
		{Method: "PUT", Path: "/api/artifacts/{kind}/{slug}", Handler: fn(h.publish)},
		{Method: "GET", Path: "/api/artifacts/{kind}/{slug}/history", Handler: fn(h.history)},
		{Method: "GET", Path: "/api/artifacts/{kind}/{slug}/versions/{number}", Handler: fn(h.version)},
		{Method: "GET", Path: "/api/artifacts/{kind}/{slug}/file", Handler: fn(h.file)},
		{Method: "GET", Path: "/api/artifacts/{kind}/{slug}/diff", Handler: fn(h.diff)},
		{Method: "GET", Path: "/api/artifacts/{kind}/{slug}/checks", Handler: fn(h.checks)},
		{Method: "POST", Path: "/api/artifacts/{kind}/{slug}/restore", Handler: fn(h.restore)},
		{Method: "POST", Path: "/api/artifacts/{kind}/{slug}/archive", Handler: fn(h.archive)},
		{Method: "POST", Path: "/api/artifacts/{kind}/{slug}/unarchive", Handler: fn(h.unarchive)},
		{Method: "POST", Path: "/api/artifacts/{kind}/{slug}/move", Handler: fn(h.move)},
		{Method: "POST", Path: "/api/artifacts/{kind}/{slug}/approve", Handler: session(h.approve)},
		{Method: "POST", Path: "/api/artifacts/{kind}/{slug}/reject", Handler: session(h.reject)},
		{Method: "GET", Path: "/api/artifacts/{kind}/{slug}/access", Handler: admin(h.access)},
		{Method: "GET", Path: "/api/reviews", Handler: fn(h.pendingReviews)},

		{Method: "GET", Path: "/api/folders", Handler: fn(h.listFolders)},
		{Method: "POST", Path: "/api/folders", Handler: admin(h.createFolder)},
		{Method: "PUT", Path: "/api/folders/{slug}", Handler: admin(h.editFolder)},
		{Method: "PUT", Path: "/api/folders/{slug}/policy", Handler: admin(h.setFolderPolicy)},
		{Method: "DELETE", Path: "/api/folders/{slug}/policy", Handler: admin(h.clearFolderPolicy)},
		{Method: "POST", Path: "/api/folders/{slug}/archive", Handler: admin(h.archiveFolder)},
		{Method: "POST", Path: "/api/folders/{slug}/unarchive", Handler: admin(h.unarchiveFolder)},

		{Method: "GET", Path: "/api/skill-set", Handler: fn(h.skillSet)},
		{Method: "GET", Path: "/api/skill-set/choices", Handler: fn(h.choices)},
		{Method: "POST", Path: "/api/skill-set/subscribe", Handler: fn(h.subscribe)},
		{Method: "POST", Path: "/api/skill-set/unsubscribe", Handler: fn(h.unsubscribe)},
		{Method: "PUT", Path: "/api/skill-set/hidden/{slug}", Handler: fn(h.setHidden)},
		{Method: "GET", Path: "/api/baselines", Handler: admin(h.listBaselines)},
		{Method: "PUT", Path: "/api/baselines/{slug}", Handler: admin(h.setBaseline)},
		{Method: "POST", Path: "/api/baselines/{slug}/check", Handler: admin(h.checkBaseline)},
		{Method: "DELETE", Path: "/api/baselines/{slug}", Handler: admin(h.removeBaseline)},
	}
	prefixes := make([]httpx.Prefix, 0, len(TokenPrefixes))
	for _, p := range TokenPrefixes {
		prefixes = append(prefixes, httpx.Prefix{Path: p, Middleware: []httpx.Middleware{g.Auth}})
	}
	return routes, prefixes
}

type handlers struct {
	g   Guards
	art Service
}

func (h *handlers) principal(w http.ResponseWriter, r *http.Request) (identity.Principal, bool) {
	p, ok := h.g.Principal(r)
	if !ok {
		httpx.WriteError(w, "unauthenticated", "sign in required")
	}
	return p, ok
}

// kindParam is the {kind} of the route as a known kind; any other value (one that decodes to a
// slash or a dot segment included) is answered not_found here.
func kindParam(w http.ResponseWriter, r *http.Request) (artifacts.Kind, bool) {
	kind := artifacts.Kind(httpx.PathParam(r, "kind"))
	if _, err := domain.SpecFor(kind); err != nil {
		notFound(w, "unknown artifact kind")
		return "", false
	}
	return kind, true
}

// target is who is asking and which artifact the route names. The kind and the slug go through
// the domain's parsers: a slug that is not one (a NUL, a slash or a dot segment the router
// decoded, upper case) names no artifact and gets the answer of an unknown one.
func (h *handlers) target(w http.ResponseWriter, r *http.Request) (p identity.Principal, kind artifacts.Kind, slug string, ok bool) {
	if p, ok = h.principal(w, r); !ok {
		return p, "", "", false
	}
	if kind, ok = kindParam(w, r); !ok {
		return p, "", "", false
	}
	slug = httpx.PathParam(r, "slug")
	if _, err := domain.ParseSlug(slug); err != nil {
		notFound(w, fmt.Sprintf("%s %q not found", kind, slug))
		return p, "", "", false
	}
	return p, kind, slug, true
}

// slugParam is the {slug} of a route that names a folder or a skill by itself: a value that is
// not a slug names nothing and gets the answer of a missing one (`<what> "<slug>" not found`, the
// use cases' text).
func (h *handlers) slugParam(w http.ResponseWriter, r *http.Request, what string) (p identity.Principal, slug string, ok bool) {
	if p, ok = h.principal(w, r); !ok {
		return p, "", false
	}
	slug = httpx.PathParam(r, "slug")
	if _, err := domain.ParseSlug(slug); err != nil {
		notFound(w, fmt.Sprintf("%s %q not found", what, slug))
		return p, "", false
	}
	return p, slug, true
}

// detached is the context of a write: the client going away must not leave a change half
// recorded.
func detached(r *http.Request) context.Context { return context.WithoutCancel(r.Context()) }

func notFound(w http.ResponseWriter, message string) { httpx.WriteError(w, "not_found", message) }

func fail(w http.ResponseWriter, r *http.Request, err error) { httpx.WriteDomainError(w, r, err) }

func noContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }
