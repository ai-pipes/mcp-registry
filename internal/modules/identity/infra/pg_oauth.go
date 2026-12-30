package infra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgOAuthStore is app.OAuthStore on identity.oauth_*. Token, code and request id values never
// reach it: only their SHA-256 hashes are written or compared.
//
// Lock order, as DisableTx takes the rows (person, then their chains with their tokens by
// cascade, then their codes): a person's row (identity.users) before their codes' rows (Redeem)
// and a chain's row (identity.oauth_grants) before its tokens' rows (Refresh, the revocations, the
// cascade). Decide inserts a code without locking the person (a key-share FK check, which a
// disable's update does not wait for and which does not wait for it). Prune runs every batch as
// a statement of its own, each locking rows of one table (and those the cascade of a chain takes,
// in the chain-then-tokens order). So Redeem, Refresh, the revocations, Prune and DisableTx never
// deadlock one another.
type pgOAuthStore struct {
	pool *pgxpool.Pool
	// batch is how many rows one statement of Prune removes at most (kernel.RetentionBatch;
	// smaller in a test).
	batch int
}

var _ app.OAuthStore = (*pgOAuthStore)(nil)

var errIncompletePair = errors.New("oauth: a token pair without its hashes")

func (r *pgOAuthStore) RegisterClient(ctx context.Context, c domain.ClientRegistration) (string, error) {
	var id string
	err := r.pool.QueryRow(ctx, `insert into identity.oauth_clients (name, client_uri, redirect_uris, application_type)
      values ($1, nullif($2, ''), $3, coalesce(nullif($4, ''), 'native')) returning id::text`,
		c.Name, c.ClientURI, c.RedirectURIs, c.ApplicationType).Scan(&id)
	return id, err
}

// clientColumns are read by every client lookup, in scanClient's order.
const clientColumns = `id::text, name, coalesce(client_uri, ''), redirect_uris, application_type, created_at, last_granted_at,
       coalesce(metadata_url, ''), metadata_fetched_at, coalesce(metadata_max_age_seconds, 0)`

func scanClient(row pgx.Row) (*app.OAuthClient, error) {
	var c app.OAuthClient
	var created time.Time
	var fetched *time.Time
	var maxAge int64
	err := row.Scan(&c.ID, &c.Name, &c.ClientURI, &c.RedirectURIs, &c.ApplicationType, &created, &c.LastGrantedAt,
		&c.MetadataURL, &fetched, &maxAge)
	c.CreatedAt, c.LastGrantedAt = created.UTC(), utcPtr(c.LastGrantedAt)
	if fetched != nil {
		c.MetadataFetchedAt = fetched.UTC()
	}
	c.MetadataMaxAge = time.Duration(maxAge) * time.Second
	return one(c, err)
}

func (r *pgOAuthStore) FindClient(ctx context.Context, id string) (*app.OAuthClient, error) {
	if !isUUID(id) {
		return nil, nil
	}
	return scanClient(r.pool.QueryRow(ctx, `select `+clientColumns+` from identity.oauth_clients where id = $1`, id))
}

func (r *pgOAuthStore) FindClientByMetadataURL(ctx context.Context, url string) (*app.OAuthClient, error) {
	return scanClient(r.pool.QueryRow(ctx, `select `+clientColumns+` from identity.oauth_clients where metadata_url = $1`, url))
}

// UpsertMetadataClient inserts the client of url or, in the same statement, replaces what the
// document says on the row of that URL (the unique metadata_url decides; its id stays, so its
// codes and chains stay its own). An older fetch never replaces a newer one (two replicas fetching at
// once: the row is locked by the conflict, so the where clause judges the latest write); a write
// that is held back returns the stored row instead. An equal fetch time writes.
func (r *pgOAuthStore) UpsertMetadataClient(ctx context.Context, url string, reg domain.ClientRegistration, fetchedAt time.Time, maxAge time.Duration) (*app.OAuthClient, error) {
	c, err := scanClient(r.pool.QueryRow(ctx, `insert into identity.oauth_clients
        (name, client_uri, redirect_uris, application_type, metadata_url, metadata_fetched_at, metadata_max_age_seconds)
      values ($1, nullif($2, ''), $3, coalesce(nullif($4, ''), 'native'), $5, $6, $7)
      on conflict (metadata_url) do update set name = excluded.name, client_uri = excluded.client_uri,
        redirect_uris = excluded.redirect_uris, metadata_fetched_at = excluded.metadata_fetched_at,
        metadata_max_age_seconds = excluded.metadata_max_age_seconds
        where excluded.metadata_fetched_at >= identity.oauth_clients.metadata_fetched_at
      returning `+clientColumns,
		reg.Name, reg.ClientURI, reg.RedirectURIs, reg.ApplicationType, url, us(fetchedAt), int64(maxAge/time.Second)))
	if err != nil || c != nil {
		return c, err
	}
	return r.FindClientByMetadataURL(ctx, url)
}

// SaveRequest deletes the requests expired at now (oauth_requests_expires_idx; never an unexpired
// one, which would let an anonymous caller cancel other people's sign-ins) and inserts the new one,
// in one statement: anonymous starts of GET /oauth/authorize leave at most one AuthRequestTTL of
// requests behind, as identity.oidc_pending does, whatever Prune's schedule.
func (r *pgOAuthStore) SaveRequest(ctx context.Context, idHash string, q app.OAuthRequest, now time.Time) error {
	var state *string
	if q.State.IsSet() {
		s := q.State.Reveal()
		state = &s
	}
	_, err := r.pool.Exec(ctx, `with expired as (delete from identity.oauth_requests where expires_at <= $9)
      insert into identity.oauth_requests
      (id, client_id, redirect_uri, state, code_challenge, scope, resource, expires_at)
      values ($1, $2, $3, $4, $5, $6, $7, $8)`,
		idHash, q.ClientID, q.RedirectURI, state, q.CodeChallenge, q.Scope, q.Resource, us(q.ExpiresAt), us(now))
	return err
}

func (r *pgOAuthStore) FindRequest(ctx context.Context, idHash string, now time.Time) (*app.OAuthRequest, error) {
	var q app.OAuthRequest
	var state *string
	var exp time.Time
	err := r.pool.QueryRow(ctx, `select client_id::text, redirect_uri, state, code_challenge, scope, resource, expires_at
      from identity.oauth_requests where id = $1 and expires_at > $2`, idHash, us(now)).
		Scan(&q.ClientID, &q.RedirectURI, &state, &q.CodeChallenge, &q.Scope, &q.Resource, &exp)
	if state != nil {
		q.State = kernel.NewSecret(*state)
	}
	q.ExpiresAt = exp.UTC()
	return one(q, err)
}

// Decide deletes the request while it is unexpired at now (one statement, so two decisions give it
// to exactly one; an expired one is left for the next SaveRequest or Prune), and for
// allow stores the code and stamps the request's client, then writes the audit records, in one
// transaction.
func (r *pgOAuthStore) Decide(ctx context.Context, idHash string, now time.Time, allow bool, code *app.OAuthCode, audit []kernel.AuditEntry) (bool, error) {
	if allow && code == nil {
		return false, errors.New("oauth: an allowed decision without its code")
	}
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var clientID string
		err := tx.QueryRow(ctx, `delete from identity.oauth_requests where id = $1 and expires_at > $2 returning client_id::text`, idHash, us(now)).Scan(&clientID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		if allow {
			if _, err := tx.Exec(ctx, `insert into identity.oauth_codes
          (hash, client_id, redirect_uri, code_challenge, scope, resource, user_id, expires_at)
          values ($1, $2, $3, $4, $5, $6, $7, $8)`,
				code.Hash, code.ClientID, code.RedirectURI, code.CodeChallenge, code.Scope, code.Resource, code.UserID, us(code.ExpiresAt)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update identity.oauth_clients set last_granted_at = now() where id = $1`, clientID); err != nil {
				return err
			}
		}
		return auditlog.Append(ctx, tx, audit)
	})
	if errors.Is(err, errNothingStored) {
		return false, nil
	}
	return err == nil, err
}

// Redeem takes the person's row before the code's, the order DisableTx takes them (the person,
// then their codes), so the two never deadlock: it reads the code's person without a lock, locks
// that row FOR SHARE (a concurrent DisableTx either commits first, and then the person is refused,
// or waits until this commits and then deletes the new chain), and deletes the code with one
// statement (two redemptions give it to exactly one: the second waits for the first's commit and
// then finds no row). An unexpired code of a person who exists and is not disabled then starts the
// chain with the pair issue makes, with the audit records. When issue refuses, the transaction
// commits the delete alone and the refusal is returned: a code is strictly one-time.
func (r *pgOAuthStore) Redeem(ctx context.Context, codeHash string, now time.Time, issue func(app.OAuthCode) (app.TokenPair, error), audit kernel.AuditFor[app.OAuthGrant]) (*app.OAuthGrant, error) {
	var stored *app.OAuthGrant
	var refused error
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx, `select user_id::text from identity.oauth_codes where hash = $1`, codeHash).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		var owner *string
		if err := tx.QueryRow(ctx, `select (select id::text from identity.users where id = $1 and not disabled for share)`, userID).
			Scan(&owner); err != nil {
			return err
		}
		var c app.OAuthCode
		var exp time.Time
		err = tx.QueryRow(ctx, `delete from identity.oauth_codes where hash = $1
        returning hash, client_id::text, user_id::text, redirect_uri, code_challenge, scope, resource, expires_at`, codeHash).
			Scan(&c.Hash, &c.ClientID, &c.UserID, &c.RedirectURI, &c.CodeChallenge, &c.Scope, &c.Resource, &exp)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored // redeemed (or deleted by a disable) meanwhile
		}
		if err != nil {
			return err
		}
		c.ExpiresAt = exp.UTC()
		if !now.Before(c.ExpiresAt) || owner == nil {
			return nil // consumed, nothing created
		}
		pair, err := issue(c)
		if err != nil {
			refused = err
			return nil // commit the delete: the code is spent
		}
		g := app.OAuthGrant{UserID: c.UserID, ClientID: c.ClientID, Scope: c.Scope, Resource: c.Resource}
		var started time.Time
		if err := tx.QueryRow(ctx, `insert into identity.oauth_grants (user_id, client_id, scope, resource, started_at)
        values ($1, $2, $3, $4, $5) returning id::text, started_at`, c.UserID, c.ClientID, c.Scope, c.Resource, us(now)).
			Scan(&g.ID, &started); err != nil {
			return err
		}
		g.StartedAt = started.UTC()
		if err := insertPair(ctx, tx, g.ID, pair); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx, audit, g); err != nil {
			return err
		}
		stored = &g
		return nil
	})
	if errors.Is(err, errNothingStored) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refused
	}
	return stored, nil
}

// insertPair stores the hashes of an access token (with its expiry) and a refresh token (none:
// it lives as long as the chain) of the chain.
func insertPair(ctx context.Context, tx pgx.Tx, grantID string, p app.TokenPair) error {
	if p.AccessHash == "" || p.RefreshHash == "" {
		return errIncompletePair
	}
	_, err := tx.Exec(ctx, `insert into identity.oauth_tokens (hash, grant_id, kind, expires_at)
      values ($1, $2, 'access', $3), ($4, $2, 'refresh', null)`, p.AccessHash, grantID, us(p.AccessExpiresAt), p.RefreshHash)
	return err
}

const grantColumns = `id::text, user_id::text, client_id::text, scope, resource, started_at, revoked_at`

func scanGrant(row pgx.Row) (app.OAuthGrant, error) {
	var g app.OAuthGrant
	var started time.Time
	if err := row.Scan(&g.ID, &g.UserID, &g.ClientID, &g.Scope, &g.Resource, &started, &g.RevokedAt); err != nil {
		return app.OAuthGrant{}, err
	}
	g.StartedAt, g.RevokedAt = started.UTC(), utcPtr(g.RevokedAt)
	return g, nil
}

// revokeChain revokes a live chain at at (nil: the database's now()) and deletes its access
// tokens, so none of them is found again; its refresh tokens stay until Prune removes the chain,
// so a replay of one still reads as revoked. The caller holds the chain's row lock or takes it
// here. revoked is false when the chain was revoked already.
func revokeChain(ctx context.Context, tx pgx.Tx, grantID string, at *time.Time) (revokedAt time.Time, revoked bool, err error) {
	err = tx.QueryRow(ctx, `update identity.oauth_grants set revoked_at = coalesce($2::timestamptz, now())
      where id = $1 and revoked_at is null returning revoked_at`, grantID, usPtr(at)).Scan(&revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	if _, err := tx.Exec(ctx, `delete from identity.oauth_tokens where grant_id = $1 and kind = 'access'`, grantID); err != nil {
		return time.Time{}, false, err
	}
	return revokedAt.UTC(), true, nil
}

// Refresh finds the chain of the refresh token, locks the chain's row FOR UPDATE and then the
// token's row, so a second refresh of the same token waits for the first to commit and then reads
// its used_at (READ COMMITTED: every statement a fresh snapshot); judge decides on that row.
func (r *pgOAuthStore) Refresh(ctx context.Context, refreshHash string, now time.Time, judge func(app.RefreshRow) domain.RefreshVerdict, issue func() (app.TokenPair, error), audit kernel.AuditFor[app.RefreshOutcome]) (app.RefreshOutcome, error) {
	var out app.RefreshOutcome
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var grantID string
		err := tx.QueryRow(ctx, `select grant_id::text from identity.oauth_tokens where hash = $1 and kind = 'refresh'`, refreshHash).Scan(&grantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		g, err := scanGrant(tx.QueryRow(ctx, `select `+grantColumns+` from identity.oauth_grants where id = $1 for update`, grantID))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored // the chain was deleted meanwhile
		}
		if err != nil {
			return err
		}
		var used *time.Time
		err = tx.QueryRow(ctx, `select used_at from identity.oauth_tokens where hash = $1 and kind = 'refresh' for update`, refreshHash).Scan(&used)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		o := app.RefreshOutcome{Grant: g}
		o.Verdict = judge(app.RefreshRow{
			GrantID: g.ID, UserID: g.UserID, ClientID: g.ClientID, Scope: g.Scope, Resource: g.Resource,
			StartedAt: g.StartedAt, UsedAt: utcPtr(used), RevokedAt: g.RevokedAt,
		})
		switch o.Verdict {
		case domain.RefreshRotate:
			pair, err := issue()
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update identity.oauth_tokens set used_at = $2 where hash = $1`, refreshHash, us(now)); err != nil {
				return err
			}
			if err := insertPair(ctx, tx, g.ID, pair); err != nil {
				return err
			}
			o.Pair = &pair
		case domain.RefreshReused, domain.RefreshChainTooOld:
			at, revoked, err := revokeChain(ctx, tx, g.ID, &now)
			if err != nil {
				return err
			}
			if revoked {
				o.Grant.RevokedAt = &at
			}
		case domain.RefreshRevoked, domain.RefreshExpired:
			out = o
			return errNothingStored
		default:
			return fmt.Errorf("oauth: unknown refresh verdict %q", o.Verdict)
		}
		if err := appendAudit(ctx, tx, audit, o); err != nil {
			return err
		}
		out = o
		return nil
	})
	if errors.Is(err, errNothingStored) {
		return out, nil
	}
	if err != nil {
		return app.RefreshOutcome{}, err
	}
	return out, nil
}

func (r *pgOAuthStore) FindAccess(ctx context.Context, accessHash string) (*app.AccessRow, error) {
	var a app.AccessRow
	var exp time.Time
	var started time.Time
	err := r.pool.QueryRow(ctx, `select g.id::text, g.user_id::text, g.resource, t.expires_at, g.started_at, g.revoked_at is not null,
        coalesce(c.metadata_url, c.id::text), c.name
      from identity.oauth_tokens t join identity.oauth_grants g on g.id = t.grant_id
        join identity.oauth_clients c on c.id = g.client_id
      where t.hash = $1 and t.kind = 'access'`, accessHash).Scan(&a.GrantID, &a.UserID, &a.Resource, &exp, &started, &a.GrantRevoked,
		&a.ClientID, &a.ClientName)
	a.ExpiresAt, a.StartedAt = exp.UTC(), started.UTC()
	return one(a, err)
}

// revokeLocked locks the chain's row (only while it is live and, with userID or clientID set,
// theirs), revokes it and writes the records audit builds, in tx. errNothingStored when there is
// no such live chain.
func revokeLocked(ctx context.Context, tx pgx.Tx, lockSQL string, args []any, audit kernel.AuditFor[app.OAuthGrant]) error {
	g, err := scanGrant(tx.QueryRow(ctx, lockSQL, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return errNothingStored
	}
	if err != nil {
		return err
	}
	at, revoked, err := revokeChain(ctx, tx, g.ID, nil)
	if err != nil {
		return err
	}
	if !revoked {
		return errNothingStored
	}
	g.RevokedAt = &at
	return appendAudit(ctx, tx, audit, g)
}

// RevokeByToken revokes the chain of an access or refresh token of clientID (RFC 7009).
func (r *pgOAuthStore) RevokeByToken(ctx context.Context, tokenHash, clientID string, audit kernel.AuditFor[app.OAuthGrant]) error {
	if !isUUID(clientID) {
		return nil
	}
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		return revokeLocked(ctx, tx, `select `+grantColumns+` from identity.oauth_grants
        where id = (select grant_id from identity.oauth_tokens where hash = $1) and client_id = $2 and revoked_at is null
        for update`, []any{tokenHash, clientID}, audit)
	})
	if errors.Is(err, errNothingStored) {
		return nil
	}
	return err
}

// ListGrants leaves out a chain started a maximum session ago (sessionCutoff): it can no longer be
// refreshed and Prune removes it.
func (r *pgOAuthStore) ListGrants(ctx context.Context, userID string, now time.Time, maxSession time.Duration) ([]app.GrantSummary, error) {
	out := []app.GrantSummary{}
	if !isUUID(userID) {
		return out, nil
	}
	var cutoff *time.Time
	if at, ok := sessionCutoff(now, maxSession); ok {
		cutoff = &at
	}
	rows, err := r.pool.Query(ctx, `select g.id::text, c.name, coalesce(c.client_uri, ''), g.started_at,
        coalesce((select max(t.used_at) from identity.oauth_tokens t where t.grant_id = g.id), g.started_at)
      from identity.oauth_grants g join identity.oauth_clients c on c.id = g.client_id
      where g.user_id = $1 and g.revoked_at is null and ($2::timestamptz is null or g.started_at > $2)
      order by g.started_at desc, g.id`, userID, usPtr(cutoff))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s app.GrantSummary
		var started, last time.Time
		if err := rows.Scan(&s.ID, &s.ClientName, &s.ClientURI, &started, &last); err != nil {
			return nil, err
		}
		s.StartedAt, s.LastUsedAt = started.UTC(), last.UTC()
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *pgOAuthStore) RevokeGrant(ctx context.Context, userID, grantID string, audit []kernel.AuditEntry) (bool, error) {
	if !isUUID(userID) || !isUUID(grantID) {
		return false, nil
	}
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		return revokeLocked(ctx, tx, `select `+grantColumns+` from identity.oauth_grants
        where id = $1 and user_id = $2 and revoked_at is null for update`, []any{grantID, userID},
			func(app.OAuthGrant) []kernel.AuditEntry { return audit })
	})
	if errors.Is(err, errNothingStored) {
		return false, nil
	}
	return err == nil, err
}

// pruneStep is one delete of Prune: one batch of at most $1 rows, dead at $2 when the step has a
// cutoff. A step whose cutoff reports false is skipped.
type pruneStep struct {
	sql    string
	cutoff func(now time.Time, maxSession time.Duration) (time.Time, bool) // nil: the step needs no time
}

func atNow(now time.Time, _ time.Duration) (time.Time, bool) { return now, true }

func unusedClientCutoff(now time.Time, _ time.Duration) (time.Time, bool) {
	return now.Add(-domain.UnusedClientTTL), true
}

// sessionCutoff is the start of the oldest chain still alive; no cutoff without a maximum session.
func sessionCutoff(now time.Time, maxSession time.Duration) (time.Time, bool) {
	return now.Add(-maxSession), maxSession > 0
}

// pruneSteps are the deletes of Prune. The tokens of dead chains (revoked, or started a maximum
// session ago) go before the chains, so no statement cascades to an unbounded number of rows; a
// client nobody allowed goes once it was registered domain.UnusedClientTTL ago, its pending
// requests with it.
var pruneSteps = []pruneStep{
	{`delete from identity.oauth_requests where id in (
		select id from identity.oauth_requests where expires_at <= $2 limit $1)`, atNow},
	{`delete from identity.oauth_codes where hash in (
		select hash from identity.oauth_codes where expires_at <= $2 limit $1)`, atNow},
	{`delete from identity.oauth_tokens where hash in (
		select hash from identity.oauth_tokens where kind = 'access' and expires_at <= $2 limit $1)`, atNow},
	{`delete from identity.oauth_tokens where hash in (
		select t.hash from identity.oauth_tokens t join identity.oauth_grants g on g.id = t.grant_id
		where g.revoked_at is not null limit $1)`, nil},
	{`delete from identity.oauth_grants where id in (
		select id from identity.oauth_grants where revoked_at is not null limit $1)`, nil},
	{`delete from identity.oauth_tokens where hash in (
		select t.hash from identity.oauth_tokens t join identity.oauth_grants g on g.id = t.grant_id
		where g.started_at <= $2 limit $1)`, sessionCutoff},
	{`delete from identity.oauth_grants where id in (
		select id from identity.oauth_grants where started_at <= $2 limit $1)`, sessionCutoff},
	{`delete from identity.oauth_clients where id in (
		select id from identity.oauth_clients where last_granted_at is null and created_at <= $2 limit $1)`, unusedClientCutoff},
}

// Prune runs each delete in batches of r.batch rows until a batch comes short; a cancelled context
// stops it between batches.
func (r *pgOAuthStore) Prune(ctx context.Context, now time.Time, maxSession time.Duration) error {
	for _, s := range pruneSteps {
		args := []any{0}
		if s.cutoff != nil {
			at, ok := s.cutoff(now, maxSession)
			if !ok {
				continue
			}
			args = append(args, us(at))
		}
		if _, err := kernel.InBatches(ctx, r.batch, func(ctx context.Context, limit int) (int64, error) {
			args[0] = limit
			tag, err := r.pool.Exec(ctx, s.sql, args...)
			return tag.RowsAffected(), err
		}); err != nil {
			return err
		}
	}
	return nil
}
