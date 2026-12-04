package domain

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const pendingConnectTTL = 10 * time.Minute

// PendingConnect is a started OAuth connect: one-time, short-lived, bound to the account whose
// connection it makes (UserID), to whoever started it (StartedBy: the account itself, or an admin
// connecting a service account) and to the server configuration it started with. State and the
// code verifier are secrets (kernel.Secret): printing a PendingConnect shows neither, however it
// is held.
type PendingConnect struct {
	state        kernel.Secret
	userID       string
	server       string
	codeVerifier kernel.Secret
	issuedFor    string
	expiresAt    time.Time
	// startedBy is the admin who started the attempt for the account userID; "" when the account
	// started it itself (a NULL connections.pending.started_by).
	startedBy string
}

// PendingSnapshot is the stored form of a PendingConnect, for rehydration.
type PendingSnapshot struct {
	State        kernel.Secret
	UserID       string
	Server       string
	CodeVerifier kernel.Secret
	IssuedFor    string
	ExpiresAt    time.Time
	// StartedBy is the admin who started it for UserID; "" (NULL) when UserID started it.
	StartedBy string
}

// NewPendingConnect starts an attempt at now; it expires ten minutes later. issuedFor is the
// ServerFingerprint when it started. startedBy is who started it: "" or userID itself for an
// account connecting itself, an admin's id for an admin connecting a service account (userID).
func NewPendingConnect(state kernel.Secret, userID, server string, codeVerifier kernel.Secret, issuedFor string, now time.Time, startedBy string) PendingConnect {
	return PendingConnect{
		state: state, userID: userID, server: server, codeVerifier: codeVerifier,
		issuedFor: issuedFor, expiresAt: PendingConnectExpiry(now), startedBy: starter(userID, startedBy),
	}
}

// RestorePendingConnect rebuilds a stored attempt without validation.
func RestorePendingConnect(s PendingSnapshot) PendingConnect {
	return PendingConnect{
		state: s.State, userID: s.UserID, server: s.Server, codeVerifier: s.CodeVerifier,
		issuedFor: s.IssuedFor, expiresAt: s.ExpiresAt, startedBy: starter(s.UserID, s.StartedBy),
	}
}

// starter is the stored form of who started an attempt: "" when the owner did.
func starter(userID, startedBy string) string {
	if startedBy == userID {
		return ""
	}
	return startedBy
}

// PendingConnectExpiry is when an attempt started at now stops being valid.
func PendingConnectExpiry(now time.Time) time.Time { return now.Add(pendingConnectTTL) }

// IsPendingConnectExpired reports whether an attempt expiring at expiresAt is over at now: at
// exactly expiresAt it is.
func IsPendingConnectExpired(expiresAt, now time.Time) bool { return !now.Before(expiresAt) }

// State is the one-time state parameter.
func (p PendingConnect) State() kernel.Secret { return p.state }

// UserID is the account the attempt connects: the connection is written for it.
func (p PendingConnect) UserID() string { return p.userID }

// StartedBy is who started the attempt and alone may complete it: the admin who connects a service
// account, else the account itself (UserID; a NULL started_by reads as the owner).
func (p PendingConnect) StartedBy() string {
	if p.startedBy == "" {
		return p.userID
	}
	return p.startedBy
}

// OnBehalf reports whether an admin started the attempt for another account (a service account).
func (p PendingConnect) OnBehalf() bool { return p.StartedBy() != p.userID }

// Server is the slug of the server being connected.
func (p PendingConnect) Server() string { return p.server }

// CodeVerifier is the PKCE verifier.
func (p PendingConnect) CodeVerifier() kernel.Secret { return p.codeVerifier }

// IssuedFor is the ServerFingerprint the attempt started with.
func (p PendingConnect) IssuedFor() string { return p.issuedFor }

// ExpiresAt is when the attempt stops being valid.
func (p PendingConnect) ExpiresAt() time.Time { return p.expiresAt }

// CanComplete reports whether callerID may finish the attempt at now: the starter (StartedBy),
// before expiry. For an admin's attempt for a service account that is the admin, not the account.
func (p PendingConnect) CanComplete(callerID string, now time.Time) bool {
	return p.StartedBy() == callerID && !IsPendingConnectExpired(p.expiresAt, now)
}

// StartedWithConfig reports whether config (a ServerFingerprint) is still the one the attempt
// started with: when an admin changed the provider meanwhile, the code is not sent to the new one.
func (p PendingConnect) StartedWithConfig(config string) bool { return p.issuedFor == config }

func (p PendingConnect) safe() string {
	return fmt.Sprintf("PendingConnect{server:%s expiresAt:%s}", p.server, p.expiresAt.Format(time.RFC3339))
}

// Format prints the server and expiry only, for every verb, for the value and a pointer.
func (p PendingConnect) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, p.safe()) }

// LogValue is the slog form: server and expiry only.
func (p PendingConnect) LogValue() slog.Value { return slog.StringValue(p.safe()) }

// MarshalJSON writes server and expiry only.
func (p PendingConnect) MarshalJSON() ([]byte, error) { return json.Marshal(p.safe()) }

// MarshalText writes server and expiry only.
func (p PendingConnect) MarshalText() ([]byte, error) { return []byte(p.safe()), nil }

func (s PendingSnapshot) safe() string {
	return fmt.Sprintf("PendingSnapshot{server:%s expiresAt:%s}", s.Server, s.ExpiresAt.Format(time.RFC3339))
}

// Format prints the server and expiry only: State and CodeVerifier are secrets.
func (s PendingSnapshot) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, s.safe()) }

// LogValue is the slog form: server and expiry only.
func (s PendingSnapshot) LogValue() slog.Value { return slog.StringValue(s.safe()) }

// MarshalJSON writes server and expiry only.
func (s PendingSnapshot) MarshalJSON() ([]byte, error) { return json.Marshal(s.safe()) }

// MarshalText writes server and expiry only.
func (s PendingSnapshot) MarshalText() ([]byte, error) { return []byte(s.safe()), nil }
