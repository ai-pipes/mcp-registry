package infra

import (
	"context"
	"sort"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgBlobs is app.BlobStore on artifacts.blobs: file content addressed by its SHA-256 (hex).
type pgBlobs struct{ pool *pgxpool.Pool }

var _ app.BlobStore = (*pgBlobs)(nil)

// Get returns the content stored under hash, or nil, nil when there is none.
func (b *pgBlobs) Get(ctx context.Context, hash string) ([]byte, error) {
	content, err := one(scanBytes(b.pool.QueryRow(ctx, `select content from artifacts.blobs where sha256 = $1`, hash)))
	if err != nil || content == nil {
		return nil, err
	}
	return *content, nil
}

func scanBytes(row pgx.Row) ([]byte, error) {
	var b []byte
	err := row.Scan(&b)
	return b, err
}

// insertBlobs stores every blob not stored yet, in one statement. Content is immutable for its
// hash (the application hashes every blob itself), so a stored one is kept as it is.
func insertBlobs(ctx context.Context, tx pgx.Tx, blobs map[string][]byte) error {
	if len(blobs) == 0 {
		return nil
	}
	hashes := make([]string, 0, len(blobs))
	for h := range blobs {
		hashes = append(hashes, h)
	}
	sort.Strings(hashes) // a fixed order: two writers never lock the same keys in opposite orders
	contents := make([][]byte, len(hashes))
	for i, h := range hashes {
		contents[i] = blobs[h]
		if contents[i] == nil {
			contents[i] = []byte{}
		}
	}
	_, err := tx.Exec(ctx, `insert into artifacts.blobs (sha256, content, size)
      select h, c, octet_length(c) from unnest($1::text[], $2::bytea[]) as t(h, c)
      on conflict (sha256) do nothing`, hashes, contents)
	return err
}
