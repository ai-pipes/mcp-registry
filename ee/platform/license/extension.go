// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// Config is the licence's configuration: the key from LICENSE_KEY or LICENSE_KEY_FILE (unset when
// neither is set). It prints, logs and encodes as "[Redacted]" however it is held.
type Config struct{ Key kernel.Secret }

// View is `GET /api/license` (contract LicenseView of @mcp/contracts). The key's claims are null
// while no key verifies (none, invalid); an expired key still shows them.
type View struct {
	Edition   string  `json:"edition"`
	Status    Status  `json:"status"`
	Customer  *string `json:"customer"`
	Seats     *int    `json:"seats"`
	SeatsUsed int     `json:"seatsUsed"`
	ExpiresAt *string `json:"expiresAt"`
	// GraceEndsAt is when the licence stops counting (the claims' GraceEndsAt: expiresAt for a trial).
	GraceEndsAt *string  `json:"graceEndsAt"`
	Trial       bool     `json:"trial"`
	Features    []string `json:"features"`
}

// The records FirstStart writes (one, plus one when the seats are exceeded or not counted). Never
// the key: only the status, the reason and the claims of a key that verified.
const (
	msgValid          = "licence valid"
	msgGrace          = "licence grace: renew the licence before the grace ends"
	msgSeatsExceeded  = "licence seats exceeded"
	msgSeatsUncounted = "licence seats not counted"
)

// licence is the extension's state: the key parsed once at start, judged at each use.
type licence struct {
	claims    Claims
	err       error
	set       bool
	clock     kernel.Clock
	seatsUsed func(context.Context) (int, error)
}

// parsed reads the configured key against keys; the clock and the seat count are the caller's.
func parsed(cfg Config, keys map[string]ed25519.PublicKey) *licence {
	return fromLicense(Load(cfg, keys))
}

func fromLicense(v *License) *licence {
	return &licence{claims: v.claims, err: v.err, set: v.set}
}

// Extension is the enterprise edition's licence module: `GET /api/license` (admins), the command
// `license` and one start-up record. A missing or refused key never stops the server: it runs as
// the core edition (in 2.5.0 the edition has no paid feature to switch off). Seats are enabled
// people who signed in (identity's CountEnabledPeople); more than the licence grants only warns.
func Extension(cfg Config, keys map[string]ed25519.PublicKey) app.Extension {
	return Load(cfg, keys).Extension()
}

// Extension is the licence module over this value (see the package-level Extension).
func (v *License) Extension() app.Extension {
	l := fromLicense(v)
	return func(rt app.Runtime, core app.Core) app.Module {
		bound := *l
		bound.clock = rt.Clock
		bound.seatsUsed = core.Identity.CountEnabledPeople
		logger := rt.Logger
		return app.Module{
			Routes: []httpx.Route{{Method: http.MethodGet, Path: "/api/license", Handler: bound.handler()}},
			Prefixes: []httpx.Prefix{{Path: "/api/license", Middleware: []httpx.Middleware{
				core.Identity.RequireSession(), identity.RequireAdmin(),
			}}},
			FirstStart: func(ctx context.Context) { bound.logStart(ctx, logger) },
			Commands: []app.CLICommand{{Name: "license", Usage: `  license
      Print the enterprise licence: its status (none, invalid, valid, grace, expired), customer,
      seats in use of those granted, expiry and features. Exit 0 whatever the status.
`, Guard: app.GuardNone, Run: bound.command}},
		}
	}
}

func (l *licence) status() Status { return Judge(l.claims, l.err, l.set, l.clock.Now()) }

// verified reports whether the key parsed and verified, so its claims may be shown.
func (l *licence) verified() bool { return l.set && l.err == nil }

func (l *licence) view(ctx context.Context) (View, error) {
	used, err := l.seatsUsed(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Edition: "ee", Status: l.status(), SeatsUsed: used, Features: []string{}}
	if l.verified() {
		customer, seats, exp := l.claims.Customer, l.claims.Seats, l.claims.ExpiresAt.Format(time.RFC3339)
		graceEnd := l.claims.GraceEndsAt().Format(time.RFC3339)
		v.Customer, v.Seats, v.ExpiresAt, v.GraceEndsAt, v.Trial = &customer, &seats, &exp, &graceEnd, l.claims.Trial
		v.Features = append(v.Features, l.claims.Features...)
	}
	return v, nil
}

func (l *licence) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := l.view(r.Context())
		if err != nil {
			httpx.WriteDomainError(w, r, err)
			return
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(v)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
	})
}

// command is `license`: one line per fact, `-` for what no verified key says, and the reason when
// the licence is not valid. Exit 0 whatever the status.
func (l *licence) command(ctx context.Context, cio app.CLIIO, args []string) error {
	if len(args) > 0 {
		return app.UsageError("license takes no arguments")
	}
	v, err := l.view(ctx)
	if err != nil {
		return err
	}
	orDash := func(p *string) string {
		if p == nil {
			return "-"
		}
		return *p
	}
	seats, features := "-", "-"
	if v.Seats != nil {
		seats = fmt.Sprint(*v.Seats)
	}
	if len(v.Features) > 0 {
		features = strings.Join(v.Features, ", ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "edition: %s\nstatus: %s\ncustomer: %s\nseats: %d/%s\nexpires: %s\nfeatures: %s\n",
		v.Edition, v.Status, orDash(v.Customer), v.SeatsUsed, seats, orDash(v.ExpiresAt), features)
	if r := Reason(v.Status, l.err); r != "" {
		fmt.Fprintf(&b, "reason: %s\n", r)
	}
	_, err = io.WriteString(cio.Stdout, b.String())
	return err
}

// logStart writes the start-up record: info `licence valid` with the customer and expiry; warn in
// the grace (the licence still counts) with the end of the grace; otherwise warn
// `licence <status>: running as the core edition` with the reason. While the licence counts, more
// enabled people who signed in than seats is one more warn; a failed count is an error record without its text.
func (l *licence) logStart(ctx context.Context, logger *slog.Logger) {
	s := l.status()
	exp := l.claims.ExpiresAt.Format(time.RFC3339)
	switch s {
	case StatusValid:
		logger.InfoContext(ctx, msgValid, "customer", l.claims.Customer, "expiresAt", exp)
	case StatusGrace:
		logger.WarnContext(ctx, msgGrace, "customer", l.claims.Customer, "expiresAt", exp,
			"graceEndsAt", l.claims.GraceEndsAt().Format(time.RFC3339), "reason", Reason(s, l.err))
	default:
		logger.WarnContext(ctx, "licence "+string(s)+": running as the core edition", "reason", Reason(s, l.err))
	}
	if !s.Counts() {
		return
	}
	used, err := l.seatsUsed(ctx)
	switch {
	case err != nil:
		logger.ErrorContext(ctx, msgSeatsUncounted, logging.ErrAttr(err))
	case used > l.claims.Seats:
		logger.WarnContext(ctx, msgSeatsExceeded, "seats", l.claims.Seats, "seatsUsed", used)
	}
}
