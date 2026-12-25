package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The link to the agents registry is one row (id 1). Every change is one statement on it, or a
// transaction that locks it first, so replicas and concurrent commands serialize on that row and
// only then touch identity.ecosystem_agents.

const (
	// thresholdNow is the database's clock in the form of a threshold of the feed:
	// floor(occurred_at) + 2 (contract S6).
	thresholdNow = `date_trunc('second', now()) + interval '2 seconds'`
	// abandonedLinking is a linking row whose link attempt cannot be alive any more.
	abandonedLinking = `ecosystem_link.state = 'linking' and ecosystem_link.updated_at < now() - interval '5 minutes'`
	// nextGeneration: every change of the link takes a generation no link has had before.
	nextGeneration = `nextval('identity.ecosystem_link_generation')`
	// raisedThreshold refuses every token issued before now and never moves the threshold back.
	raisedThreshold = `greatest(not_before, ` + thresholdNow + `)`
	// standing is a link the feed applies to.
	standing = `state in ('linked', 'refused')`
)

type pgEcosystemLinkRepository struct{ pool *pgxpool.Pool }

func (r *pgEcosystemLinkRepository) Get(ctx context.Context) (*app.EcosystemLink, error) {
	return one(scanEcosystemLink(r.pool.QueryRow(ctx, selectEcosystemLink)))
}

const selectEcosystemLink = `
  select source, state, issuer, registry_url, endpoints, coalesce(resource_id::text, ''),
         coalesce(resource_name, ''), coalesce(audience, ''), key_sealed, generation,
         feed_cursor, feed_ok_at, not_before, ` + abandonedLinking + `
  from identity.ecosystem_link where id = 1`

func scanEcosystemLink(row pgx.Row) (app.EcosystemLink, error) {
	var l app.EcosystemLink
	var endpoints, key []byte
	var notBefore *time.Time
	if err := row.Scan(&l.Source, &l.State, &l.Issuer, &l.RegistryURL, &endpoints, &l.ResourceID,
		&l.ResourceName, &l.Audience, &key, &l.Generation, &l.FeedCursor, &l.FeedOKAt, &notBefore, &l.Abandoned); err != nil {
		return app.EcosystemLink{}, err
	}
	if err := json.Unmarshal(endpoints, &l.Endpoints); err != nil {
		return app.EcosystemLink{}, fmt.Errorf("ecosystem link endpoints: %w", err)
	}
	if key != nil {
		l.KeySealed = kernel.NewSecretBytes(key)
	}
	l.FeedOKAt = utcPtr(l.FeedOKAt)
	if notBefore != nil {
		l.NotBefore = notBefore.UTC()
	}
	return l, nil
}

// linkArgs are $1 to $9 of the statements that write a link: source, issuer, registry_url,
// endpoints, resource_id, resource_name, audience, key_sealed.
func linkArgs(l app.EcosystemLink) ([]any, error) {
	endpoints, err := json.Marshal(l.Endpoints)
	if err != nil {
		return nil, err
	}
	return []any{
		l.Source, l.Issuer, l.RegistryURL, string(endpoints), l.ResourceID, l.ResourceName,
		l.Audience, l.KeySealed.Reveal(),
	}, nil
}

// BeginLink replaces what an earlier link left: in the same transaction every token issued before
// now is refused and the agents are forgotten. Only a first row has no threshold, so a returned one
// tells a replace from an insert. An env row is replaced in any state: the caller refuses first
// while the variables that made it are set. The stored source is link, whatever l says.
func (r *pgEcosystemLinkRepository) BeginLink(ctx context.Context, l app.EcosystemLink) (int64, bool, error) {
	l.Source = app.EcosystemSourceLink
	args, err := linkArgs(l)
	if err != nil {
		return 0, false, err
	}
	var generation int64
	won := false
	err = db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		won = false
		var replaced bool
		err := tx.QueryRow(ctx, `
      insert into identity.ecosystem_link
        (source, state, issuer, registry_url, endpoints, resource_id, resource_name, audience, key_sealed)
      values ($1, 'linking', $2, $3, $4::jsonb, nullif($5, '')::uuid, nullif($6, ''), nullif($7, ''), $8)
      on conflict (id) do update set
        source = excluded.source, state = excluded.state, issuer = excluded.issuer,
        registry_url = excluded.registry_url, endpoints = excluded.endpoints,
        resource_id = excluded.resource_id, resource_name = excluded.resource_name,
        audience = excluded.audience, key_sealed = excluded.key_sealed,
        generation = excluded.generation, feed_cursor = null, feed_ok_at = null,
        not_before = greatest(ecosystem_link.not_before, `+thresholdNow+`), updated_at = now()
      where ecosystem_link.source = 'env' or ecosystem_link.state = 'unlinked' or `+abandonedLinking+`
      returning generation, not_before is not null`, args...).Scan(&generation, &replaced)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		won = true
		if !replaced {
			return nil
		}
		_, err = tx.Exec(ctx, `delete from identity.ecosystem_agents`)
		return err
	})
	if err != nil || !won {
		return 0, false, err
	}
	return generation, true, nil
}

func (r *pgEcosystemLinkRepository) CompleteLink(ctx context.Context, l app.EcosystemLink, audit []kernel.AuditEntry, events []kernel.Event) error {
	l.Source = app.EcosystemSourceLink // as BeginLink stored it
	args, err := linkArgs(l)
	if err != nil {
		return err
	}
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
      update identity.ecosystem_link set
        source = $1, state = 'linked', issuer = $2, registry_url = $3, endpoints = $4::jsonb,
        resource_id = nullif($5, '')::uuid, resource_name = nullif($6, ''), audience = nullif($7, ''),
        key_sealed = $8, generation = `+nextGeneration+`, feed_cursor = null, feed_ok_at = null,
        not_before = `+raisedThreshold+`, updated_at = now()
      where id = 1 and state = 'linking' and generation = $9`, append(args, l.Generation)...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return app.ErrLinkAttemptLost
		}
		if err := outbox.Append(ctx, tx, events); err != nil {
			return err
		}
		return auditlog.Append(ctx, tx, audit)
	})
}

// AbortLink deletes a linking row that carries no threshold. One that does stays as unlinked: an
// abandoned attempt must not forget which tokens are refused.
func (r *pgEcosystemLinkRepository) AbortLink(ctx context.Context, generation int64) error {
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
      update identity.ecosystem_link set state = 'unlinked', key_sealed = null,
        generation = `+nextGeneration+`, feed_cursor = null, feed_ok_at = null, updated_at = now()
      where id = 1 and state = 'linking' and generation = $1 and not_before is not null`, generation)
		if err != nil || tag.RowsAffected() > 0 {
			return err
		}
		_, err = tx.Exec(ctx, `
      delete from identity.ecosystem_link
      where id = 1 and state = 'linking' and generation = $1 and not_before is null`, generation)
		return err
	})
}

func (r *pgEcosystemLinkRepository) Unlink(ctx context.Context, audit []kernel.AuditEntry) error {
	_, err := changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		tag, err := tx.Exec(ctx, `
      update identity.ecosystem_link set state = 'unlinked', key_sealed = null,
        generation = `+nextGeneration+`, feed_cursor = null, feed_ok_at = null,
        not_before = `+raisedThreshold+`, updated_at = now()
      where id = 1 and state <> 'unlinked'`)
		if err != nil || tag.RowsAffected() == 0 {
			return tag, err
		}
		_, err = tx.Exec(ctx, `delete from identity.ecosystem_agents`)
		return tag, err
	})
	return err
}

// SyncEnv keeps a refusal of the same registry and resource: only a successful poll lifts it, even
// when this replica has no resource key to poll with. Without feed (no key) a row that is not refused
// forgets the last success of the feed: a replica that has the key stores it again at its next poll. A
// link row that is unlinked or abandoned in linking is replaced; its cursor is gone already. The
// threshold is raised whenever the row becomes another link.
func (r *pgEcosystemLinkRepository) SyncEnv(ctx context.Context, l app.EcosystemLink, feed bool) (bool, error) {
	l.Source, l.KeySealed = app.EcosystemSourceEnv, kernel.SecretBytes{}
	args, err := linkArgs(l)
	if err != nil {
		return false, err
	}
	conflict := false
	err = db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		conflict = false
		tag, err := tx.Exec(ctx, `
      insert into identity.ecosystem_link
        (source, state, issuer, registry_url, endpoints, resource_id, resource_name, audience, key_sealed)
      values ($1, 'linked', $2, $3, $4::jsonb, nullif($5, '')::uuid, nullif($6, ''), nullif($7, ''), $8)
      on conflict (id) do nothing`, args...)
		if err != nil || tag.RowsAffected() > 0 {
			return err
		}
		var source, issuer, audience string
		var state domain.LinkState
		var abandoned bool
		err = tx.QueryRow(ctx, `
      select source, state, issuer, coalesce(audience, ''), `+abandonedLinking+`
      from identity.ecosystem_link where id = 1 for update`).Scan(&source, &state, &issuer, &audience, &abandoned)
		if err != nil {
			return err
		}
		if source == app.EcosystemSourceLink && state != domain.LinkUnlinked && !abandoned {
			conflict = true
			return nil
		}
		reset := source == app.EcosystemSourceEnv && (issuer != l.Issuer || audience != l.Audience)
		relinked := reset || source == app.EcosystemSourceLink || state == domain.LinkUnlinked || state == domain.LinkLinking
		// The generation changes only when something a reader of the link uses has changed.
		_, err = tx.Exec(ctx, `
      update identity.ecosystem_link set
        source = $1, issuer = $2, registry_url = $3, endpoints = $4::jsonb,
        resource_id = nullif($5, '')::uuid, resource_name = nullif($6, ''), audience = nullif($7, ''),
        key_sealed = $8,
        state = case when source = 'env' and state = 'refused' and not $9 then state else 'linked' end,
        generation = case when $9
          or (source, issuer, registry_url, endpoints) is distinct from ($1, $2, $3, $4::jsonb)
          or (resource_id, resource_name, audience)
             is distinct from (nullif($5, '')::uuid, nullif($6, ''), nullif($7, ''))
          or state in ('linking', 'unlinked') then `+nextGeneration+` else generation end,
        feed_cursor = case when $9 then null else feed_cursor end,
        feed_ok_at = case when $9 or not $11 and state <> 'refused' then null else feed_ok_at end,
        not_before = case when $10 then `+raisedThreshold+` else not_before end,
        updated_at = now()
      where id = 1`, append(args, reset, relinked, feed)...)
		if err != nil || !reset {
			return err
		}
		_, err = tx.Exec(ctx, `delete from identity.ecosystem_agents`)
		return err
	})
	if err != nil {
		return false, err
	}
	return conflict, nil
}

// ApplyFeed takes the row first: a second writer with the same cursor waits for it and then finds
// the cursor moved. The generation tells a link from a later one with the same cursor. greatest
// ignores nulls, so a zero threshold (null) leaves the stored one. The agents are written in id
// order, so that writers of many rows lock them in one order.
func (r *pgEcosystemLinkRepository) ApplyFeed(ctx context.Context, generation int64, oldCursor *string, newCursor string, ch domain.FeedChanges, audit []kernel.AuditEntry) (bool, error) {
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		tag, err := tx.Exec(ctx, `
      update identity.ecosystem_link set feed_cursor = $2, feed_ok_at = now(),
        not_before = greatest(not_before, $3::timestamptz), updated_at = now()
      where id = 1 and `+standing+` and generation = $4 and feed_cursor is not distinct from $1::text`,
			oldCursor, newCursor, threshold(ch.LinkNotBefore), generation)
		if err != nil || tag.RowsAffected() == 0 || len(ch.Agents) == 0 {
			return tag, err
		}
		batch := &pgx.Batch{}
		byID := func(a, b domain.AgentChange) int { return strings.Compare(a.AgentID, b.AgentID) }
		for _, a := range slices.SortedStableFunc(slices.Values(ch.Agents), byID) {
			// $2 is "" when the page leaves the state; a new agent is then active. Retired is final.
			batch.Queue(`
        insert into identity.ecosystem_agents as e (agent_id, state, not_before)
        values ($1, coalesce(nullif($2, ''), 'active'), $3::timestamptz)
        on conflict (agent_id) do update set
          state = case when e.state = 'retired' or $2 = '' then e.state else $2 end,
          not_before = greatest(e.not_before, excluded.not_before),
          updated_at = now()`, a.AgentID, string(a.State), threshold(a.NotBefore))
		}
		return tag, tx.SendBatch(ctx, batch).Close()
	})
}

// threshold is a not_before as a parameter: null for the zero time.
func threshold(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	v := us(t)
	return &v
}

func (r *pgEcosystemLinkRepository) SetState(ctx context.Context, generation int64, s domain.LinkState, audit []kernel.AuditEntry) (bool, error) {
	if s != domain.LinkLinked && s != domain.LinkRefused {
		return false, errors.New("ecosystem link: a standing link is linked or refused")
	}
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `update identity.ecosystem_link set state = $1, updated_at = now()
      where id = 1 and `+standing+` and generation = $2 and state <> $1`, string(s), generation)
	})
}

func (r *pgEcosystemLinkRepository) Resync(ctx context.Context, generation int64, head string, audit []kernel.AuditEntry) (bool, error) {
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `update identity.ecosystem_link set feed_cursor = $1, feed_ok_at = now(),
      not_before = `+raisedThreshold+`, updated_at = now()
      where id = 1 and `+standing+` and generation = $2`, head, generation)
	})
}

// resealAttempts: a compare-and-set lost to a concurrent write is retried this many times in all.
const resealAttempts = 3

// ResealKey does not touch updated_at or the generation: the link is the same.
func (r *pgEcosystemLinkRepository) ResealKey(ctx context.Context, from, to kernel.SecretBox) (kernel.ResealOutcome, error) {
	var none kernel.ResealOutcome
	for range resealAttempts {
		var sealed []byte
		err := r.pool.QueryRow(ctx, `select key_sealed from identity.ecosystem_link where id = 1`).Scan(&sealed)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && sealed == nil {
			return none, nil
		}
		if err != nil {
			return none, err
		}
		out := kernel.Reseal(sealed, from, to)
		if out.Kind != kernel.ResealResealed {
			return out, nil
		}
		tag, err := r.pool.Exec(ctx, `update identity.ecosystem_link set key_sealed = $1 where id = 1 and key_sealed = $2`,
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

type pgEcosystemAgents struct {
	pool  *pgxpool.Pool
	batch int
}

func (r *pgEcosystemAgents) Get(ctx context.Context, agentID string) (*domain.EcosystemAgent, error) {
	if !isUUID(agentID) {
		return nil, nil
	}
	var a domain.EcosystemAgent
	var notBefore *time.Time
	err := r.pool.QueryRow(ctx, `select agent_id::text, state, not_before from identity.ecosystem_agents where agent_id = $1`, agentID).
		Scan(&a.AgentID, &a.State, &notBefore)
	if notBefore != nil {
		a.NotBefore = notBefore.UTC()
	}
	return one(a, err)
}

func (r *pgEcosystemAgents) Sweep(ctx context.Context) (int, error) {
	// The outer condition is checked again on a row a poll changed meanwhile.
	const stale = `state = 'active' and (not_before is null or not_before < now() - $2::interval)`
	n, err := kernel.InBatches(ctx, r.batch, func(ctx context.Context, limit int) (int64, error) {
		tag, err := r.pool.Exec(ctx, `
      delete from identity.ecosystem_agents
      where agent_id in (select agent_id from identity.ecosystem_agents where `+stale+` limit $1)
        and `+stale, limit, domain.EcosystemThresholdRetention)
		return tag.RowsAffected(), err
	})
	return int(n), err
}
