package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The bridge is one row (id 1); identity.bridge_delegations, bridge_consents and bridge_logins hold
// what it keeps of each person.

// Nothing is stored for, or read about, a person who is disabled: a store locks their row, so a
// disable that runs beside it is waited for, and every read leaves them out.

// enabledPerson is the condition of a read: the row's person is not disabled.
const enabledPerson = `exists (select 1 from identity.users u where u.id = user_id and not u.disabled)`

// forEnabled runs write in a transaction that holds the person's row, as pgTokenRepository.Insert
// does. For a person who is unknown or disabled nothing is written, the audit records included.
func forEnabled(ctx context.Context, pool *pgxpool.Pool, userID string, audit []kernel.AuditEntry, write func(pgx.Tx) error) error {
	if !isUUID(userID) {
		return nil
	}
	err := db.InTx(ctx, pool, func(tx pgx.Tx) error {
		var one int
		err := tx.QueryRow(ctx, `select 1 from identity.users where id = $1 and not disabled for share`, userID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		if err := write(tx); err != nil {
			return err
		}
		return auditlog.Append(ctx, tx, audit)
	})
	if errors.Is(err, errNothingStored) {
		return nil
	}
	return err
}

// pgBridge is app.BridgeRepository.
type pgBridge struct{ pool *pgxpool.Pool }

var _ app.BridgeRepository = (*pgBridge)(nil)

// needRow is a domain.BridgeNeed as identity.bridge.needs keeps it.
type needRow struct {
	Server     string   `json:"server"`
	ServerName string   `json:"serverName"`
	AgentID    string   `json:"agentId"`
	Skills     []string `json:"skills"`
}

func encodeNeeds(needs []domain.BridgeNeed) (string, error) {
	rows := make([]needRow, len(needs)) // never null
	for i, n := range needs {
		rows[i] = needRow(n)
	}
	b, err := json.Marshal(rows)
	return string(b), err
}

func decodeNeeds(raw []byte) ([]domain.BridgeNeed, error) {
	var rows []needRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("bridge needs: %w", err)
	}
	out := make([]domain.BridgeNeed, len(rows))
	for i, r := range rows {
		out[i] = domain.BridgeNeed(r)
	}
	return out, nil
}

func (r *pgBridge) Get(ctx context.Context) (*app.Bridge, error) {
	var b app.Bridge
	var key, needs []byte
	err := r.pool.QueryRow(ctx, `
    select agent_id::text, state, key_sealed, thumbprint, link_generation, needs, needs_version,
           registered_version, coalesce(card_status, ''), registered_at
    from identity.bridge where id = 1`).Scan(&b.AgentID, &b.State, &key, &b.Thumbprint, &b.LinkGeneration,
		&needs, &b.NeedsVersion, &b.RegisteredVersion, &b.CardStatus, &b.RegisteredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if b.Needs, err = decodeNeeds(needs); err != nil {
		return nil, err
	}
	b.KeySealed = kernel.NewSecretBytes(key)
	b.RegisteredAt = utcPtr(b.RegisteredAt)
	return &b, nil
}

func (r *pgBridge) Create(ctx context.Context, b app.Bridge, audit []kernel.AuditEntry) (bool, error) {
	needs, err := encodeNeeds(b.Needs)
	if err != nil {
		return false, err
	}
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `
      insert into identity.bridge
        (agent_id, state, key_sealed, thumbprint, link_generation, needs, needs_version, registered_version, card_status)
      values ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, nullif($9, ''))
      on conflict (id) do nothing`, b.AgentID, string(b.State), b.KeySealed.Reveal(), b.Thumbprint, b.LinkGeneration,
			needs, b.NeedsVersion, b.RegisteredVersion, string(b.CardStatus))
	})
}

// SetNeeds compares the needs as jsonb in the update itself, so of two replicas setting the same
// needs one bumps the version.
func (r *pgBridge) SetNeeds(ctx context.Context, needs []domain.BridgeNeed) (int64, bool, error) {
	doc, err := encodeNeeds(needs)
	if err != nil {
		return 0, false, err
	}
	var version int64
	err = r.pool.QueryRow(ctx, `
    update identity.bridge set needs = $1::jsonb, needs_version = needs_version + 1, updated_at = now()
    where id = 1 and needs is distinct from $1::jsonb
    returning needs_version`, doc).Scan(&version)
	if err == nil {
		return version, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, false, err
	}
	err = r.pool.QueryRow(ctx, `select needs_version from identity.bridge where id = 1`).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return version, false, err
}

func (r *pgBridge) RecordRegistration(ctx context.Context, thumbprint string, version int64, status domain.CardStatus, active bool) error {
	_, err := r.pool.Exec(ctx, `
    update identity.bridge set registered_version = $1, card_status = nullif($2, ''), registered_at = now(),
      state = case when $3 then 'active' else state end, updated_at = now()
    where id = 1 and thumbprint = $4`, version, string(status), active, thumbprint)
	return err
}

func (r *pgBridge) Delete(ctx context.Context, thumbprint string, audit []kernel.AuditEntry) error {
	_, err := changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		tag, err := tx.Exec(ctx, `delete from identity.bridge where id = 1 and thumbprint = $1`, thumbprint)
		if err != nil || tag.RowsAffected() == 0 {
			return tag, err
		}
		for _, q := range []string{
			`delete from identity.bridge_delegations`,
			`delete from identity.bridge_consents`,
			`delete from identity.bridge_logins`,
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return tag, err
			}
		}
		return tag, nil
	})
	return err
}

// ResealKey does as that of the link: a compare-and-set on the sealed value.
func (r *pgBridge) ResealKey(ctx context.Context, from, to kernel.SecretBox) (kernel.ResealOutcome, error) {
	var none kernel.ResealOutcome
	for range resealAttempts {
		var sealed []byte
		err := r.pool.QueryRow(ctx, `select key_sealed from identity.bridge where id = 1`).Scan(&sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		if err != nil {
			return none, err
		}
		out := kernel.Reseal(sealed, from, to)
		if out.Kind != kernel.ResealResealed {
			return out, nil
		}
		tag, err := r.pool.Exec(ctx, `update identity.bridge set key_sealed = $1 where id = 1 and key_sealed = $2`,
			out.Sealed.Reveal(), sealed)
		if err != nil {
			return none, err
		}
		if tag.RowsAffected() > 0 {
			return out, nil
		}
	}
	return kernel.ResealOutcome{Kind: kernel.ResealUnreadable}, nil
}

// pgBridgeDelegations is app.BridgeDelegations.
type pgBridgeDelegations struct{ pool *pgxpool.Pool }

var _ app.BridgeDelegations = (*pgBridgeDelegations)(nil)

func (r *pgBridgeDelegations) Get(ctx context.Context, userID string) (string, bool, error) {
	if !isUUID(userID) {
		return "", false, nil
	}
	var id string
	err := r.pool.QueryRow(ctx, `select delegation_id::text from identity.bridge_delegations
    where user_id = $1 and `+enabledPerson, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

func (r *pgBridgeDelegations) Put(ctx context.Context, userID, delegationID string, audit []kernel.AuditEntry) error {
	return forEnabled(ctx, r.pool, userID, audit, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
      insert into identity.bridge_delegations (user_id, delegation_id) values ($1, $2)
      on conflict (user_id) do update set delegation_id = excluded.delegation_id, updated_at = now()`,
			userID, delegationID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `delete from identity.bridge_consents where user_id = $1`, userID)
		return err
	})
}

func (r *pgBridgeDelegations) Forget(ctx context.Context, userID, delegationID string, audit []kernel.AuditEntry) error {
	if !isUUID(userID) || !isUUID(delegationID) {
		return nil
	}
	_, err := changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `delete from identity.bridge_delegations where user_id = $1 and delegation_id = $2`, userID, delegationID)
	})
	return err
}

// pgBridgeConsents is app.BridgeConsents. A consent request's id is not a secret.
type pgBridgeConsents struct{ pool *pgxpool.Pool }

var _ app.BridgeConsents = (*pgBridgeConsents)(nil)

const consentColumns = `user_id::text, consent_request_id, server, agent_id::text, scope, state = 'denied',
  interval_seconds, next_poll_at, expires_at`

func scanConsent(row pgx.Row) (app.BridgeConsent, error) {
	var c app.BridgeConsent
	var seconds int
	if err := row.Scan(&c.UserID, &c.ConsentRequestID, &c.Server, &c.AgentID, &c.Scope, &c.Denied,
		&seconds, &c.NextPollAt, &c.ExpiresAt); err != nil {
		return app.BridgeConsent{}, err
	}
	c.Interval = time.Duration(seconds) * time.Second
	c.NextPollAt, c.ExpiresAt = c.NextPollAt.UTC(), c.ExpiresAt.UTC()
	return c, nil
}

func (r *pgBridgeConsents) Put(ctx context.Context, c app.BridgeConsent) error {
	state := "pending"
	if c.Denied {
		state = "denied"
	}
	return forEnabled(ctx, r.pool, c.UserID, nil, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
    insert into identity.bridge_consents
      (user_id, consent_request_id, server, agent_id, scope, state, interval_seconds, next_poll_at, expires_at)
    values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
    on conflict (user_id) do update set
      consent_request_id = excluded.consent_request_id, server = excluded.server, agent_id = excluded.agent_id,
      scope = excluded.scope, state = excluded.state, interval_seconds = excluded.interval_seconds,
      next_poll_at = excluded.next_poll_at, expires_at = excluded.expires_at, created_at = now()`,
			c.UserID, c.ConsentRequestID, c.Server, c.AgentID, c.Scope, state, int(c.Interval/time.Second),
			us(c.NextPollAt), us(c.ExpiresAt))
		return err
	})
}

func (r *pgBridgeConsents) Get(ctx context.Context, userID string) (*app.BridgeConsent, error) {
	if !isUUID(userID) {
		return nil, nil
	}
	return one(scanConsent(r.pool.QueryRow(ctx, `select `+consentColumns+` from identity.bridge_consents
    where user_id = $1 and `+enabledPerson, userID)))
}

// Due takes now from the caller, whose clock also set the times it compares.
func (r *pgBridgeConsents) Due(ctx context.Context, now time.Time, limit int) ([]app.BridgeConsent, error) {
	var out []app.BridgeConsent
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		out = nil
		if _, err := tx.Exec(ctx, `delete from identity.bridge_consents where expires_at <= $1`, us(now)); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
      select `+consentColumns+` from identity.bridge_consents
      where state = 'pending' and next_poll_at <= $1 and `+enabledPerson+`
      order by next_poll_at, user_id limit $2`, us(now), limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.BridgeConsent, error) { return scanConsent(row) })
		return err
	})
	return out, err
}

func (r *pgBridgeConsents) Reschedule(ctx context.Context, userID, consentRequestID string, next time.Time, interval time.Duration) error {
	return r.exec(ctx, userID, `update identity.bridge_consents set next_poll_at = $3, interval_seconds = $4
    where user_id = $1 and consent_request_id = $2`, userID, consentRequestID, us(next), int(interval/time.Second))
}

func (r *pgBridgeConsents) Deny(ctx context.Context, userID, consentRequestID string) error {
	return r.exec(ctx, userID, `update identity.bridge_consents set state = 'denied'
    where user_id = $1 and consent_request_id = $2`, userID, consentRequestID)
}

func (r *pgBridgeConsents) Delete(ctx context.Context, userID, consentRequestID string) error {
	return r.exec(ctx, userID, `delete from identity.bridge_consents where user_id = $1 and consent_request_id = $2`,
		userID, consentRequestID)
}

func (r *pgBridgeConsents) exec(ctx context.Context, userID, query string, args ...any) error {
	if !isUUID(userID) {
		return nil
	}
	_, err := r.pool.Exec(ctx, query, args...)
	return err
}

// pgBridgeLogins is app.BridgeLogins.
type pgBridgeLogins struct{ pool *pgxpool.Pool }

var _ app.BridgeLogins = (*pgBridgeLogins)(nil)

// Insert removes expired attempts as that of identity.oidc_pending does: by the database clock,
// with a minute's margin, never an unexpired one.
func (r *pgBridgeLogins) Insert(ctx context.Context, l app.BridgeLogin) error {
	if _, err := r.pool.Exec(ctx, `delete from identity.bridge_logins where expires_at < now() - interval '1 minute'`); err != nil {
		return err
	}
	return forEnabled(ctx, r.pool, l.UserID, nil, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
    insert into identity.bridge_logins (state, code_verifier, nonce, user_id, server, started_at, expires_at)
    values ($1, $2, $3, $4, $5, $6, $7)`, l.State.Reveal(), l.CodeVerifier.Reveal(), l.Nonce.Reveal(),
			l.UserID, l.Server, us(l.StartedAt), us(l.ExpiresAt))
		return err
	})
}

func (r *pgBridgeLogins) Consume(ctx context.Context, state string) (*app.BridgeLogin, error) {
	var l app.BridgeLogin
	var st, verifier, nonce string
	var started, expires time.Time
	err := r.pool.QueryRow(ctx, `delete from identity.bridge_logins where state = $1 and `+enabledPerson+`
    returning state, code_verifier, nonce, user_id::text, server, started_at, expires_at`, state).
		Scan(&st, &verifier, &nonce, &l.UserID, &l.Server, &started, &expires)
	l.State, l.CodeVerifier, l.Nonce = kernel.NewSecret(st), kernel.NewSecret(verifier), kernel.NewSecret(nonce)
	l.StartedAt, l.ExpiresAt = started.UTC(), expires.UTC()
	return one(l, err)
}
