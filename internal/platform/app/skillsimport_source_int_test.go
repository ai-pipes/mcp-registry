//go:build integration

package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgconn"
)

func openTS(t *testing.T, url string) *tsSource {
	t.Helper()
	s, err := openTSSource(context.Background(), url)
	if err != nil {
		t.Fatalf("openTSSource: %v", err)
	}
	t.Cleanup(func() { s.Close(context.Background()) })
	return s
}

func wantCommandError(t *testing.T, err error, want string) {
	t.Helper()
	var ce *CommandErr
	if !errors.As(err, &ce) || ce.Msg != want {
		t.Fatalf("error %v (%T), want CommandError %q", err, err, want)
	}
}

func TestTSSourceReadsTheStandardFixture(t *testing.T) {
	url, pool := startTS(t)
	fx := seedStandard(t, pool)
	s := openTS(t, url)

	got, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Folders) != 3 || len(got.Users) != 3 || len(got.Skills) != 2 || len(got.Subagents) != 1 {
		t.Fatalf("counts: %d folders, %d users, %d skills, %d subagents", len(got.Folders), len(got.Users), len(got.Skills), len(got.Subagents))
	}
	deploy := got.Skills[0]
	var numbers []int
	var restored []string
	for _, v := range deploy.Versions {
		numbers = append(numbers, v.Number)
		r := "nil"
		if v.RestoredFrom != nil {
			r = fmt.Sprint(*v.RestoredFrom)
		}
		restored = append(restored, r)
	}
	if fmt.Sprint(numbers) != "[1 2 3]" || fmt.Sprint(restored) != "[nil nil 1]" {
		t.Fatalf("deploy versions %v, restored from %v", numbers, restored)
	}
	if deploy.Source == nil || deploy.Source.SyncedVersion != 2 {
		t.Fatalf("deploy source %+v", deploy.Source)
	}
	var paths []string
	for _, f := range deploy.Versions[0].Files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "SKILL.md,img.png,scripts/run.sh" {
		t.Fatalf("deploy v1 files %v", paths)
	}
	sub := got.Subagents[0].Versions[1].Files
	if len(sub) != 1 || sub[0].Path != "SUBAGENT.md" || sub[0].SHA256 != tsHash([]byte(tsReviewerV2)) {
		t.Fatalf("reviewer v2 files %+v", sub)
	}
	if !got.Skills[0].Versions[0].CreatedAt.Equal(fx.Snapshot.Skills[0].Versions[0].CreatedAt) || got.Skills[0].Versions[0].CreatedAt.Nanosecond()%1000 != 0 || got.Skills[0].Versions[0].CreatedAt.Nanosecond() == 0 {
		t.Fatalf("deploy v1 created at %v, want %v", got.Skills[0].Versions[0].CreatedAt, fx.Snapshot.Skills[0].Versions[0].CreatedAt)
	}
	if !reflect.DeepEqual(got, fx.Snapshot) {
		t.Fatalf("snapshot:\n got %+v\nwant %+v", got, fx.Snapshot)
	}
}

func TestTSSourceIsReadOnly(t *testing.T) {
	url, pool := startTS(t)
	seedStandard(t, pool)
	s := openTS(t, url)
	ctx := context.Background()

	var setting string
	if err := s.conn.QueryRow(ctx, `show default_transaction_read_only`).Scan(&setting); err != nil {
		t.Fatal(err)
	}
	if setting != "on" {
		t.Fatalf("default_transaction_read_only = %q", setting)
	}
	var isolation string
	if err := s.tx.QueryRow(ctx, `show transaction_isolation`).Scan(&isolation); err != nil {
		t.Fatal(err)
	}
	if isolation != "repeatable read" {
		t.Fatalf("transaction_isolation = %q", isolation)
	}
	_, err := s.tx.Exec(ctx, `insert into catalog.folders (id, slug, name, description, status) values (gen_random_uuid(), 'x', 'X', '', 'active')`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("write in the source transaction: %v, want SQLSTATE 25006", err)
	}
}

func TestTSSourceSnapshotIgnoresLaterChanges(t *testing.T) {
	url, pool := startTS(t)
	fx := seedStandard(t, pool)
	s := openTS(t, url)
	ctx := context.Background()

	if _, err := s.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into catalog.folders (id, slug, name, description, status) values (gen_random_uuid(), 'later', 'Later', '', 'active')`); err != nil {
		t.Fatal(err)
	}
	got, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Folders, fx.Snapshot.Folders) {
		t.Fatalf("folders after a concurrent insert: %+v", got.Folders)
	}
}

func TestTSSourceRefusesAnUnknownSchema(t *testing.T) {
	ctx := context.Background()
	t.Run("an unknown migration", func(t *testing.T) {
		url, pool := startTS(t)
		if _, err := pool.Exec(ctx, `insert into platform.schema_migrations (name) values ('0013_future.sql')`); err != nil {
			t.Fatal(err)
		}
		_, err := openTSSource(ctx, url)
		wantCommandError(t, err, "the skills-registry database has migration 0013_future.sql, which this command does not know")
	})
	t.Run("a missing migration", func(t *testing.T) {
		url, pool := startTS(t)
		if _, err := pool.Exec(ctx, `delete from platform.schema_migrations where name = '0011_catalog_subagents.sql'`); err != nil {
			t.Fatal(err)
		}
		_, err := openTSSource(ctx, url)
		wantCommandError(t, err, "the skills-registry database lacks migration 0011_catalog_subagents.sql: upgrade skills-registry first")
	})
	t.Run("an empty database", func(t *testing.T) {
		_, err := openTSSource(ctx, pgtest.StartURL(t))
		wantCommandError(t, err, "this is not a skills-registry database")
	})
}

func TestTSSourceErrorsNeverQuoteTheURL(t *testing.T) {
	ctx := context.Background()
	_, err := openTSSource(ctx, "postgres://u:hunter2@127.0.0.1:1/x")
	wantCommandError(t, err, "cannot connect to the skills-registry database")
	for _, part := range []string{"hunter2", "u:", "127.0.0.1"} {
		if strings.Contains(err.Error(), part) {
			t.Fatalf("error %q quotes %q", err, part)
		}
	}
	_, err = openTSSource(ctx, "postgres://%zz")
	wantCommandError(t, err, "the skills-registry database URL is not valid")
}

func TestTSSourceBlobs(t *testing.T) {
	url, pool := startTS(t)
	fx := seedStandard(t, pool)
	s := openTS(t, url)

	png := tsHash(tsDeployImage)
	run := tsHash([]byte(tsDeployRun))
	unknown := tsHash([]byte("not stored"))
	got, err := s.Blobs(context.Background(), []string{png, run, unknown})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !reflect.DeepEqual(got[png], fx.Blobs[png]) || string(got[run]) != tsDeployRun {
		t.Fatalf("blobs: %v", got)
	}
	if _, ok := got[unknown]; ok {
		t.Fatal("an unknown hash is present")
	}
}

func TestTSSourceRefusesABlobOverTheFileLimit(t *testing.T) {
	url, pool := startTS(t)
	big := make([]byte, tsMaxBlobBytes+1)
	h := tsHash(big)
	if _, err := pool.Exec(context.Background(), `insert into catalog.blobs (hash, bytes, size) values ($1, $2, $3)`, h, big, len(big)); err != nil {
		t.Fatal(err)
	}
	s := openTS(t, url)
	_, err := s.Blobs(context.Background(), []string{h})
	wantCommandError(t, err, fmt.Sprintf("the skills-registry database has blob %s of %d bytes, over the limit of %d", h, len(big), tsMaxBlobBytes))
}
