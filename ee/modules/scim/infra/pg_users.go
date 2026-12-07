// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"
	"strconv"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const userColumns = `user_id::text, user_name, coalesce(external_id, ''), created_at, updated_at`

// userNameIndex is the unique index on lower(user_name); a violation of it is a taken userName.
const userNameIndex = "users_user_name_idx"

// PgUsers is app.UserStore over ee_scim.users.
type PgUsers struct{ pool *pgxpool.Pool }

// NewPgUsers builds the User store on pool.
func NewPgUsers(pool *pgxpool.Pool) *PgUsers { return &PgUsers{pool: pool} }

var _ app.UserStore = (*PgUsers)(nil)

func scanUser(row pgx.Row) (*app.UserRecord, error) {
	var r app.UserRecord
	if err := row.Scan(&r.UserID, &r.UserName, &r.ExternalID, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &r, nil
}

// ByID is the record of a user id (a UUID; the caller checks the shape).
func (s *PgUsers) ByID(ctx context.Context, userID string) (*app.UserRecord, error) {
	return scanUser(s.pool.QueryRow(ctx, `select `+userColumns+` from ee_scim.users where user_id = $1`, userID))
}

// ByUserName is the record whose userName equals userName without case (the unique index).
func (s *PgUsers) ByUserName(ctx context.Context, userName string) (*app.UserRecord, error) {
	return scanUser(s.pool.QueryRow(ctx, `select `+userColumns+` from ee_scim.users where lower(user_name) = lower($1)`, userName))
}

// Put creates or replaces the record of rec.UserID; (nil, nil) when another user holds the
// userName (the unique index decides, also against a concurrent write).
func (s *PgUsers) Put(ctx context.Context, rec app.UserRecord) (*app.UserRecord, error) {
	stored, err := scanUser(s.pool.QueryRow(ctx, `insert into ee_scim.users (user_id, user_name, external_id)
		values ($1, $2, nullif($3, ''))
		on conflict (user_id) do update set user_name = excluded.user_name, external_id = excluded.external_id, updated_at = now()
		returning `+userColumns, rec.UserID, rec.UserName, rec.ExternalID))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == userNameIndex {
		return nil, nil
	}
	return stored, err
}

// Delete removes the record of a user id (nothing when there is none).
func (s *PgUsers) Delete(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `delete from ee_scim.users where user_id = $1`, userID)
	return err
}

// filterSQL is the condition of a list filter and its argument: userName without case (the
// index), externalId exactly.
func filterSQL(f *domain.Filter) (string, []any) {
	if f == nil {
		return "", nil
	}
	if f.Attr == "externalId" {
		return ` where external_id = $1`, []any{f.Value}
	}
	return ` where lower(user_name) = lower($1)`, []any{f.Value}
}

// List is a window of the records f picks, oldest first (then by id), and how many it picks.
func (s *PgUsers) List(ctx context.Context, f *domain.Filter, offset, limit int) ([]app.UserRecord, int, error) {
	where, args := filterSQL(f)
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from ee_scim.users`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out := []app.UserRecord{}
	if limit == 0 || offset >= total {
		return out, total, nil
	}
	n := len(args)
	rows, err := s.pool.Query(ctx, `select `+userColumns+` from ee_scim.users`+where+
		` order by created_at, user_id offset $`+strconv.Itoa(n+1)+` limit $`+strconv.Itoa(n+2), append(args, offset, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		rec, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *rec)
	}
	return out, total, rows.Err()
}
