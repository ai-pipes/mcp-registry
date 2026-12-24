package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

// Errors whose text must not carry the cause: the cause may quote a state or a verifier.
var (
	errAuthorizeURL = errors.New("connections: the authorize URL cannot be built for this server")
	errRandom       = errors.New("connections: no random token could be made")
)

// StartConnectCommand starts the OAuth connect of an account to a server. Principal is the
// account the connection is for (whose access to the server is judged); Actor is who acts: the
// admin connecting a service account (ServiceAccountFor), empty for the account itself.
type StartConnectCommand struct {
	Principal Principal
	Server    string
	Actor     string
}

// actorOf is who acts in a command: its Actor, else the account itself.
func actorOf(p Principal, actor string) string {
	if actor == "" {
		return p.UserID
	}
	return actor
}

// onBehalfMeta is the audit meta of a change an admin made to another account's connection:
// {"userId": <the account>}; nil when the account acted itself.
func onBehalfMeta(actor, owner string) map[string]any {
	if actor == owner {
		return nil
	}
	return map[string]any{"userId": owner}
}

// StartConnect begins Authorization Code + PKCE (S256) for an oauth_user server the account may
// use: it stores the attempt (one-time state, 10 minutes, owned by the account, started by the
// Actor, bound to the server's configuration fingerprint) and returns the provider URL to send the
// browser to. Refusals: not_found (unknown, not personal, closed to the account, disabled, or the
// OAuth client is gone), invalid_auth_kind (a pat_user server). No audit record.
func StartConnect(ctx context.Context, d Deps, c StartConnectCommand) (string, error) {
	server, err := usablePersonalServer(ctx, d.Servers, c.Principal, c.Server, catalog.AuthOAuthUser)
	if err != nil {
		return "", err
	}
	cfg := server.Config
	if cfg.OAuth == nil {
		return "", domain.ErrNotFound(c.Server)
	}
	state, err := d.Pkce.RandomToken()
	if err != nil {
		return "", errRandom
	}
	verifier, err := d.Pkce.RandomToken()
	if err != nil {
		return "", errRandom
	}
	pending := domain.NewPendingConnect(kernel.NewSecret(state), c.Principal.UserID, c.Server, kernel.NewSecret(verifier), fingerprint(cfg), d.Clock.Now(), actorOf(c.Principal, c.Actor))
	if err := d.Pending.Insert(ctx, pending); err != nil {
		return "", err
	}
	url, err := d.OAuth.AuthorizeURL(*cfg.OAuth, AuthorizeInput{RedirectURI: d.RedirectURI, State: kernel.NewSecret(state), CodeChallenge: d.Pkce.Challenge(verifier)})
	if err != nil {
		return "", errAuthorizeURL
	}
	return url, nil
}

// CompleteConnectCommand is the provider's callback for whoever started the attempt (a person, or
// the admin connecting a service account): the state and the code, both secrets (kernel.Secret).
type CompleteConnectCommand struct {
	Principal Principal
	State     kernel.Secret
	Code      kernel.Secret
}

// Format prints "CompleteConnectCommand{}" for every verb: State and Code are secrets.
func (CompleteConnectCommand) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "CompleteConnectCommand{}")
}

// LogValue is the slog form: nothing but the type.
func (CompleteConnectCommand) LogValue() slog.Value {
	return slog.StringValue("CompleteConnectCommand{}")
}

// MarshalJSON writes "[redacted]".
func (CompleteConnectCommand) MarshalJSON() ([]byte, error) { return redactedJSON, nil }

// MarshalText writes "[redacted]".
func (CompleteConnectCommand) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// ConnectResult is the server a connect completed for. Account is the service account an admin
// connected (empty for a person's own connect); it is set on a refusal too, once the attempt is
// known to be the caller's, so the callback can send the admin back to the account's page.
type ConnectResult struct {
	Server  string
	Account string
	// Refusal says why the code exchange failed (nil otherwise), for the operator's log.
	Refusal *ExchangeRefusal
}

// ExchangeRefusal is what may be logged of a failed code exchange: Status is the HTTP status of the
// token endpoint (0 without a usable answer) and Reason a fixed label, never the provider's text.
type ExchangeRefusal struct {
	Server string
	Status int
	Reason string
}

// exchangeReasons are the error codes logged as they are: RFC 6749 section 5.2 and GitHub's own.
var exchangeReasons = map[string]bool{
	"invalid_request": true, "invalid_client": true, "invalid_grant": true, "unauthorized_client": true,
	"unsupported_grant_type": true, "invalid_scope": true,
	"incorrect_client_credentials": true, "bad_verification_code": true, "redirect_uri_mismatch": true,
	"unverified_user_email": true,
}

func exchangeRefusal(server string, err error) *ExchangeRefusal {
	var te *TokenEndpointError
	if !errors.As(err, &te) {
		return &ExchangeRefusal{Server: server, Reason: "no_answer"}
	}
	reason := "other"
	if exchangeReasons[te.Code] {
		reason = te.Code
	}
	return &ExchangeRefusal{Server: server, Status: te.Status, Reason: reason}
}

// CompleteConnect finishes the connect: the one-time state of the caller, then the code is
// exchanged for tokens, which are stored sealed for the attempt's account (replacing any earlier
// connection) and audited in the write's transaction (connection.connect by the caller; meta
// {"userId": <account>} when an admin connected a service account, else none).
//
// The state is consumed atomically with the starter check (PendingConnects.Consume), so of two
// callbacks with one state exactly one exchanges. A callback by anyone but the starter (another
// person, another admin, the service account itself) finds nothing and leaves the starter's
// attempt untouched (decided deviation oauth-state-kept: the reference consumed it); every other
// refusal below consumes it, as the reference does. Refusals, in order: invalid_state (unknown,
// used, someone else's, expired), for an admin's attempt invalid_state (the caller is no longer an
// enabled admin) and not_found (the service account is gone or disabled), not_found /
// invalid_auth_kind (the server is no longer an OAuth server the account may use; the code is not
// exchanged), invalid_state (the server configuration changed since the start; no exchange),
// not_found (the OAuth client is gone), exchange_failed (the provider did not authorise: any error
// from the exchange, a wrong client secret included; nothing is stored), unauthenticated (the
// account was disabled around the write: storeForEnabled).
func CompleteConnect(ctx context.Context, d Deps, c CompleteConnectCommand) (ConnectResult, error) {
	pending, err := d.Pending.Consume(ctx, c.State.Reveal(), c.Principal.UserID)
	if err != nil {
		return ConnectResult{}, err
	}
	if pending == nil {
		return ConnectResult{}, domain.ErrInvalidState()
	}
	var account string
	if pending.OnBehalf() {
		account = pending.UserID()
	}
	refuse := func(err error) (ConnectResult, error) { return ConnectResult{Account: account}, err }
	if !pending.CanComplete(c.Principal.UserID, d.Clock.Now()) {
		return refuse(domain.ErrInvalidState())
	}
	owner := c.Principal
	if pending.OnBehalf() {
		if owner, err = serviceAccountOf(ctx, d, c.Principal.UserID, pending.UserID()); err != nil {
			return refuse(err)
		}
	}
	server, err := usablePersonalServer(ctx, d.Servers, owner, pending.Server(), catalog.AuthOAuthUser)
	if err != nil {
		return refuse(err)
	}
	cfg := server.Config
	issuedFor := fingerprint(cfg)
	if !pending.StartedWithConfig(issuedFor) {
		return refuse(domain.ErrInvalidState())
	}
	if cfg.OAuth == nil {
		return refuse(domain.ErrNotFound(pending.Server()))
	}
	// One read of the server judges the secret and its destination: if the server was moved since
	// the configuration was read, neither the code nor a new secret goes to the old token URL
	// (refused like any configuration change).
	secret, moved, err := d.Servers.ClientSecretFor(ctx, cfg)
	if err != nil {
		return refuse(fmt.Errorf("connections: read the OAuth client secret of %q: %w", pending.Server(), err))
	}
	if moved {
		return refuse(domain.ErrInvalidState())
	}
	tokens, err := d.OAuth.ExchangeCode(ctx, *cfg.OAuth, secret, ExchangeInput{Code: c.Code, CodeVerifier: pending.CodeVerifier(), RedirectURI: d.RedirectURI})
	if err != nil {
		return ConnectResult{Account: account, Refusal: exchangeRefusal(pending.Server(), err)}, domain.ErrExchangeFailed()
	}
	sealed, err := sealTokens(d, tokens)
	if err != nil {
		return refuse(err)
	}
	var revokeURL *string
	if cfg.OAuth.RevokeURL != nil {
		u := *cfg.OAuth.RevokeURL
		revokeURL = &u
	}
	connection := domain.ConnectOAuth(domain.OAuthConnect{
		UserID: pending.UserID(), Server: pending.Server(), Tokens: sealed,
		IssuedFor: issuedFor, RevokeURL: revokeURL, Now: d.Clock.Now(),
	})
	// The account may have been disabled since the session guard (or, for a service account, the
	// lookup above) let the callback in.
	connected := auditOf(by(c.Principal.UserID), "connection.connect", pending.Server(), onBehalfMeta(c.Principal.UserID, pending.UserID()))
	if err := storeForEnabled(ctx, d, connection, connected); err != nil {
		return refuse(err)
	}
	return ConnectResult{Server: pending.Server(), Account: account}, nil
}

// serviceAccountOf is the service account an admin's attempt connects, for that admin at
// completion: the admin must still be an enabled admin (invalid_state otherwise: the attempt is no
// longer theirs to finish) and the account an enabled service account (not_found).
func serviceAccountOf(ctx context.Context, d Deps, adminID, accountID string) (Principal, error) {
	admin, err := d.People.IsUserActiveAdmin(ctx, adminID)
	if err != nil {
		return Principal{}, err
	}
	if !admin {
		return Principal{}, domain.ErrInvalidState()
	}
	return d.Accounts.ServiceAccount(ctx, accountID)
}

func sealTokens(d Deps, t TokenSet) (domain.SealedTokens, error) {
	access, err := d.Box.Seal(t.AccessToken.Reveal())
	if err != nil {
		return domain.SealedTokens{}, errSeal
	}
	out := domain.SealedTokens{Access: domain.NewSealed(access), ExpiresAt: t.ExpiresAt}
	if t.RefreshToken.Reveal() != "" {
		refresh, err := d.Box.Seal(t.RefreshToken.Reveal())
		if err != nil {
			return domain.SealedTokens{}, errSeal
		}
		out.Refresh = domain.NewSealed(refresh)
	}
	return out, nil
}

var errPersonDisabled = errors.New("connections: the person is disabled")

// requireEnabled asks identity whether the person is still enabled (storeForEnabled asks right
// before and right after the write): errPersonDisabled when not, the check's own error when it fails.
func requireEnabled(ctx context.Context, d Deps, userID string) error {
	enabled, err := d.People.IsUserEnabled(ctx, userID)
	if err != nil {
		return err
	}
	if !enabled {
		return errPersonDisabled
	}
	return nil
}

// storeForEnabled stores a new connection, with its audit record (connection.connect or
// connection.pat_saved) in the write's transaction, only for a person who is enabled both right
// before the write and right after it committed (asked outside the lock). The check before keeps a
// disabled person's connection, and its record, from being written; the check after catches a
// disable that committed, and whose identity.user_disabled event was handled (finding nothing),
// between that check and the write. The check after fails closed: a disabled person or a failed
// check deletes the row this call wrote, named by the creation time the store gave it
// (Connection.Stored), so the same connection is found after a renewal or a re-seal (they keep it)
// and a concurrent reconnect's row (a new one) is not this call's to remove: its own check after
// its write judges it. That delete writes connection.disconnect in its own transaction (no actor;
// meta {via: connect_check, userId}), so the trail never shows a connection that was not kept
// without its removal. A disable that commits after the check after the write is the event's: its
// handler sees the row (and writes its own connection.disconnect). Whenever the connection is not
// kept, its grant is revoked where Disconnect would revoke it (revokeRemoved, the deleted row's
// tokens when it was renewed meanwhile; failures ignored; nothing for a PAT), also when the check
// before the write fails, the write itself fails (lock, upsert, audit insert or commit: nothing is
// stored, no record) or the delete after it fails. A disabled person is answered unauthenticated
// (the session guard's answer), a failed check with its error.
func storeForEnabled(ctx context.Context, d Deps, c *domain.Connection, record kernel.AuditEntry) error {
	if err := requireEnabled(ctx, d, c.UserID()); err != nil {
		_ = revokeRemoved(ctx, d, c)
		return disabledAsUnauthenticated(err)
	}
	if err := writeConnection(ctx, d, c, []kernel.AuditEntry{record}); err != nil {
		// Not stored (the lock, the upsert, the audit insert or the commit failed): the grant the
		// provider just issued would otherwise stay live with nobody holding it. A commit that did
		// land but reported a failure leaves a row with a revoked token, which the next call expires
		// (reconnect).
		_ = revokeRemoved(ctx, d, c)
		return err
	}
	checkErr := requireEnabled(ctx, d, c.UserID())
	if checkErr == nil {
		return nil
	}
	removedByCheck := auditOf(nil, "connection.disconnect", c.Server(), map[string]any{"via": "connect_check", "userId": c.UserID()})
	removed, derr := d.Connections.DeleteIfCreatedAt(ctx, c.UserID(), c.Server(), c.CreatedAt(), []kernel.AuditEntry{removedByCheck})
	if removed == nil {
		removed = c
	}
	_ = revokeRemoved(ctx, d, removed)
	if derr != nil {
		return errors.Join(disabledAsUnauthenticated(checkErr), derr)
	}
	return disabledAsUnauthenticated(checkErr)
}

func disabledAsUnauthenticated(err error) error {
	if errors.Is(err, errPersonDisabled) {
		return domain.ErrUnauthenticated()
	}
	return err
}

// writeConnection stores the connection under its lock, replacing any earlier row for the pair,
// and its audit records in the same transaction.
func writeConnection(ctx context.Context, d Deps, c *domain.Connection, audit []kernel.AuditEntry) error {
	return d.Connections.WithLock(ctx, c.UserID(), c.Server(), func(context.Context, *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		return c, audit, nil
	})
}

// SavePATCommand stores a personal access token (a kernel.Secret) for the account Principal;
// Actor is the admin doing it for a service account (empty: the account itself).
type SavePATCommand struct {
	Principal Principal
	Server    string
	Token     kernel.Secret
	Actor     string
}

// Format prints the server only, for every verb: Token is a secret.
func (c SavePATCommand) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "SavePATCommand{server:%s}", c.Server)
}

// LogValue is the slog form: the server only.
func (c SavePATCommand) LogValue() slog.Value {
	return slog.GroupValue(slog.String("server", c.Server))
}

// MarshalJSON writes "[redacted]".
func (SavePATCommand) MarshalJSON() ([]byte, error) { return redactedJSON, nil }

// MarshalText writes "[redacted]".
func (SavePATCommand) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// SavePAT stores a personal access token for a pat_user server the account may use, replacing any
// earlier connection (an OAuth one too). The server is checked first: not_found, invalid_auth_kind;
// then the token (domain.ParsePAT: trimmed, a non-empty single line of at most 4096 UTF-16 units):
// invalid_pat. Audit: connection.pat_saved by the actor (meta {"userId": <account>} when an admin
// saved it for a service account, else none), in the write's transaction.
func SavePAT(ctx context.Context, d Deps, c SavePATCommand) error {
	server, err := usablePersonalServer(ctx, d.Servers, c.Principal, c.Server, catalog.AuthPATUser)
	if err != nil {
		return err
	}
	token, err := domain.ParsePAT(c.Token.Reveal())
	if err != nil {
		return err
	}
	sealed, err := d.Box.Seal(token)
	if err != nil {
		return errSeal
	}
	connection := domain.ConnectPAT(domain.PATConnect{
		UserID: c.Principal.UserID, Server: c.Server, Token: domain.NewSealed(sealed),
		IssuedFor: fingerprint(server.Config), Now: d.Clock.Now(),
	})
	// As in CompleteConnect: the account may have been disabled since the session guard.
	actor := actorOf(c.Principal, c.Actor)
	return storeForEnabled(ctx, d, connection, auditOf(by(actor), "connection.pat_saved", c.Server, onBehalfMeta(actor, c.Principal.UserID)))
}

// DisconnectCommand removes the connection of the account Principal; Actor is the admin doing it
// for a service account (empty: the account itself).
type DisconnectCommand struct {
	Principal Principal
	Server    string
	Actor     string
}

// Disconnect deletes the person's connection. It works even when the server is no longer usable:
// one's own credentials can always be removed. Nothing stored: nothing happens (no audit, no
// revoke). Otherwise the audit record (connection.disconnect by the actor; meta {"userId":
// <account>} when an admin removed a service account's, else none) is written in the delete's
// transaction; then, for
// an OAuth connection whose server still has an OAuth client with the configuration it was issued
// for and the revoke URL it was issued with (Connection.MayRevokeAt: a changed or newly added URL
// gets nothing), the refresh token (else the access token) is revoked at the provider (RFC 7009:
// the refresh token ends the whole grant). Only the revoke call's own failure is ignored; the
// delete and the audit are done by then, so a client secret or stored token no key opens is an
// error that leaves the row deleted.
func Disconnect(ctx context.Context, d Deps, c DisconnectCommand) error {
	actor := actorOf(c.Principal, c.Actor)
	disconnected := auditOf(by(actor), "connection.disconnect", c.Server, onBehalfMeta(actor, c.Principal.UserID))
	removed, err := d.Connections.Delete(ctx, c.Principal.UserID, c.Server, []kernel.AuditEntry{disconnected})
	if err != nil {
		return err
	}
	if removed == nil {
		return nil
	}
	return revokeRemoved(ctx, d, removed)
}

// revokeRemoved revokes a connection that was just deleted, when it may be: an OAuth connection
// whose server still has an OAuth client with the configuration it was issued for and the revoke
// URL it was issued with gets its refresh token (else its access token) revoked at the provider.
// The revoke call's own failure is ignored; a server configuration that cannot be read, a client
// secret or a stored token no key opens is an error (the row is gone already).
func revokeRemoved(ctx context.Context, d Deps, removed *domain.Connection) error {
	if removed.Kind() != domain.KindOAuth {
		return nil
	}
	server := removed.Server()
	cfg, err := d.Servers.Config(ctx, server)
	if err != nil {
		return err
	}
	// Only to the provider that issued the token: never to one an admin has put in its place.
	if cfg == nil || cfg.OAuth == nil || !removed.IssuedFor(fingerprint(*cfg)) {
		return nil
	}
	if !removed.MayRevokeAt(cfg.OAuth.RevokeURL) {
		return nil
	}
	// One read of the server judges the secret and its destination: a server moved since gets no
	// revoke. The row is deleted already; nothing is sent.
	secret, moved, err := d.Servers.ClientSecretFor(ctx, *cfg)
	if err != nil {
		return fmt.Errorf("connections: read the OAuth client secret of %q: %w", server, err)
	}
	if moved {
		return nil
	}
	sealed := removed.RefreshToken()
	if sealed.IsEmpty() {
		sealed = removed.AccessToken()
	}
	token, err := openToken(d.Box, sealed)
	if err != nil {
		return err
	}
	// The local credentials are gone already; the upstream token runs out on its own.
	_ = d.OAuth.Revoke(ctx, *cfg.OAuth, secret, token)
	return nil
}
