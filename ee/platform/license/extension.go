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
	"sync/atomic"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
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
	ExpiresAt *string `json:"expiresAt"`
	// ExpiresSoon says a valid licence has reached its renewal notice.
	ExpiresSoon bool `json:"expiresSoon"`
	// GraceEndsAt is when the licence stops counting (the claims' GraceEndsAt: expiresAt for a trial).
	GraceEndsAt *string  `json:"graceEndsAt"`
	Trial       bool     `json:"trial"`
	Features    []string `json:"features"`
}

// The licence's records: one at the first start and, while there is something to renew, one a day.
// Never the key: only the status, the reason and the claims of a key that verified.
const (
	msgValid       = "licence valid"
	msgSoon        = "licence expires soon: renew it"
	msgGrace       = "licence grace: renew the licence before the grace ends"
	msgPaidExpired = "licence expired: renew it; audit records are kept but no longer sent, the other licensed features keep working"
)

// The reminder job. Its at-start run follows the first start's record, so it logs only when the
// last record is about a day old.
const (
	jobReminder   = "licence-reminder"
	reminderEvery = 24 * time.Hour
	reminderGap   = 23 * time.Hour
)

// licence is the extension's state: the key parsed once at start, judged at each use.
type licence struct {
	claims Claims
	err    error
	set    bool
	clock  kernel.Clock
	// people counts the enabled people who signed in: only the command shows it, nothing limits it.
	people func(context.Context) (int, error)
}

// parsed reads the configured key against keys; the clock and the people's count are the caller's.
func parsed(cfg Config, keys map[string]ed25519.PublicKey) *licence {
	return fromLicense(Load(cfg, keys))
}

func fromLicense(v *License) *licence {
	return &licence{claims: v.claims, err: v.err, set: v.set}
}

// Extension is the enterprise edition's licence module: `GET /api/license` (admins), the command
// `license`, one start-up record and the daily reminder to renew. A missing or refused key never
// stops the server: it runs as the core edition.
func Extension(cfg Config, keys map[string]ed25519.PublicKey) app.Extension {
	return Load(cfg, keys).Extension()
}

// Extension is the licence module over this value (see the package-level Extension).
func (v *License) Extension() app.Extension {
	l := fromLicense(v)
	return func(rt app.Runtime, core app.Core) app.Module {
		bound := *l
		bound.clock = rt.Clock
		bound.people = core.Identity.CountEnabledPeople
		logger := rt.Logger
		var logged atomic.Int64 // when the last record was written, in Unix seconds
		var jobs []scheduler.Job
		if bound.verified() {
			jobs = []scheduler.Job{{Name: jobReminder, Every: reminderEvery, Run: func(context.Context) error {
				now := bound.clock.Now()
				if bound.needsRenewal() && now.Sub(time.Unix(logged.Load(), 0)) >= reminderGap {
					bound.logStatus(logger)
					logged.Store(now.Unix())
				}
				return nil
			}}}
		}
		return app.Module{
			Jobs:   jobs,
			Routes: []httpx.Route{{Method: http.MethodGet, Path: "/api/license", Handler: bound.handler()}},
			Prefixes: []httpx.Prefix{{Path: "/api/license", Middleware: []httpx.Middleware{
				core.Identity.RequireSession(), identity.RequireAdmin(),
			}}},
			FirstStart: func(context.Context) {
				bound.logStatus(logger)
				logged.Store(bound.clock.Now().Unix())
			},
			Commands: []app.CLICommand{{Name: "license", Usage: `  license
      Print the enterprise licence: its status (none, invalid, valid, grace, expired), customer,
      expiry, features and the number of people who use the gateway. Exit 0 whatever the status.
`, Guard: app.GuardNone, Run: bound.command}},
		}
	}
}

func (l *licence) status() Status { return Judge(l.claims, l.err, l.set, l.clock.Now()) }

// verified reports whether the key parsed and verified, so its claims may be shown.
func (l *licence) verified() bool { return l.set && l.err == nil }

// needsRenewal reports whether administrators should be reminded: a licence that ends soon, is in
// its grace, or is a paid one that lapsed.
func (l *licence) needsRenewal() bool {
	switch l.status() {
	case StatusValid:
		return ExpiresSoon(l.claims, l.clock.Now())
	case StatusGrace:
		return true
	case StatusExpired:
		return !l.claims.Trial
	case StatusNone, StatusInvalid:
	}
	return false
}

func (l *licence) view() View {
	v := View{Edition: "ee", Status: l.status(), Features: []string{}}
	if l.verified() {
		customer, exp := l.claims.Customer, l.claims.ExpiresAt.Format(time.RFC3339)
		graceEnd := l.claims.GraceEndsAt().Format(time.RFC3339)
		v.Customer, v.ExpiresAt, v.GraceEndsAt, v.Trial = &customer, &exp, &graceEnd, l.claims.Trial
		v.ExpiresSoon = ExpiresSoon(l.claims, l.clock.Now())
		v.Features = append(v.Features, l.claims.Features...)
	}
	return v
}

func (l *licence) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(l.view())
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
	people, err := l.people(ctx)
	if err != nil {
		return err
	}
	v := l.view()
	orDash := func(p *string) string {
		if p == nil {
			return "-"
		}
		return *p
	}
	features := "-"
	if len(v.Features) > 0 {
		features = strings.Join(v.Features, ", ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "edition: %s\nstatus: %s\ncustomer: %s\nexpires: %s\nfeatures: %s\npeople: %d\n",
		v.Edition, v.Status, orDash(v.Customer), orDash(v.ExpiresAt), features, people)
	if r := Reason(v.Status, l.err); r != "" {
		fmt.Fprintf(&b, "reason: %s\n", r)
	}
	_, err = io.WriteString(cio.Stdout, b.String())
	return err
}

// logStatus writes the one record of the licence's status: info `licence valid`; warn when it ends
// soon, in the grace, and after a paid licence lapsed (some features go on); otherwise warn
// `licence <status>: running as the core edition` with the reason.
func (l *licence) logStatus(logger *slog.Logger) {
	s := l.status()
	named := []any{"customer", l.claims.Customer, "expiresAt", l.claims.ExpiresAt.Format(time.RFC3339)}
	switch {
	case s == StatusValid && l.needsRenewal():
		logger.Warn(msgSoon, named...)
	case s == StatusValid:
		logger.Info(msgValid, named...)
	case s == StatusGrace:
		logger.Warn(msgGrace, append(named, "graceEndsAt", l.claims.GraceEndsAt().Format(time.RFC3339), "reason", Reason(s, l.err))...)
	case l.needsRenewal():
		logger.Warn(msgPaidExpired, append(named, "reason", Reason(s, l.err))...)
	default:
		logger.Warn("licence "+string(s)+": running as the core edition", "reason", Reason(s, l.err))
	}
}
