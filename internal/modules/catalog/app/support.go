package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// CodeInvalidRequest is the code of a request that breaks the REST contract (the shape and the
// limits the web form also enforces); the message is "<dotted.path>: <reason>".
const CodeInvalidRequest = "invalid_request"

// actorOf maps the identity principal onto the person the catalog rules know. A person the
// identity provider owns (Principal.ProviderOwned) is matched by groups only: a server's grant by
// name (Access.Users) does not apply to them (owner decision of 2026-12-12). A call token is an
// agent of the agents registry: always a member, with the scope its token names (none when it names
// none), whatever the account is. When it acts for a person (Principal.OnBehalf) the groups and id
// are the person's, and the scope is marked so that the person's access applies as well.
func actorOf(p Principal) domain.Actor {
	role := domain.RoleMember
	if p.Role == identity.RoleAdmin {
		role = domain.RoleAdmin
	}
	userID := p.UserID
	if p.ProviderOwned {
		userID = ""
	}
	a := domain.Actor{Role: role, Groups: p.Groups, UserID: userID}
	if p.Via == identity.ViaCallToken {
		a.Role, a.Ecosystem = domain.RoleMember, &domain.EcosystemScope{Sections: p.Sections, OnBehalf: p.OnBehalf != nil}
	}
	return a
}

// checkPeople refuses an access that names a person who does not exist: invalid_access
// `unknown user <id>` for the first one, in the order given. Only the people not in before (the
// stored access of an edit; the zero Access for a new server) are looked up, so a person granted
// earlier never blocks an unrelated edit (kernel.CheckPeople, the rule the artifacts module shares).
func checkPeople(ctx context.Context, deps Deps, access, before domain.Access) error {
	return kernel.CheckPeople(ctx, deps.People, []domain.Access{before}, []domain.Access{access})
}

// requireAdmin: catalog administration is for admins only.
func requireAdmin(p Principal) error {
	if domain.IsAdmin(actorOf(p)) {
		return nil
	}
	return kernel.NewDomainError(domain.CodeForbidden, "administrators only")
}

func serverNotFound(slug string) error {
	return kernel.NewDomainError(domain.CodeNotFound, `server "`+slug+`" not found`)
}

func toolNotFound(ref string) error {
	return kernel.NewDomainError(domain.CodeNotFound, `tool "`+ref+`" not found`)
}

// load reads a server for an edit; an unknown slug is not_found.
func load(ctx context.Context, deps Deps, slug string) (*domain.Server, error) {
	server, err := deps.Servers.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, serverNotFound(slug)
	}
	return server, nil
}

// auditOf is one audit record about the acting person. The use case hands it to the repository
// with the change (kernel.Effects), which writes both in one transaction.
func auditOf(p Principal, action, target string, meta map[string]any) kernel.AuditEntry {
	actor, tgt := p.UserID, target
	return kernel.AuditEntry{ActorID: &actor, Action: action, Target: &tgt, Meta: meta}
}

// viewWithCount is the view of the server with its current visible tool count.
func viewWithCount(ctx context.Context, deps Deps, server *domain.Server) (ServerView, error) {
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return ServerView{}, err
	}
	count := 0
	for _, l := range listing {
		if l.Server.Slug() == server.Slug() {
			count = l.ToolCount
			break
		}
	}
	return toServerView(server, count), nil
}
