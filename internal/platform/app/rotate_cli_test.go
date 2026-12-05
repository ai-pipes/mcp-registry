package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	idinfra "github.com/ai-pipes/mcp-registry/internal/modules/identity/infra"
)

// lookupFailingUsers finds the person by sub (ActAs) but fails the lookup by id (the suspension
// check).
type lookupFailingUsers struct{ idapp.UserRepository }

func (lookupFailingUsers) FindBySub(context.Context, string) (*domain.User, error) {
	return &domain.User{ID: "u1", OIDCSub: "bot", Role: domain.RoleMember}, nil
}

func (lookupFailingUsers) FindByID(context.Context, string) (*domain.User, error) {
	return nil, errors.New("lookup failed")
}

// rotationRecorder counts the rotations that reached the store.
type rotationRecorder struct {
	idapp.TokenRepository
	rotations int
}

func (r *rotationRecorder) Rotate(context.Context, idapp.RotateTokens, idapp.AuditFor[idapp.RotatedTokens]) (idapp.RotatedTokens, error) {
	r.rotations++
	return idapp.RotatedTokens{}, nil
}

// The suspension warning is decided before the rotation: when its lookup fails the command
// fails with nothing rotated, never after the old tokens were cut and the new one is lost.
func TestRotateTokenChecksTheSuspensionBeforeRotating(t *testing.T) {
	tokens := &rotationRecorder{}
	w := identityWiring{deps: idapp.Deps{
		Users: lookupFailingUsers{}, Tokens: tokens, Clock: kernel.SystemClock{}, TokenMaxDays: 90,
		Random: idinfra.NewCryptoRandom(), Hasher: idinfra.NewSHA256Hasher(),
	}}
	var stdout, stderr bytes.Buffer
	err := w.rotateToken(context.Background(), CLIIO{Stdout: &stdout, Stderr: &stderr}, []string{"bot", "--name", "ci"})
	if err == nil || !strings.Contains(err.Error(), "lookup failed") {
		t.Fatalf("error = %v", err)
	}
	if tokens.rotations != 0 || stdout.Len() != 0 {
		t.Fatalf("rotations %d, stdout %q", tokens.rotations, stdout.String())
	}
}

// insertRecorder counts the tokens that reached the store.
type insertRecorder struct {
	idapp.TokenRepository
	inserts int
}

func (r *insertRecorder) Insert(context.Context, idapp.NewToken, idapp.AuditFor[idapp.TokenRecord]) (*idapp.TokenRecord, error) {
	r.inserts++
	return &idapp.TokenRecord{}, nil
}

// create-token decides the suspension warning before it creates the token, as rotate-token does:
// when the lookup fails the command fails with no token stored, never a stored token nobody saw.
func TestCreateTokenChecksTheSuspensionBeforeCreating(t *testing.T) {
	tokens := &insertRecorder{}
	w := identityWiring{deps: idapp.Deps{
		Users: lookupFailingUsers{}, Tokens: tokens, Clock: kernel.SystemClock{}, TokenMaxDays: 90,
		Random: idinfra.NewCryptoRandom(), Hasher: idinfra.NewSHA256Hasher(),
	}}
	var stdout, stderr bytes.Buffer
	err := w.createToken(context.Background(), CLIIO{Stdout: &stdout, Stderr: &stderr}, []string{"bot", "--name", "ci"})
	if err == nil || !strings.Contains(err.Error(), "lookup failed") {
		t.Fatalf("error = %v", err)
	}
	if tokens.inserts != 0 || stdout.Len() != 0 {
		t.Fatalf("inserts %d, stdout %q", tokens.inserts, stdout.String())
	}
}
