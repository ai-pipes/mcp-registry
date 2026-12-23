// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

// The conformance suite of the code runner image: the protocol of the design (section 8) seen from
// outside, over raw HTTP through the relay, with no client in between, so that statuses, texts and
// headers are what is asserted. The image under test is what TestMain built (see
// CODE_RUNNER_INT_DOCKERFILE); the suite is the contract any implementation of the runner meets.
//
//	conformance_int_test.go         the harness and the http group
//	conformance_engine_int_test.go  the engine and numbers groups
//	conformance_ops_int_test.go     metrics and drain, each on a runner of its own

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/platform/license/licensetest"
)

const (
	// confWorkers is a conformance runner's workers: two, as the load header and /readyz of the
	// suite read; its limits are the README's rule for them.
	confWorkers = 2
	startLimit  = 8 << 20
	resumeLimit = 7 << 20
)

// conformance is one runner of the suite and what talks to it.
type conformance struct {
	f   *fixture
	r   runnerContainer
	key string // a good licence key
}

// answer is a response, read whole.
type answer struct {
	status int
	body   string
	header http.Header
}

// reqOpt changes a request before it is sent.
type reqOpt func(*http.Request)

// token sends this Authorization header; noToken sends none; licence and noLicence do the same for
// the licence header.
func token(v string) reqOpt { return func(r *http.Request) { r.Header.Set("Authorization", v) } }
func noToken() reqOpt       { return func(r *http.Request) { r.Header.Del("Authorization") } }
func licence(v string) reqOpt {
	return func(r *http.Request) { r.Header.Set(licenceHeader, v) }
}
func noLicence() reqOpt { return func(r *http.Request) { r.Header.Del(licenceHeader) } }

func newConformance(t *testing.T, what string) *conformance {
	t.Helper()
	f := newFixture(t, what)
	return &conformance{f: f, r: f.runner(t, what, "code-runner", confWorkers, sized(confWorkers)), key: licenceKey(t)}
}

// send sends a request to the runner with a good token and licence, unless opts say otherwise.
func (c *conformance) send(t *testing.T, method, path string, body []byte, opts ...reqOpt) answer {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+net.JoinHostPort(c.r.ip, "8080")+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+intToken)
	req.Header.Set(licenceHeader, c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	resp, err := c.f.http.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: reading the answer: %v", method, path, err)
	}
	return answer{status: resp.StatusCode, body: string(b), header: resp.Header}
}

// wantError fails the test unless the answer is this status with exactly the body {"error":text},
// and the load header.
func (a answer) wantError(t *testing.T, status int, text string) {
	t.Helper()
	var enc bytes.Buffer
	e := json.NewEncoder(&enc)
	e.SetEscapeHTML(false) // the runner's texts are not escaped: "<", ">" and "&" stay as they are
	_ = e.Encode(map[string]string{"error": text})
	want := strings.TrimSuffix(enc.String(), "\n")
	if a.status != status || a.body != want {
		t.Fatalf("answer = %d %q, want %d %s", a.status, a.body, status, want)
	}
	if a.header.Get(loadHeader) == "" {
		t.Fatalf("no %s header", loadHeader)
	}
}

// step decodes the answer as a Step of status 200.
func (a answer) step(t *testing.T) Step {
	t.Helper()
	if a.status != http.StatusOK {
		t.Fatalf("answer = %d %q, want 200", a.status, a.body)
	}
	var s Step
	if err := json.Unmarshal([]byte(a.body), &s); err != nil {
		t.Fatalf("answer %q is not a step: %v", a.body, err)
	}
	return s
}

// startBody is the JSON of a start message.
func startBody(t *testing.T, m StartRun) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// scriptRun is what a test says about a start; the zero value is a run with default limits and no
// functions.
type scriptRun struct {
	script    string
	stubs     string
	functions []string
	limits    *Limits
}

func (s scriptRun) message() StartRun {
	l := DefaultLimits
	if s.limits != nil {
		l = *s.limits
	}
	return startMessage(s.script, s.stubs, s.functions, l)
}

// start posts the run and returns it with the answer. A run that is not over is cancelled when
// the test ends.
func (c *conformance) start(t *testing.T, s scriptRun, opts ...reqOpt) (StartRun, answer) {
	t.Helper()
	m := s.message()
	a := c.send(t, http.MethodPost, "/v1/runs", startBody(t, m), opts...)
	if a.status == http.StatusOK {
		t.Cleanup(func() { c.forget(m.RunID) })
	}
	return m, a
}

// forget deletes a run, whether or not the runner is still there.
func (c *conformance) forget(id string) {
	req, err := http.NewRequest(http.MethodDelete, "http://"+net.JoinHostPort(c.r.ip, "8080")+"/v1/runs/"+id, nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+intToken)
	if resp, err := c.f.http.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// pause starts a run that stops at its first call and returns its id.
func (c *conformance) pause(t *testing.T) string {
	t.Helper()
	m, a := c.start(t, scriptRun{script: pauseScript, stubs: pauseStubs, functions: []string{"f"}})
	if s := a.step(t); s.Type != "call" {
		t.Fatalf("first step %+v, want a call", s)
	}
	return m.RunID
}

// resume posts a resume with the raw JSON of the value.
func (c *conformance) resume(t *testing.T, id string, seq int, value string) answer {
	t.Helper()
	body := fmt.Sprintf(`{"seq":%d,"outcome":{"ok":true,"value":%s}}`, seq, value)
	return c.send(t, http.MethodPost, "/v1/runs/"+id+"/resume", []byte(body))
}

// cancelAll deletes the runs and waits until the runner holds none.
func (c *conformance) cancelAll(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if a := c.send(t, http.MethodDelete, "/v1/runs/"+id, nil); a.status != http.StatusNoContent {
			t.Fatalf("DELETE %s = %d", id, a.status)
		}
	}
	c.awaitIdle(t)
}

// awaitIdle waits until the runner's busy workers are 0.
func (c *conformance) awaitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for c.f.busy(t, c.r) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the runner did not become idle")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// rawConn is a connection that sends a request by hand: its headers and only as much of its body
// as a test wants.
type rawConn struct {
	conn net.Conn
	br   *bufio.Reader
}

// stalled sends a POST that declares a body of declared bytes and sends sent of them.
func (c *conformance) stalled(t *testing.T, path string, declared, sent int) *rawConn {
	t.Helper()
	conn, err := c.f.dial(t.Context(), "tcp", net.JoinHostPort(c.r.ip, "8080"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: runner\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s",
		path, intToken, declared, strings.Repeat(" ", sent))
	if err != nil {
		t.Fatal(err)
	}
	return &rawConn{conn: conn, br: bufio.NewReader(conn)}
}

// answer reads the response. The sender has not finished its body, so a runner that answers has
// done it before the body.
func (r *rawConn) answer(t *testing.T, within time.Duration) answer {
	t.Helper()
	_ = r.conn.SetReadDeadline(time.Now().Add(within))
	resp, err := http.ReadResponse(r.br, nil)
	if err != nil {
		t.Fatalf("no answer within %s: %v", within, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return answer{status: resp.StatusCode, body: string(b), header: resp.Header}
}

func (r *rawConn) close() { _ = r.conn.Close() }

// signed is a licence key of the test pair with these features, issued and expiring at offsets
// from now.
func signed(t *testing.T, features []string, issued, expires time.Duration) string {
	t.Helper()
	now := time.Now()
	return licensetest.Sign(t, licensetest.Claims{
		Customer: "Integration", Seats: 5, Features: features,
		IssuedAt: now.Add(issued), ExpiresAt: now.Add(expires),
	})
}

// logsOf are the container's logs, stdout and stderr.
func logsOf(t *testing.T, r runnerContainer) string {
	t.Helper()
	out, err := docker(nil, "logs", r.name)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// testdata is a file of the typegen golden stubs.
func testdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(repoRoot + "/ee/modules/codemode/domain/typegen/testdata/" + name) //nolint:gosec // G304: the name is a constant of the suite
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestConformance runs the groups against one runner of two workers.
func TestConformance(t *testing.T) {
	c := newConformance(t, "conform")
	t.Run("http", func(t *testing.T) { conformHTTP(t, c) })
	t.Run("engine", func(t *testing.T) { conformEngine(t, c) })
	t.Run("numbers", func(t *testing.T) { conformNumbers(t, c) })
}

func conformHTTP(t *testing.T, c *conformance) {
	const runs = "/v1/runs"
	post := http.MethodPost
	validStart := func(t *testing.T) []byte {
		return startBody(t, scriptRun{script: "result = 1"}.message())
	}

	t.Run("healthz", func(t *testing.T) {
		a := c.send(t, http.MethodGet, "/healthz", nil, noToken())
		if a.status != 200 || a.body != `{"protocol":1,"engine":"monty","engineVersion":"1.7.0"}` {
			t.Fatalf("answer = %d %q", a.status, a.body)
		}
		if ct := a.header.Get("Content-Type"); ct != "application/json" {
			t.Fatalf("Content-Type = %q", ct)
		}
		if a.header.Get(loadHeader) == "" {
			t.Fatalf("no %s header", loadHeader)
		}
	})
	t.Run("readyz", func(t *testing.T) {
		a := c.send(t, http.MethodGet, "/readyz", nil, noToken())
		if a.status != 200 || a.body != `{"busy":0,"workers":2}` {
			t.Fatalf("answer = %d %q", a.status, a.body)
		}
	})
	t.Run("metrics content type", func(t *testing.T) {
		a := c.send(t, http.MethodGet, "/metrics", nil, noToken())
		if ct := a.header.Get("Content-Type"); a.status != 200 || ct != "text/plain; version=0.0.4; charset=utf-8" {
			t.Fatalf("answer = %d, Content-Type %q", a.status, ct)
		}
	})
	t.Run("unknown path", func(t *testing.T) {
		c.send(t, http.MethodGet, "/v2/x", nil).wantError(t, 404, "not found")
	})
	t.Run("no token", func(t *testing.T) {
		c.send(t, post, runs, validStart(t), noToken()).wantError(t, 401, "unauthorized")
	})
	t.Run("lowercase bearer", func(t *testing.T) {
		c.send(t, post, runs, validStart(t), token("bearer "+intToken)).wantError(t, 401, "unauthorized")
	})
	t.Run("unknown v1 path after auth", func(t *testing.T) {
		c.send(t, http.MethodGet, "/v1/x", nil).wantError(t, 404, "not found")
		c.send(t, http.MethodGet, "/v1/x", nil, noToken()).wantError(t, 401, "unauthorized")
	})
	t.Run("method on known path", func(t *testing.T) {
		c.send(t, http.MethodGet, runs, nil).wantError(t, 404, "not found")
	})
	t.Run("delete unknown", func(t *testing.T) {
		a := c.send(t, http.MethodDelete, runs+"/"+newRunID(), nil)
		if a.status != 204 || a.body != "" || a.header.Get(loadHeader) == "" {
			t.Fatalf("answer = %d %q, load %q", a.status, a.body, a.header.Get(loadHeader))
		}
	})
	t.Run("start not JSON", func(t *testing.T) {
		c.send(t, post, runs, []byte("not json")).wantError(t, 400, "the body is not JSON")
	})
	t.Run("start script field", func(t *testing.T) {
		body := fmt.Sprintf(`{"protocol":1,"runId":%q,"script":"result = 1","stubs":"","functions":[],"limits":{"cpuMs":1000,"memoryBytes":67108864,"idleMs":1000,"resultBytes":24000}}`, newRunID())
		c.send(t, post, runs, []byte(body)).wantError(t, 400, "invalid message: /code: missing")
	})
	// Each limit is refused past its ceiling (the runner's own bound, whatever the gateway asks).
	for _, lim := range []struct {
		name string
		set  func(*Limits)
		want string
	}{
		{"cpuMs", func(l *Limits) { l.CPUMs = 60_001 }, "cpuMs: expected an integer from 1 to 60000"},
		{"memoryBytes", func(l *Limits) { l.MemoryBytes = 256<<20 + 1 }, "memoryBytes: expected an integer from 1 to 268435456"},
		{"idleMs", func(l *Limits) { l.IdleMs = 600_001 }, "idleMs: expected an integer from 1 to 600000"},
		{"resultBytes", func(l *Limits) { l.ResultBytes = 100_001 }, "resultBytes: expected an integer from 1 to 100000"},
	} {
		t.Run(lim.name+" past its ceiling", func(t *testing.T) {
			l := DefaultLimits
			lim.set(&l)
			body := startBody(t, scriptRun{script: "result = 1", limits: &l}.message())
			c.send(t, post, runs, body).wantError(t, 400, "invalid message: /limits/"+lim.want)
		})
	}
	t.Run("function name of 129 bytes", func(t *testing.T) {
		long := strings.Repeat("f", 129)
		body := startBody(t, scriptRun{script: "result = 1", functions: []string{"ok", long}}.message())
		c.send(t, post, runs, body).wantError(t, 400,
			"invalid message: /functions/1: expected a string of at most 128 characters matching ^[A-Za-z_][A-Za-z0-9_]*$")
	})
	t.Run("extra field with 70-char name", func(t *testing.T) {
		body := bytes.TrimSuffix(validStart(t), []byte("}"))
		body = append(body, []byte(`,"`+strings.Repeat("a", 70)+`":1}`)...)
		c.send(t, post, runs, body).wantError(t, 400, "invalid message: /"+strings.Repeat("a", 64)+"…: not allowed")
	})
	t.Run("root array", func(t *testing.T) {
		c.send(t, post, runs, []byte("[]")).wantError(t, 400, "invalid message: (root): expected an object")
	})
	t.Run("start too large", func(t *testing.T) {
		c.send(t, post, runs, bytes.Repeat([]byte(" "), startLimit+1)).wantError(t, 413, "the body is larger than 8388608 bytes")
		c.awaitIdle(t)
	})
	t.Run("resume too large", func(t *testing.T) {
		id := c.pause(t)
		c.send(t, post, runs+"/"+id+"/resume", bytes.Repeat([]byte(" "), resumeLimit+1)).
			wantError(t, 413, "the body is larger than 7340032 bytes")
		// The run is alive: the next right resume is taken.
		if s := c.resume(t, id, 1, "1").step(t); s.Type != "done" || string(s.Result) != "1" {
			t.Fatalf("resume after the 413: %+v", s)
		}
	})
	t.Run("resume 2 MiB of U+2028 escaped", func(t *testing.T) {
		m, a := c.start(t, scriptRun{script: "result = len(f())", stubs: "def f() -> str: ...\n", functions: []string{"f"}})
		a.step(t)
		count := (2 << 20) / 3
		value := `"` + strings.Repeat("\\u2028", count) + `"`
		if len(value) < 4<<20-10 { // with the envelope of the resume it is past 4 MiB
			t.Fatalf("the value is %d bytes, want about 4 MiB", len(value))
		}
		s := c.resume(t, m.RunID, 1, value).step(t)
		if s.Type != "done" || string(s.Result) != fmt.Sprint(count) {
			t.Fatalf("step = %+v, want done %d", s, count)
		}
	})
	t.Run("resume 1e400", func(t *testing.T) {
		id := c.pause(t)
		c.resume(t, id, 1, "1e400").wantError(t, 400, "invalid message: /outcome/value: expected a JSON value")
		c.cancelAll(t, id)
	})
	t.Run("resume unknown run", func(t *testing.T) {
		raw := c.stalled(t, runs+"/"+newRunID()+"/resume", resumeLimit, 100)
		defer raw.close()
		raw.answer(t, 5*time.Second).wantError(t, 404, "unknown run")
	})
	t.Run("resume wrong seq", func(t *testing.T) {
		id := c.pause(t)
		c.resume(t, id, 2, "1").wantError(t, 409, "the run waits for another seq")
		if s := c.resume(t, id, 1, "1").step(t); s.Type != "done" {
			t.Fatalf("step = %+v, want done", s)
		}
	})
	t.Run("two resumes at once", func(t *testing.T) {
		id := c.pause(t)
		first := c.stalled(t, runs+"/"+id+"/resume", resumeLimit, 100)
		defer first.close()
		time.Sleep(300 * time.Millisecond)
		second := c.stalled(t, runs+"/"+id+"/resume", resumeLimit, 100)
		defer second.close()
		second.answer(t, 5*time.Second).wantError(t, 409, "another resume of the run is in progress")
		// A body that never came frees the run for the next resume.
		first.close()
		deadline := time.Now().Add(5 * time.Second)
		for {
			a := c.resume(t, id, 1, "1")
			if a.status != http.StatusConflict {
				if s := a.step(t); s.Type != "done" {
					t.Fatalf("step = %+v, want done", s)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the run stayed claimed after its body was dropped")
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	t.Run("same runId twice", func(t *testing.T) {
		m, a := c.start(t, scriptRun{script: pauseScript, stubs: pauseStubs, functions: []string{"f"}})
		a.step(t)
		c.send(t, post, runs, startBody(t, m)).wantError(t, 409, "the run id is in use")
		c.cancelAll(t, m.RunID)
	})
	t.Run("full runner", func(t *testing.T) {
		c.awaitIdle(t)
		ids := []string{c.pause(t), c.pause(t)}
		c.send(t, post, runs, validStart(t)).wantError(t, 429, "no free worker")
		c.send(t, post, runs, []byte("garbage")).wantError(t, 429, "no free worker")
		c.cancelAll(t, ids...)
	})
	t.Run("licence missing / invalid / no_feature / expired", func(t *testing.T) {
		// A malformed key long enough that its parts can be looked for: a 40-character payload and a
		// 40-character signature, neither valid.
		long := "mrl1." + strings.Repeat("Qk", 20) + "." + strings.Repeat("Zm", 20)
		for _, k := range []struct{ check, key string }{
			{"missing", ""},
			{"invalid", long},
			{"no_feature", signed(t, []string{"scim"}, -365*24*time.Hour, 30*24*time.Hour)},
			{"expired", signed(t, []string{"code_mode"}, -365*24*time.Hour, -15*24*time.Hour)},
		} {
			t.Run(k.check, func(t *testing.T) {
				opt := licence(k.key)
				if k.key == "" {
					opt = noLicence()
				}
				a := c.send(t, post, runs, validStart(t), opt)
				a.wantError(t, 403, "licence: "+k.check)
				// The payload and the signature of the key are nowhere in the answer or the log. The
				// log may be written a moment after the answer: look again after it has settled.
				time.Sleep(300 * time.Millisecond)
				logs := logsOf(t, c.r)
				for _, part := range strings.Split(k.key, ".")[min(1, len(strings.Split(k.key, "."))-1):] {
					if len(part) > 8 && (strings.Contains(a.body, part) || strings.Contains(logs, part)) {
						t.Fatal("the key is in the answer or the log")
					}
				}
			})
		}
	})
	t.Run("licence checked before busy", func(t *testing.T) {
		c.awaitIdle(t)
		ids := []string{c.pause(t), c.pause(t)}
		c.send(t, post, runs, validStart(t), noLicence()).wantError(t, 403, "licence: missing")
		c.cancelAll(t, ids...)
	})
	t.Run("load header after done", func(t *testing.T) {
		c.awaitIdle(t)
		id := c.pause(t)
		a := c.resume(t, id, 1, "1")
		a.step(t)
		if got := a.header.Get(loadHeader); got != "0/2" {
			t.Fatalf("%s = %q, want 0/2", loadHeader, got)
		}
	})
}
