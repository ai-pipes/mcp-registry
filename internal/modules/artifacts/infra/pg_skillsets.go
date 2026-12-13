package infra

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// foreignKeyViolation is the Postgres error code of a foreign key violation.
const foreignKeyViolation = "23503"

// pgSkillSets is app.SkillSetRepository on artifacts.baselines, subscriptions and hidden.
type pgSkillSets struct{ pool *pgxpool.Pool }

var _ app.SkillSetRepository = (*pgSkillSets)(nil)

func artifactNotFound() error { return domainErr(domain.CodeNotFound, "artifact not found") }

// Baselines lists every baseline ordered by artifact id; empty (not nil) when there is none.
func (r *pgSkillSets) Baselines(ctx context.Context) ([]domain.Baseline, error) {
	rows, err := r.pool.Query(ctx, `select artifact_id::text, access, mode from artifacts.baselines order by artifact_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Baseline{}
	for rows.Next() {
		var b domain.Baseline
		var access []byte
		var mode string
		if err := rows.Scan(&b.ArtifactID, &access, &mode); err != nil {
			return nil, err
		}
		if b.Access, err = decodeAccess(access); err != nil {
			return nil, err
		}
		b.Mode = domain.BaselineMode(mode)
		out = append(out, b)
	}
	return out, rows.Err()
}

// PutBaseline upserts the artifact's baseline and writes the audit records in one transaction; an
// artifact that does not exist is not_found and writes nothing.
func (r *pgSkillSets) PutBaseline(ctx context.Context, b domain.Baseline, audit []kernel.AuditEntry) error {
	if !isUUID(b.ArtifactID) {
		return artifactNotFound()
	}
	access, err := encodeAccess(b.Access)
	if err != nil {
		return err
	}
	err = db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `insert into artifacts.baselines (artifact_id, access, mode, updated_at)
          values ($1::uuid, $2::text::jsonb, $3, now())
          on conflict (artifact_id) do update set access = excluded.access, mode = excluded.mode, updated_at = excluded.updated_at`,
			b.ArtifactID, string(access), string(b.Mode)); err != nil {
			return err
		}
		return auditlog.Append(ctx, tx, audit)
	})
	if isViolation(err, foreignKeyViolation) {
		return artifactNotFound()
	}
	return err
}

// RemoveBaseline deletes the artifact's baseline (none is fine) and writes the audit records.
func (r *pgSkillSets) RemoveBaseline(ctx context.Context, artifactID string, audit []kernel.AuditEntry) error {
	if !isUUID(artifactID) {
		return nil
	}
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from artifacts.baselines where artifact_id = $1::uuid`, artifactID); err != nil {
			return err
		}
		return auditlog.Append(ctx, tx, audit)
	})
}

// Subscriptions lists the user's subscriptions ordered by (artifact id, folder id); a user's
// subscription has an artifact or a folder, and nulls sort last, so artifacts come first.
func (r *pgSkillSets) Subscriptions(ctx context.Context, userID string) ([]domain.Subscription, error) {
	out := []domain.Subscription{}
	if !isUUID(userID) {
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `select coalesce(artifact_id::text, ''), coalesce(folder_id::text, '')
      from artifacts.subscriptions where user_id = $1::uuid order by artifact_id, folder_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s domain.Subscription
		if err := rows.Scan(&s.ArtifactID, &s.FolderID); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// subscriptionArgs are the query arguments of a subscription: SQL null for the side not set. ok is
// false when a side is set but names no row (not a UUID); err is invalid_input for a subscription
// that is not exactly one of artifact and folder.
func subscriptionArgs(s domain.Subscription) (artifact, folder *string, ok bool, err error) {
	if (s.ArtifactID == "") == (s.FolderID == "") {
		return nil, nil, false, domainErr(domain.CodeInvalidInput, "a subscription names exactly one artifact or one folder")
	}
	if s.ArtifactID != "" {
		return &s.ArtifactID, nil, isUUID(s.ArtifactID), nil
	}
	return nil, &s.FolderID, isUUID(s.FolderID), nil
}

// Subscribe adds the subscription; subscribing twice is fine. A missing artifact or folder is
// not_found.
func (r *pgSkillSets) Subscribe(ctx context.Context, userID string, s domain.Subscription) error {
	artifact, folder, ok, err := subscriptionArgs(s)
	if err != nil {
		return err
	}
	if !ok || !isUUID(userID) {
		return domainErr(domain.CodeNotFound, "subscription target not found")
	}
	_, err = r.pool.Exec(ctx, `insert into artifacts.subscriptions (user_id, artifact_id, folder_id)
      values ($1::uuid, $2::uuid, $3::uuid) on conflict do nothing`, userID, artifact, folder)
	if isViolation(err, foreignKeyViolation) {
		return domainErr(domain.CodeNotFound, "subscription target not found")
	}
	return err
}

// Unsubscribe removes exactly that subscription of the user; none is fine.
func (r *pgSkillSets) Unsubscribe(ctx context.Context, userID string, s domain.Subscription) error {
	artifact, folder, ok, err := subscriptionArgs(s)
	if err != nil {
		return err
	}
	if !ok || !isUUID(userID) {
		return nil
	}
	_, err = r.pool.Exec(ctx, `delete from artifacts.subscriptions
      where user_id = $1::uuid and artifact_id is not distinct from $2::uuid and folder_id is not distinct from $3::uuid`,
		userID, artifact, folder)
	return err
}

// Hidden is the set of artifact ids the user hid; empty and non-nil when there are none.
func (r *pgSkillSets) Hidden(ctx context.Context, userID string) (map[string]bool, error) {
	out := map[string]bool{}
	if !isUUID(userID) {
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `select artifact_id::text from artifacts.hidden where user_id = $1::uuid`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetHidden hides (idempotent) or shows again the artifact for the user. Hiding a missing artifact
// is not_found.
func (r *pgSkillSets) SetHidden(ctx context.Context, userID, artifactID string, hidden bool) error {
	if !isUUID(userID) || !isUUID(artifactID) {
		if hidden {
			return artifactNotFound()
		}
		return nil
	}
	if !hidden {
		_, err := r.pool.Exec(ctx, `delete from artifacts.hidden where user_id = $1::uuid and artifact_id = $2::uuid`, userID, artifactID)
		return err
	}
	_, err := r.pool.Exec(ctx, `insert into artifacts.hidden (user_id, artifact_id) values ($1::uuid, $2::uuid) on conflict do nothing`,
		userID, artifactID)
	if isViolation(err, foreignKeyViolation) {
		return artifactNotFound()
	}
	return err
}
