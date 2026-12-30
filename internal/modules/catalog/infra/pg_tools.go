package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgTools is app.ToolRepository on catalog.tools.
type pgTools struct {
	pool *pgxpool.Pool
	// afterEvents: see pgServers.
	afterEvents func() error
}

var _ app.ToolRepository = (*pgTools)(nil)

const toolColumns = `server, name, title, description, input_schema, output_schema, annotations, hidden, access, removed_at, synced_at`

func scanTool(row pgx.Row) (*domain.Tool, error) {
	var st domain.ToolState
	var input, output, ann, access []byte
	var removed *time.Time
	var synced time.Time
	if err := row.Scan(&st.Server, &st.Name, &st.Title, &st.Description, &input, &output, &ann, &st.Hidden, &access, &removed, &synced); err != nil {
		return nil, err
	}
	st.InputSchema = json.RawMessage(input)
	if o := storedJSON(output); o != nil {
		st.OutputSchema = json.RawMessage(o)
	}
	st.Annotations = decodeAnnotations(ann)
	if access != nil { // a stored rule that cannot be read is an error, never "no rule"
		a, err := decodeAccess(access)
		if err != nil {
			return nil, fmt.Errorf("catalog tool %q: %w", domain.FormatToolRef(st.Server, st.Name), err)
		}
		st.Access = &a
	}
	st.RemovedAt = utcPtr(removed)
	st.SyncedAt = synced.UTC()
	return domain.RehydrateTool(st), nil
}

func (r *pgTools) Find(ctx context.Context, server, name string) (*domain.Tool, error) {
	t, err := one(scanTool(r.pool.QueryRow(ctx, `select `+toolColumns+` from catalog.tools where server = $1 and name = $2`, server, name)))
	if err != nil || t == nil {
		return nil, err
	}
	return *t, nil
}

func (r *pgTools) ListByServer(ctx context.Context, server string) ([]*domain.Tool, error) {
	return listTools(ctx, r.pool, `select `+toolColumns+` from catalog.tools where server = $1 order by name`, server)
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func listTools(ctx context.Context, q queryer, sql string, args ...any) ([]*domain.Tool, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*domain.Tool{}
	for rows.Next() {
		t, err := scanTool(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// appendEvents writes the events of a change of a server's tools; for an a2a server the bridge is
// told in the same transaction.
func (r *pgTools) appendEvents(ctx context.Context, tx pgx.Tx, server string, events []kernel.Event) error {
	if len(events) > 0 {
		var kind string
		if err := tx.QueryRow(ctx, `select kind from catalog.servers where slug = $1`, server).Scan(&kind); err != nil {
			return err
		}
		events = domain.WithBridgeNeeds(domain.ServerKind(kind), server, events)
	}
	if err := checkEventTypes(events); err != nil {
		return err
	}
	if err := outbox.Append(ctx, tx, events); err != nil {
		return err
	}
	if r.afterEvents != nil {
		return r.afterEvents()
	}
	return nil
}

// Save writes the hidden flag (nothing else is the admin's to change), the events and the audit
// records, in one transaction.
func (r *pgTools) Save(ctx context.Context, t *domain.Tool, eff kernel.Effects) error {
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update catalog.tools set hidden = $3 where server = $1 and name = $2`, t.Server(), t.Name(), t.Hidden())
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return domainErr(domain.CodeNotFound, "tool %q not found", t.Ref())
		}
		if err := auditlog.Append(ctx, tx, eff.Audit); err != nil {
			return err
		}
		return r.appendEvents(ctx, tx, t.Server(), eff.Events)
	})
}

func (r *pgTools) ListRules(ctx context.Context) ([]app.ToolRule, error) {
	rows, err := r.pool.Query(ctx, `select server, name, access from catalog.tools
      where access is not null and not hidden and removed_at is null order by server, name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.ToolRule, error) {
		var rule app.ToolRule
		var access []byte
		if err := row.Scan(&rule.Server, &rule.Name, &access); err != nil {
			return rule, err
		}
		var err error
		if rule.Access, err = decodeAccess(access); err != nil {
			return rule, fmt.Errorf("catalog tool %q: %w", domain.FormatToolRef(rule.Server, rule.Name), err)
		}
		return rule, nil
	})
}

// lockServer takes the server's row lock first in every transaction that writes several tools of a
// server, so two of them never wait for each other's tools. It returns the server's new_tools as of
// the lock: an edit of the setting is committed before it or waits.
func lockServer(ctx context.Context, tx pgx.Tx, server string) (domain.NewTools, error) {
	var newTools string
	err := tx.QueryRow(ctx, `select new_tools from catalog.servers where slug = $1 for update`, server).Scan(&newTools)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domainErr(domain.CodeNotFound, "server %q not found", server)
	}
	return domain.NewTools(newTools), err
}

// editRow is one element of the jsonb batch of EditTools. A nil Access becomes SQL NULL.
type editRow struct {
	Name   string          `json:"name"`
	Hidden bool            `json:"hidden"`
	Access json.RawMessage `json:"access"`
}

// EditTools locks the tool rows too: Save writes a hidden flag without the server's lock.
func (r *pgTools) EditTools(ctx context.Context, server string, names []string, edit func([]*domain.Tool) ([]*domain.Tool, kernel.Effects, error)) error {
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := lockServer(ctx, tx, server); err != nil {
			return err
		}
		stored, err := listTools(ctx, tx, `select `+toolColumns+` from catalog.tools
          where server = $1 and name = any($2::text[]) order by name for update`, server, names)
		if err != nil {
			return err
		}
		byName := make(map[string]*domain.Tool, len(stored))
		for _, t := range stored {
			byName[t.Name()] = t
		}
		tools := make([]*domain.Tool, len(names))
		for i, name := range names {
			if tools[i] = byName[name]; tools[i] == nil {
				return domainErr(domain.CodeNotFound, "tool %q not found", domain.FormatToolRef(server, name))
			}
		}
		changed, eff, err := edit(tools)
		if err != nil || len(changed) == 0 {
			return err
		}
		batch := make([]editRow, len(changed))
		for i, t := range changed {
			batch[i] = editRow{Name: t.Name(), Hidden: t.Hidden()}
			if a := t.Access(); a != nil {
				if batch[i].Access, err = encodeAccess(*a); err != nil {
					return err
				}
			}
		}
		text, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update catalog.tools t set hidden = x.hidden, access = x.access
          from jsonb_to_recordset($2::text::jsonb) as x(name text, hidden boolean, access jsonb)
          where t.server = $1 and t.name = x.name`, server, string(text)); err != nil {
			return err
		}
		if err := auditlog.Append(ctx, tx, eff.Audit); err != nil {
			return err
		}
		return r.appendEvents(ctx, tx, server, eff.Events)
	})
}

// upsertRow is one element of the jsonb batch of ApplySnapshot, key for key as the TypeScript
// repository builds it. A nil RawMessage marshals as null, which jsonb_to_recordset turns into
// SQL NULL for output_schema.
type upsertRow struct {
	Server       string          `json:"server"`
	Name         string          `json:"name"`
	Title        *string         `json:"title"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema"`
	Annotations  json.RawMessage `json:"annotations"`
	Hidden       bool            `json:"hidden"`
	RemovedAt    *time.Time      `json:"removed_at"`
	SyncedAt     time.Time       `json:"synced_at"`
}

// ApplySnapshot, in ONE transaction: locks the server row (this serialises concurrent
// synchronisations of one server and fails early for an unknown one), reads its tools,
// reconciles them with the snapshot, upserts the result without touching the hidden flag or the rule
// of a stored tool, and appends the events. The stored tools are read in name order (the TypeScript
// query has no ORDER BY, so its order is the heap's; the domain's "newly removed in stored order" is then deterministic here).
func (r *pgTools) ApplySnapshot(ctx context.Context, server string, snapshot []domain.ToolSnapshot, now time.Time) (app.SnapshotResult, error) {
	var res app.SnapshotResult
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		newTools, err := lockServer(ctx, tx, server)
		if err != nil {
			return err
		}
		existing, err := listTools(ctx, tx, `select `+toolColumns+` from catalog.tools where server = $1 order by name`, server)
		if err != nil {
			return err
		}
		rec := domain.ReconcileTools(server, newTools, existing, snapshot, now)
		if len(rec.Upserts) > 0 {
			batch := make([]upsertRow, len(rec.Upserts))
			for i, t := range rec.Upserts {
				ann, err := json.Marshal(t.Annotations())
				if err != nil {
					return err
				}
				removed := usPtr(t.RemovedAt())
				batch[i] = upsertRow{
					Server: t.Server(), Name: t.Name(), Title: t.Title(), Description: t.Description(),
					InputSchema: t.InputSchema(), OutputSchema: t.OutputSchema(), Annotations: ann, Hidden: t.Hidden(),
					RemovedAt: removed, SyncedAt: us(t.SyncedAt()),
				}
			}
			text, err := json.Marshal(batch)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `insert into catalog.tools (server, name, title, description, input_schema,
                output_schema, annotations, hidden, removed_at, synced_at)
              select server, name, title, description, input_schema, output_schema, annotations,
                hidden, removed_at, synced_at
              from jsonb_to_recordset($1::text::jsonb) as x(
                server text, name text, title text, description text, input_schema jsonb,
                output_schema jsonb, annotations jsonb, hidden boolean, removed_at timestamptz,
                synced_at timestamptz)
              on conflict (server, name) do update set
                title = excluded.title, description = excluded.description,
                input_schema = excluded.input_schema, output_schema = excluded.output_schema,
                annotations = excluded.annotations, removed_at = excluded.removed_at,
                synced_at = excluded.synced_at`, string(text)); err != nil {
				return err
			}
		}
		if err := r.appendEvents(ctx, tx, server, rec.Events); err != nil {
			return err
		}
		res = app.SnapshotResult{ChangedRefs: rec.ChangedRefs, AddedRefs: rec.AddedRefs, RemovedRefs: rec.RemovedRefs}
		return nil
	})
	return res, err
}
