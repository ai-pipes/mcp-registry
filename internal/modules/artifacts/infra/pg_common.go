package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// uniqueViolation is the Postgres error code of a unique constraint violation.
const uniqueViolation = "23505"

// The unique keys a create can meet, by the names Postgres gives them in migration 0026.
const (
	artifactSlugKey = "artifacts_kind_slug_key"
	folderSlugKey   = "folders_slug_key"
)

// isUniqueViolation reports a violation of the named unique constraint; any other unique
// violation (a primary key, say) stays an internal error.
func isUniqueViolation(err error, constraint string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == uniqueViolation && pg.ConstraintName == constraint
}

// isViolation reports a Postgres error of the given code (any constraint).
func isViolation(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}

func domainErr(code, format string, args ...any) error {
	return kernel.NewDomainError(code, fmt.Sprintf(format, args...))
}

// us is a time as Postgres stores it: UTC, microseconds.
func us(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func usPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := us(*t)
	return &v
}

// uuidText is a UUID in its canonical text form, any case: an id the uuid columns can take.
var uuidText = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// isUUID reports whether id can name a row of a uuid-keyed table; any other id names none, so a
// lookup by it finds nothing instead of failing the cast.
func isUUID(id string) bool { return uuidText.MatchString(id) }

// one turns a single-row scan into (nil, nil) when there is no row.
func one[T any](v T, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// appendEffects writes the events and the audit records on tx, never on another connection, then
// runs hook (a test's pause or failure; nil in production): a failure of any rolls the change back.
func appendEffects(ctx context.Context, tx pgx.Tx, eff kernel.Effects, hook func() error) error {
	if err := checkEventTypes(eff.Events); err != nil {
		return err
	}
	if err := outbox.Append(ctx, tx, eff.Events); err != nil {
		return err
	}
	if err := auditlog.Append(ctx, tx, eff.Audit); err != nil {
		return err
	}
	if hook != nil {
		return hook()
	}
	return nil
}

// accessJSON is the catalog's access shape: `{"kind":"all"}` or
// `{"kind":"groups","groups":[...],"users":[...]}`; users is written only when someone is named.
type accessJSON struct {
	Kind   string   `json:"kind"`
	Groups []string `json:"groups,omitempty"`
	Users  []string `json:"users,omitempty"`
}

func encodeAccess(a kernel.Access) ([]byte, error) {
	if a.Kind != kernel.AccessGroups {
		return json.Marshal(struct {
			Kind string `json:"kind"`
		}{string(a.Kind)})
	}
	groups := a.Groups
	if groups == nil {
		groups = []string{}
	}
	return json.Marshal(struct {
		Kind   string   `json:"kind"`
		Groups []string `json:"groups"`
		Users  []string `json:"users,omitempty"`
	}{string(a.Kind), groups, a.Users})
}

// decodeAccess reads a stored access without validating it (a stored row is trusted).
func decodeAccess(raw []byte) (kernel.Access, error) {
	var j accessJSON
	if err := json.Unmarshal(raw, &j); err != nil {
		return kernel.Access{}, errors.New("stored access is not valid")
	}
	switch kernel.AccessKind(j.Kind) {
	case kernel.AccessAll:
		return kernel.Access{Kind: kernel.AccessAll}, nil
	case kernel.AccessGroups:
		g := j.Groups
		if g == nil {
			g = []string{}
		}
		var users []string
		if len(j.Users) > 0 {
			users = j.Users
		}
		return kernel.Access{Kind: kernel.AccessGroups, Groups: g, Users: users}, nil
	default:
		return kernel.Access{}, fmt.Errorf("stored access has unknown kind %q", j.Kind)
	}
}

// policyJSON is a folder's own policy: `{"visibility":access,"publishers":access,"review":"none"}`,
// plus `"reviewers":access` only when review is "required".
type policyJSON struct {
	Visibility json.RawMessage `json:"visibility"`
	Publishers json.RawMessage `json:"publishers"`
	Review     string          `json:"review"`
	Reviewers  json.RawMessage `json:"reviewers,omitempty"`
}

// encodePolicy is the stored form of a folder's own policy; nil (no own policy) is SQL null.
func encodePolicy(p *domain.Policy) ([]byte, error) {
	if p == nil {
		return nil, nil
	}
	var j policyJSON
	var err error
	if j.Visibility, err = encodeAccess(p.Visibility); err != nil {
		return nil, err
	}
	if j.Publishers, err = encodeAccess(p.Publishers); err != nil {
		return nil, err
	}
	j.Review = string(p.Review)
	if p.Review == domain.ReviewRequired {
		if j.Reviewers, err = encodeAccess(p.Reviewers); err != nil {
			return nil, err
		}
	}
	return json.Marshal(j)
}

// decodePolicy reads a stored policy without validating it; SQL null and JSON null are nil.
func decodePolicy(raw []byte) (*domain.Policy, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var j policyJSON
	if err := json.Unmarshal(trimmed, &j); err != nil {
		return nil, errors.New("stored policy is not valid")
	}
	p := domain.Policy{Review: domain.ReviewMode(j.Review)}
	var err error
	if p.Visibility, err = decodeAccess(j.Visibility); err != nil {
		return nil, fmt.Errorf("policy visibility: %w", err)
	}
	if p.Publishers, err = decodeAccess(j.Publishers); err != nil {
		return nil, fmt.Errorf("policy publishers: %w", err)
	}
	switch p.Review {
	case domain.ReviewNone:
	case domain.ReviewRequired:
		if p.Reviewers, err = decodeAccess(j.Reviewers); err != nil {
			return nil, fmt.Errorf("policy reviewers: %w", err)
		}
	default:
		return nil, fmt.Errorf("stored policy has unknown review %q", j.Review)
	}
	return &p, nil
}
