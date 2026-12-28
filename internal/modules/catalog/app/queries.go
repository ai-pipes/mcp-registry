package app

import (
	"context"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// ListServersFor returns the active servers the person may use, in the member's (reduced) view, with
// the tools closed to them by the tools' own rules left out of the count. A server whose every tool is
// closed stays, with 0: the person may have a connection to it that they want to remove.
func ListServersFor(ctx context.Context, deps Deps, p Principal) ([]MemberServerView, error) {
	actor := actorOf(p)
	servers, err := judgedServers(ctx, deps, actor)
	if err != nil {
		return nil, err
	}
	out := []MemberServerView{}
	for _, j := range servers {
		if j.Server.CanBeUsedBy(actor) {
			out = append(out, toMemberServerView(j))
		}
	}
	return out, nil
}

// ServersOf tells an administrator which servers a person or a service account can use, and why:
// every server by slug, disabled ones included. An account without access now (disabled, suspended) is
// judged as if it were back. An unknown id is not_found.
func ServersOf(ctx context.Context, deps Deps, by Principal, userID string) ([]PersonServerView, error) {
	if err := requireAdmin(by); err != nil {
		return nil, err
	}
	subject, err := deps.People.Subject(ctx, by, userID)
	if err != nil {
		return nil, err
	}
	if subject == nil {
		return nil, kernel.NewDomainError(domain.CodeNotFound, "user not found")
	}
	actor := actorOf(*subject)
	servers, err := judgedServers(ctx, deps, actor)
	if err != nil {
		return nil, err
	}
	out := make([]PersonServerView, 0, len(servers))
	for _, j := range servers {
		out = append(out, toPersonServerView(j, actor))
	}
	return out, nil
}

// judgedServer is a server with the refs of its visible tools that their own rules close to one
// person. Whether the person may use the server itself is not judged here.
type judgedServer struct {
	ServerListing
	denied []string
}

// open is how many visible tools the rules leave the person (never below 0: the two reads are not one
// snapshot).
func (j judgedServer) open() int { return max(0, j.ToolCount-len(j.denied)) }

// judgedServers is every server by slug, disabled ones included.
func judgedServers(ctx context.Context, deps Deps, actor domain.Actor) ([]judgedServer, error) {
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := deps.Tools.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	denied := map[string][]string{}
	for _, r := range rules {
		if !domain.ToolRuleAllows(&r.Access, actor) {
			denied[r.Server] = append(denied[r.Server], domain.FormatToolRef(r.Server, r.Name))
		}
	}
	out := make([]judgedServer, 0, len(listing))
	for _, l := range listing {
		out = append(out, judgedServer{ServerListing: l, denied: denied[l.Server.Slug()]})
	}
	return out, nil
}

// ListAllServers is the admin screen: every server, disabled ones included, by slug.
func ListAllServers(ctx context.Context, deps Deps, p Principal) ([]ServerView, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ServerView, 0, len(listing))
	for _, l := range listing {
		out = append(out, toServerView(l.Server, l.ToolCount))
	}
	return out, nil
}

// GetServer is the admin's view of one server. An unknown slug is not_found with the message
// `server not found` (without the slug), as GET /api/servers/:slug answers.
func GetServer(ctx context.Context, deps Deps, p Principal, slug string) (ServerView, error) {
	if err := requireAdmin(p); err != nil {
		return ServerView{}, err
	}
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return ServerView{}, err
	}
	for _, l := range listing {
		if l.Server.Slug() == slug {
			return toServerView(l.Server, l.ToolCount), nil
		}
	}
	return ServerView{}, kernel.NewDomainError(domain.CodeNotFound, "server not found")
}

// SecretLookup is what GetServerSecretFor found.
type SecretLookup string

const (
	// SecretFound means the secret belongs to the caller's configuration and is returned.
	SecretFound SecretLookup = "found"
	// SecretNotSet means the caller's configuration holds, but no secret is set.
	SecretNotSet SecretLookup = "not_set"
	// SecretMoved means the server no longer sends its secret where the caller's target would (another
	// auth kind; for shared_secret another URL; for oauth_user another token URL, revoke URL or
	// client ID), or it is gone. Nothing is opened or returned.
	SecretMoved SecretLookup = "moved"
)

// GetServerSecretFor is the opened server secret for a caller that holds a configuration read
// earlier (target): the secret and the configuration it is judged against come from ONE read of
// the server, and the secret is returned only when it belongs to the target's destination
// (domain Server.SecretGoesTo). An edit that moves the secret clears it in the same write, so the
// stored secret always belongs to the stored configuration and there is no window between two
// reads (nor an ABA: a configuration that changed and came back holds only a secret set for it).
// The status is not judged (the caller has its own rule). A secret no key opens is an error.
func GetServerSecretFor(ctx context.Context, deps Deps, target ServerCallTarget) (kernel.Secret, SecretLookup, error) {
	server, err := deps.Servers.FindBySlug(ctx, target.Slug)
	if err != nil {
		return kernel.Secret{}, "", err
	}
	if server == nil || !server.SecretGoesTo(target.URL, target.Auth) {
		return kernel.Secret{}, SecretMoved, nil
	}
	sealed := server.SealedSecret()
	if sealed == nil {
		return kernel.Secret{}, SecretNotSet, nil
	}
	plain, err := deps.Box.Open(sealed)
	if err != nil {
		return kernel.Secret{}, "", err
	}
	return kernel.NewSecret(plain), SecretFound, nil
}

// GetServerForUpstream returns the call parameters of an active server; nil when it is unknown or
// disabled.
func GetServerForUpstream(ctx context.Context, deps Deps, slug string) (*ServerCallTarget, error) {
	server, err := deps.Servers.FindBySlug(ctx, slug)
	if err != nil || server == nil || server.Status() != domain.StatusActive {
		return nil, err
	}
	target := toServerCallTarget(server)
	return &target, nil
}

// ListCatalogFor is what a person may browse: the active servers they can use and those servers'
// tools they may use (not hidden, not removed, not closed by their own rule), by slug and tool name.
// No URL, no auth config.
func ListCatalogFor(ctx context.Context, deps Deps, p Principal) ([]CatalogEntry, error) {
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []CatalogEntry{}
	for _, l := range listing {
		server := l.Server
		if !server.CanBeUsedBy(actorOf(p)) {
			continue
		}
		tools, err := deps.Tools.ListByServer(ctx, server.Slug())
		if err != nil {
			return nil, err
		}
		entry := CatalogEntry{Slug: server.Slug(), Name: server.Name(), Description: server.Description(), Tools: []CatalogTool{}}
		for _, t := range tools {
			if t.CanBeUsedBy(actorOf(p)) {
				entry.Tools = append(entry.Tools, CatalogTool{Ref: t.Ref(), Title: t.Title(), Description: t.Description(), Annotations: t.Annotations()})
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

// GetToolFor returns a tool the person may use right now. One not_found for everything else
// (unknown, hidden, removed, closed by its own rule, server disabled or closed to the person), so presence is not
// revealed; a malformed ref is invalid_tool_ref.
func GetToolFor(ctx context.Context, deps Deps, p Principal, ref string) (ToolView, error) {
	serverSlug, name, err := domain.ParseToolRef(ref)
	if err != nil {
		return ToolView{}, err
	}
	server, err := deps.Servers.FindBySlug(ctx, serverSlug)
	if err != nil {
		return ToolView{}, err
	}
	if server == nil || !server.CanBeUsedBy(actorOf(p)) {
		return ToolView{}, toolNotFound(ref)
	}
	tool, err := deps.Tools.Find(ctx, serverSlug, name)
	if err != nil {
		return ToolView{}, err
	}
	if tool == nil || !tool.CanBeUsedBy(actorOf(p)) {
		return ToolView{}, toolNotFound(ref)
	}
	return toToolView(tool), nil
}

// ListServerTools is the admin screen of a server's tools, by name: hidden ones included, removed
// ones not, each with what the content checks found in it (they only warn: the tool is served all the
// same). An unknown server is not_found.
func ListServerTools(ctx context.Context, deps Deps, p Principal, slug string) ([]ToolView, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	server, err := deps.Servers.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, serverNotFound(slug)
	}
	tools, err := deps.Tools.ListByServer(ctx, slug)
	if err != nil {
		return nil, err
	}
	out := []ToolView{}
	for _, t := range tools {
		if t.IsRemoved() {
			continue
		}
		v := toToolView(t)
		if deps.Checker != nil {
			if v.Checks, err = deps.Checker.CheckTool(ctx, t.Snapshot().Texts()); err != nil {
				return nil, err
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// ListToolsForIndex is what the search module indexes for a server: its visible tools plus the
// server's name and description. A disabled server has no searchable tools. nil when unknown.
func ListToolsForIndex(ctx context.Context, deps Deps, slug string) (*ServerIndexSource, error) {
	server, err := deps.Servers.FindBySlug(ctx, slug)
	if err != nil || server == nil {
		return nil, err
	}
	src := &ServerIndexSource{Slug: server.Slug(), Name: server.Name(), Description: server.Description(), Tools: []IndexedTool{}}
	if server.Status() != domain.StatusActive {
		return src, nil
	}
	tools, err := deps.Tools.ListByServer(ctx, slug)
	if err != nil {
		return nil, err
	}
	for _, t := range tools {
		if t.Visible() {
			src.Tools = append(src.Tools, IndexedTool{
				Ref: t.Ref(), Name: t.Name(), Title: t.Title(), Description: t.Description(), InputSchema: slices.Clone(t.InputSchema()),
			})
		}
	}
	return src, nil
}

// ListServerSlugs returns the slug of every server, disabled ones included (the index must also
// clean up after them).
func ListServerSlugs(ctx context.Context, deps Deps) ([]string, error) {
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(listing))
	for _, l := range listing {
		out = append(out, l.Server.Slug())
	}
	return out, nil
}
