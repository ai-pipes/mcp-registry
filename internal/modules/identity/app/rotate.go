package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// RotateTokenInput is a rotation request: the name of the tokens to replace (RotateTokenByName;
// RotateTokenByID takes the found token's), the new token's lifetime in days (0: TokenMaxDays) and
// how long the replaced tokens keep working (0: they stop at once; callers fill in
// domain.DefaultRotationGrace when none is given).
type RotateTokenInput struct {
	Name  string
	Days  int
	Grace time.Duration
}

// RotatedToken is the new token of a rotation, how many live tokens it replaced and the latest
// time one of them stops working (domain.RotationDeadline: never later than its own expiry).
type RotatedToken struct {
	CreatedToken
	Replaced int
	OldUntil time.Time
}

// RotateTokenByName replaces the principal's live tokens named in.Name by a new one with the same
// name (how rotate-token rotates a bot's token). No live token of that name is not_found: rotating
// a dead token would silently issue a new one without checking the name is right.
func RotateTokenByName(ctx context.Context, deps Deps, principal domain.Principal, in RotateTokenInput) (RotatedToken, error) {
	return rotate(ctx, deps, principal, principal.UserID, in)
}

// RotateTokenByID rotates by a token's id: the principal's own token, or for an admin a service
// account's. Anything else (another person's token, an unknown id) is not_found, as RevokeToken
// answers a member. The name is the found token's, in.Name is ignored; the found token must itself
// be live (else not_found "token is revoked or expired").
func RotateTokenByID(ctx context.Context, deps Deps, principal domain.Principal, id string, in RotateTokenInput) (RotatedToken, error) {
	token, err := deps.Tokens.FindByID(ctx, id)
	if err != nil {
		return RotatedToken{}, err
	}
	if token == nil {
		return RotatedToken{}, domain.Err(domain.CodeNotFound, "token not found")
	}
	owner, err := deps.Users.FindByID(ctx, token.UserID)
	if err != nil {
		return RotatedToken{}, err
	}
	if !domain.CanRotateToken(principal, token.UserID, owner) {
		return RotatedToken{}, domain.Err(domain.CodeNotFound, "token not found")
	}
	// A dead token is not rotated by its id: its name may since have been given to a live token,
	// which a click on the dead row must not cut short.
	state := domain.TokenState{RevokedAt: token.RevokedAt, RevokedReason: token.RevokedReason, ExpiresAt: token.ExpiresAt}
	if ok, _ := domain.TokenUsable(state, deps.Clock.Now()); !ok {
		return RotatedToken{}, domain.Err(domain.CodeNotFound, "token is revoked or expired")
	}
	in.Name = token.Name
	return rotate(ctx, deps, principal, token.UserID, in)
}

// rotate issues the new token through issueToken, storing it in the rotation's transaction, and
// audits token.rotate (the principal the actor) in that same transaction.
func rotate(ctx context.Context, deps Deps, principal domain.Principal, ownerID string, in RotateTokenInput) (RotatedToken, error) {
	if derr := domain.CheckRotationGrace(in.Grace); derr != nil {
		return RotatedToken{}, derr
	}
	var rotated RotatedTokens
	store := func(ctx context.Context, t NewToken) (*TokenRecord, error) {
		var err error
		rotated, err = deps.Tokens.Rotate(ctx, RotateTokens{New: t, Now: t.CreatedAt, Grace: in.Grace},
			func(stored RotatedTokens) []kernel.AuditEntry {
				return []kernel.AuditEntry{{
					ActorID: ptr(principal.UserID),
					Action:  "token.rotate",
					Target:  ptr(stored.Record.ID),
					Meta: map[string]any{
						"name": in.Name, "prefix": t.Prefix, "replaced": stored.Replaced, "graceHours": int(in.Grace / time.Hour),
					},
				}}
			})
		return rotated.Record, err
	}
	t, stored, err := issueToken(ctx, deps, ownerID, CreateTokenInput{Name: in.Name, Days: in.Days}, store)
	if err != nil {
		return RotatedToken{}, err
	}
	if !stored {
		return RotatedToken{}, domain.Err(domain.CodeNotFound, `no live token named "`+in.Name+`"`)
	}
	return RotatedToken{CreatedToken: t, Replaced: rotated.Replaced, OldUntil: rotated.OldUntil}, nil
}
