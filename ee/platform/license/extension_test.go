// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// newLicence is the extension's state for key at now with that many people (or a counting error).
func newLicence(t *testing.T, key string, now time.Time, people int, countErr error) *licence {
	t.Helper()
	var k kernel.Secret
	if key != "" {
		k = kernel.NewSecret(key)
	}
	l := parsed(Config{Key: k}, testKeys(t))
	l.clock = kernel.FixedClock{T: now}
	l.people = func(context.Context) (int, error) { return people, countErr }
	return l
}

func TestTheViewFollowsTheStatus(t *testing.T) {
	v := newLicence(t, "", issued, 3, nil).view()
	if v.Edition != "ee" || v.Status != StatusNone || v.Customer != nil || v.ExpiresAt != nil || v.ExpiresSoon ||
		v.Trial || v.Features == nil || len(v.Features) != 0 {
		t.Fatalf("none: %+v", v)
	}
	v = newLicence(t, "mrl1.x.y", issued, 3, nil).view()
	if v.Status != StatusInvalid || v.Customer != nil || v.ExpiresAt != nil || v.ExpiresSoon {
		t.Fatalf("invalid: %+v", v)
	}
	p := validPayload()
	p.Trial = true
	v = newLicence(t, sign(t, p), issued, 3, nil).view()
	if v.Status != StatusValid || *v.Customer != "Acme Corp" || *v.ExpiresAt != "2027-12-01T00:00:00Z" || v.ExpiresSoon ||
		!v.Trial || strings.Join(v.Features, ",") != "scim,audit-export" {
		t.Fatalf("valid: %+v", v)
	}
	if v = newLicence(t, sign(t, p), expires.Add(-time.Hour), 3, nil).view(); v.Status != StatusValid || !v.ExpiresSoon {
		t.Fatalf("soon: %+v", v)
	}
	// An expired key still shows its claims.
	v = newLicence(t, sign(t, validPayload()), expires.Add(GracePeriod), 3, nil).view()
	if v.Status != StatusExpired || v.Customer == nil || v.ExpiresSoon {
		t.Fatalf("expired: %+v", v)
	}
}

// The route never says how many people use the gateway.
func TestTheRouteAnswersTheView(t *testing.T) {
	h := newLicence(t, sign(t, validPayload()), issued, 7, nil).handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/license", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	want := `{"edition":"ee","status":"valid","customer":"Acme Corp","expiresAt":"2027-12-01T00:00:00Z","expiresSoon":false,"graceEndsAt":"2027-12-15T00:00:00Z","trial":false,"features":["scim","audit-export"]}`
	if w.Body.String() != want {
		t.Fatalf("%s\nwant %s", w.Body.String(), want)
	}
}

func TestTheCommandPrintsOneLinePerFact(t *testing.T) {
	var out bytes.Buffer
	run := func(l *licence, args ...string) error {
		out.Reset()
		return l.command(context.Background(), app.CLIIO{Stdout: &out}, args)
	}
	if err := run(newLicence(t, sign(t, validPayload()), issued, 30, nil)); err != nil {
		t.Fatal(err)
	}
	if want := "edition: ee\nstatus: valid\ncustomer: Acme Corp\nexpires: 2027-12-01T00:00:00Z\nfeatures: scim, audit-export\npeople: 30\n"; out.String() != want {
		t.Fatalf("%q\nwant %q", out.String(), want)
	}
	p := validPayload()
	p.Features = nil
	if err := run(newLicence(t, sign(t, p), issued, 1, nil)); err != nil || !strings.Contains(out.String(), "features: -\n") {
		t.Fatalf("no features: %q (%v)", out.String(), err)
	}
	if err := run(newLicence(t, "", issued, 2, nil)); err != nil ||
		out.String() != "edition: ee\nstatus: none\ncustomer: -\nexpires: -\nfeatures: -\npeople: 2\nreason: not_set\n" {
		t.Fatalf("none: %q (%v)", out.String(), err)
	}
	if err := run(newLicence(t, "", issued, 2, nil), "x"); err == nil || !strings.Contains(err.Error(), "license takes no arguments") {
		t.Fatalf("an argument: %v", err)
	}
	if err := run(newLicence(t, "", issued, 0, errors.New("db down"))); err == nil {
		t.Fatal("a counting error is lost")
	}
}

// records parses the JSON log lines.
func records(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestFirstStartRecords(t *testing.T) {
	trial := validPayload()
	trial.Trial = true
	cases := []struct {
		name string
		l    *licence
		want []string // "level msg key=value ..." per record
	}{
		{
			"valid", newLicence(t, sign(t, validPayload()), issued, 3, nil),
			[]string{"30 licence valid customer=Acme Corp expiresAt=2027-12-01T00:00:00Z"},
		},
		{
			"valid, ends soon", newLicence(t, sign(t, validPayload()), expires.Add(-time.Hour), 3, nil),
			[]string{"40 licence expires soon: renew it customer=Acme Corp expiresAt=2027-12-01T00:00:00Z"},
		},
		{
			"grace", newLicence(t, sign(t, validPayload()), expires.Add(time.Hour), 3, nil),
			[]string{"40 licence grace: renew the licence before the grace ends customer=Acme Corp expiresAt=2027-12-01T00:00:00Z graceEndsAt=2027-12-15T00:00:00Z reason=in_grace"},
		},
		{
			"paid, expired", newLicence(t, sign(t, validPayload()), expires.Add(GracePeriod), 99, nil),
			[]string{"40 " + msgPaidExpired + " customer=Acme Corp expiresAt=2027-12-01T00:00:00Z reason=expired"},
		},
		{
			"trial, expired", newLicence(t, sign(t, trial), expires, 99, nil),
			[]string{"40 licence expired: running as the core edition reason=expired"},
		},
		{
			"none", newLicence(t, "", issued, 99, nil),
			[]string{"40 licence none: running as the core edition reason=not_set"},
		},
		{
			"invalid", newLicence(t, "mrl1.a.b", issued, 99, nil),
			[]string{"40 licence invalid: running as the core edition reason=malformed"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			c.l.logStatus(logging.New("info", &buf))
			got := records(t, buf.String())
			if len(got) != len(c.want) {
				t.Fatalf("%d records, want %d: %s", len(got), len(c.want), buf.String())
			}
			for i, r := range got {
				var b strings.Builder
				b.WriteString(jsonText(r["level"]) + " " + r["msg"].(string))
				for _, k := range []string{"customer", "expiresAt", "graceEndsAt", "reason"} {
					if v, ok := r[k]; ok {
						b.WriteString(" " + k + "=" + jsonText(v))
					}
				}
				if b.String() != c.want[i] {
					t.Errorf("record %d: %q\nwant      %q", i, b.String(), c.want[i])
				}
			}
		})
	}
}

func jsonText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// The reminder: a record a day while there is something to renew, none right after the first
// start's own record, none for a licence that is fine or for no licence.
func TestTheReminderLogsOnceADay(t *testing.T) {
	trial := validPayload()
	trial.Trial = true
	clock := &movedClock{t: expires.Add(-31 * 24 * time.Hour)}
	build := func(key string) (app.Module, *bytes.Buffer) {
		var logs bytes.Buffer
		m := Extension(Config{Key: kernel.NewSecret(key)}, testKeys(t))(
			app.Runtime{Clock: clock, Logger: logging.New("info", &logs)}, app.Core{Identity: &identity.Service{}})
		return m, &logs
	}
	m, logs := build(sign(t, validPayload()))
	if len(m.Jobs) != 1 || m.Jobs[0].Name != jobReminder || m.Jobs[0].Every != 24*time.Hour {
		t.Fatalf("jobs %+v", m.Jobs)
	}
	m.FirstStart(context.Background())
	step := func(name string, at time.Time, want ...string) {
		t.Helper()
		logs.Reset()
		clock.t = at
		if err := m.Jobs[0].Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range records(t, logs.String()) {
			got = append(got, r["msg"].(string))
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	step("at the start", clock.t)
	step("nothing to renew yet", expires.Add(-30*24*time.Hour-time.Hour))
	step("30 days left", expires.Add(-29*24*time.Hour), msgSoon)
	step("a lead change an hour later", expires.Add(-29*24*time.Hour+time.Hour))
	step("the next day", expires.Add(-28*24*time.Hour), msgSoon)
	step("grace", expires.Add(time.Hour), msgGrace)
	step("lapsed", expires.Add(GracePeriod), msgPaidExpired)

	m, logs = build(sign(t, trial))
	step("an ended trial", expires.Add(time.Hour))
	if m, _ := build("mrl1.x.y"); len(m.Jobs) != 0 {
		t.Errorf("an invalid key: %+v", m.Jobs)
	}
}

type movedClock struct{ t time.Time }

func (c *movedClock) Now() time.Time { return c.t }
