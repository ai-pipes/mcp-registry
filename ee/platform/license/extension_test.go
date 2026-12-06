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
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// newLicence is the extension's state for key at now with used seats (or a counting error).
func newLicence(t *testing.T, key string, now time.Time, used int, countErr error) *licence {
	t.Helper()
	var k kernel.Secret
	if key != "" {
		k = kernel.NewSecret(key)
	}
	l := parsed(Config{Key: k}, testKeys(t))
	l.clock = kernel.FixedClock{T: now}
	l.seatsUsed = func(context.Context) (int, error) { return used, countErr }
	return l
}

func TestTheViewFollowsTheStatus(t *testing.T) {
	ctx := context.Background()
	v, err := newLicence(t, "", issued, 3, nil).view(ctx)
	if err != nil || v.Edition != "ee" || v.Status != StatusNone || v.SeatsUsed != 3 || v.Customer != nil || v.Seats != nil ||
		v.ExpiresAt != nil || v.Trial || v.Features == nil || len(v.Features) != 0 {
		t.Fatalf("none: %+v (%v)", v, err)
	}
	v, _ = newLicence(t, "mrl1.x.y", issued, 3, nil).view(ctx)
	if v.Status != StatusInvalid || v.Customer != nil || v.Seats != nil || v.ExpiresAt != nil {
		t.Fatalf("invalid: %+v", v)
	}
	p := validPayload()
	p.Trial = true
	v, _ = newLicence(t, sign(t, p), issued, 3, nil).view(ctx)
	if v.Status != StatusValid || *v.Customer != "Acme Corp" || *v.Seats != 25 || *v.ExpiresAt != "2027-12-01T00:00:00Z" ||
		!v.Trial || strings.Join(v.Features, ",") != "scim,audit-export" {
		t.Fatalf("valid: %+v", v)
	}
	// An expired key still shows its claims.
	v, _ = newLicence(t, sign(t, validPayload()), expires.Add(GracePeriod), 3, nil).view(ctx)
	if v.Status != StatusExpired || v.Customer == nil {
		t.Fatalf("expired: %+v", v)
	}
	if _, err := newLicence(t, "", issued, 0, errors.New("db down")).view(ctx); err == nil {
		t.Fatal("a counting error is lost")
	}
}

func TestTheRouteAnswersTheView(t *testing.T) {
	h := newLicence(t, sign(t, validPayload()), issued, 7, nil).handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/license", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	want := `{"edition":"ee","status":"valid","customer":"Acme Corp","seats":25,"seatsUsed":7,"expiresAt":"2027-12-01T00:00:00Z","graceEndsAt":"2027-12-15T00:00:00Z","trial":false,"features":["scim","audit-export"]}`
	if w.Body.String() != want {
		t.Fatalf("%s\nwant %s", w.Body.String(), want)
	}

	w = httptest.NewRecorder()
	newLicence(t, "", issued, 0, errors.New("db down")).handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/license", nil))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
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
	if want := "edition: ee\nstatus: valid\ncustomer: Acme Corp\nseats: 30/25\nexpires: 2027-12-01T00:00:00Z\nfeatures: scim, audit-export\n"; out.String() != want {
		t.Fatalf("%q\nwant %q", out.String(), want)
	}
	p := validPayload()
	p.Features = nil
	if err := run(newLicence(t, sign(t, p), issued, 1, nil)); err != nil || !strings.Contains(out.String(), "features: -\n") {
		t.Fatalf("no features: %q (%v)", out.String(), err)
	}
	if err := run(newLicence(t, "", issued, 2, nil)); err != nil ||
		out.String() != "edition: ee\nstatus: none\ncustomer: -\nseats: 2/-\nexpires: -\nfeatures: -\nreason: not_set\n" {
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
			"valid, seats exceeded", newLicence(t, sign(t, validPayload()), issued, 26, nil),
			[]string{"30 licence valid customer=Acme Corp expiresAt=2027-12-01T00:00:00Z", "40 licence seats exceeded seats=25 seatsUsed=26"},
		},
		{
			"grace", newLicence(t, sign(t, validPayload()), expires.Add(time.Hour), 3, nil),
			[]string{"40 licence grace: renew the licence before the grace ends customer=Acme Corp expiresAt=2027-12-01T00:00:00Z graceEndsAt=2027-12-15T00:00:00Z reason=in_grace"},
		},
		{
			"expired", newLicence(t, sign(t, validPayload()), expires.Add(GracePeriod), 99, nil),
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
		{
			"valid, seats not counted", newLicence(t, sign(t, validPayload()), issued, 0, errors.New("db down")),
			[]string{"30 licence valid customer=Acme Corp expiresAt=2027-12-01T00:00:00Z", "50 licence seats not counted"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			c.l.logStart(context.Background(), logging.New("info", &buf))
			got := records(t, buf.String())
			if len(got) != len(c.want) {
				t.Fatalf("%d records, want %d: %s", len(got), len(c.want), buf.String())
			}
			for i, r := range got {
				var b strings.Builder
				b.WriteString(jsonText(r["level"]) + " " + r["msg"].(string))
				for _, k := range []string{"customer", "expiresAt", "graceEndsAt", "reason", "seats", "seatsUsed"} {
					if v, ok := r[k]; ok {
						b.WriteString(" " + k + "=" + jsonText(v))
					}
				}
				if b.String() != c.want[i] {
					t.Errorf("record %d: %q\nwant      %q", i, b.String(), c.want[i])
				}
			}
			if strings.Contains(buf.String(), "db down") {
				t.Error("the error text was logged")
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
