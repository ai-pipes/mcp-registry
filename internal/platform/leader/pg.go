package leader

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgStore keeps the leases in platform.leases. Each call is one statement on a pooled connection,
// so nothing is held between calls (a pooler in transaction mode is fine).
type PgStore struct{ pool *pgxpool.Pool }

var _ Store = (*PgStore)(nil)

// NewPgStore returns the store over pool.
func NewPgStore(pool *pgxpool.Pool) *PgStore { return &PgStore{pool: pool} }

// acquireSQL takes the lease when it is absent or expired, or renews it for its holder; a row
// comes back only when holder holds it afterwards. holder_started_at changes only with the holder.
const acquireSQL = `insert into platform.leases (name, holder, holder_started_at, expires_at)
values ($1, $2, now(), now() + $3::bigint * interval '1 millisecond')
on conflict (name) do update set
  holder = excluded.holder,
  holder_started_at = case when platform.leases.holder = excluded.holder
    then platform.leases.holder_started_at else now() end,
  expires_at = excluded.expires_at
where platform.leases.expires_at <= now() or platform.leases.holder = excluded.holder
returning holder`

// Acquire implements Store.
func (s *PgStore) Acquire(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	var got string
	err := s.pool.QueryRow(ctx, acquireSQL, name, holder, ttl.Milliseconds()).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return got == holder, nil
}

// Release implements Store: the lease ends now, so any replica may take it on its next attempt.
func (s *PgStore) Release(ctx context.Context, name, holder string) error {
	_, err := s.pool.Exec(ctx, `update platform.leases set expires_at = now() where name = $1 and holder = $2`, name, holder)
	return err
}
