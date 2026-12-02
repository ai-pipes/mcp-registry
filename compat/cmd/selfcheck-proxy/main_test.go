//go:build compat

package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigRefusesWhatTheNodeProxyRefused(t *testing.T) {
	ports := map[string]string{"SELFCHECK_LISTEN_PORT": "3000", "SELFCHECK_TARGET_PORT": "3001"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range ports {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, ok := range []map[string]string{
		with(nil),
		with(map[string]string{"BREAK": "passthrough"}),
		with(map[string]string{"BREAK": "origin", "PUBLIC_URL": "http://localhost:1234/x"}),
	} {
		if _, err := configFrom(env(ok)); err != nil {
			t.Errorf("%v refused: %v", ok, err)
		}
	}
	c, _ := configFrom(env(with(map[string]string{"BREAK": "origin", "PUBLIC_URL": "http://localhost:1234/x"})))
	if c.publicOrigin != "http://localhost:1234" || c.listenPort != 3000 || c.targetPort != 3001 {
		t.Errorf("config %+v", c)
	}
	for name, bad := range map[string]map[string]string{
		"unknown BREAK":          with(map[string]string{"BREAK": "nope"}),
		"origin without URL":     with(map[string]string{"BREAK": "origin"}),
		"no listen port":         {"SELFCHECK_TARGET_PORT": "3001"},
		"a port that is no port": with(map[string]string{"SELFCHECK_TARGET_PORT": "x"}),
	} {
		if _, err := configFrom(env(bad)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestDistortions(t *testing.T) {
	if distortStatus("status", 409) != 200 || distortStatus("status", 404) != 404 || distortStatus("csp", 409) != 409 {
		t.Error("status distortion")
	}
	h := http.Header{"Content-Security-Policy": {"default-src 'self'; img-src 'self' data:; frame-ancestors 'none'"}}
	if got := distortHeader("csp", h, "/", 200).Get("Content-Security-Policy"); got != "default-src 'self'; img-src 'self' data:" {
		t.Errorf("csp: %q", got)
	}
	for _, c := range []struct {
		path   string
		status int
		kept   bool
	}{{"/mcp", 401, false}, {"/mcp", 403, true}, {"/api/auth/me", 401, true}} {
		h := http.Header{"Www-Authenticate": {"Bearer"}}
		if got := distortHeader("www-auth", h, c.path, c.status).Get("WWW-Authenticate") != ""; got != c.kept {
			t.Errorf("www-auth %s %d: kept %v", c.path, c.status, got)
		}
	}
	rewrite := func(mode, method, path, contentType, body string) string {
		t.Helper()
		f := bodyDistortion(mode, method, path, 200, contentType)
		if f == nil {
			return "<none>"
		}
		out, err := f([]byte(body))
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		return string(out)
	}
	cases := []struct{ mode, method, path, contentType, in, want string }{
		{
			"extra-field", "GET", "/api/servers", "application/json", `[{"slug":"a","n":1.50},{"slug":"b<&>"}]`,
			`[{"slug":"a","n":1.50,"secret":"leaked-by-the-self-check"},{"slug":"b<&>","secret":"leaked-by-the-self-check"}]`,
		},
		{"extra-field", "GET", "/api/servers/a", "application/json", `{}`, "<none>"},
		{
			"token-in-list", "GET", "/api/tokens", "application/json", `[{"id":"1","token":"x","name":"n"}]`,
			`[{"id":"1","token":"` + bearer + `","name":"n"}]`,
		},
		{
			"audit-drop", "GET", "/api/audit", "application/json", `[{"action":"connection.pat_saved"},{"action":"server.create"},{"action":null}]`,
			`[{"action":"server.create"},{"action":null}]`,
		},
		{
			"mcp-desc", "POST", "/mcp", "application/json", `{"result":{"tools":[{"name":"search_tools","description":"Find."},{"name":"x","description":"y"}]}}`,
			`{"result":{"tools":[{"name":"search_tools","description":"Find. (distorted)"},{"name":"x","description":"y"}]}}`,
		},
		{
			"mcp-desc", "POST", "/mcp", "text/event-stream", "event: message\ndata: [{\"result\":{\"tools\":[{\"name\":\"search_tools\",\"description\":\"F\"}]}}]\n\n",
			"event: message\ndata: [{\"result\":{\"tools\":[{\"name\":\"search_tools\",\"description\":\"F (distorted)\"}]}}]\n\n",
		},
		{"mcp-desc", "GET", "/mcp", "application/json", `{}`, "<none>"},
		{"passthrough", "GET", "/api/servers", "application/json", `[]`, "<none>"},
	}
	for _, c := range cases {
		if got := rewrite(c.mode, c.method, c.path, c.contentType, c.in); got != c.want {
			t.Errorf("%s %s %s:\n got %s\nwant %s", c.mode, c.method, c.path, got, c.want)
		}
	}
	if bodyDistortion("extra-field", "GET", "/api/servers", 500, "") != nil {
		t.Error("a distortion applies to a non-200 answer")
	}
	if _, err := bodyDistortion("extra-field", "GET", "/api/servers", 200, "")([]byte("not json")); err == nil {
		t.Error("a body that is not JSON was distorted")
	}
}

// startProxy runs the proxy in front of app on a free port.
func startProxy(t *testing.T, mode string, app *httptest.Server) string {
	t.Helper()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(app.URL, "http://"))
	target, _ := strconv.Atoi(port)
	srv := httptest.NewServer(&proxy{cfg: config{mode: mode, targetPort: target, publicOrigin: "http://gateway.example"}, logf: t.Logf})
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestPassthroughKeepsTheExchange(t *testing.T) {
	var seen *http.Request
	var seenBody []byte
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		seenBody, _ = io.ReadAll(r.Body)
		w.Header()["Set-Cookie"] = []string{"a=1", "b=2"}
		w.Header()["Content-Type"] = nil // the app sends none
		w.WriteHeader(418)
		_, _ = w.Write([]byte("<html>no type</html>"))
	}))
	defer app.Close()
	base := startProxy(t, "passthrough", app)

	req, _ := http.NewRequest("POST", base+"/a/b?c=d%20e", strings.NewReader("payload"))
	req.Host = "evil.example"
	req.Header["User-Agent"] = nil
	req.Header.Set("Origin", "http://other.example")
	res, err := (&http.Transport{DisableCompression: true}).RoundTrip(req) // nothing of its own
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 418 || string(body) != "<html>no type</html>" || len(res.Header.Values("Set-Cookie")) != 2 || res.Header.Get("Content-Type") != "" {
		t.Fatalf("answer %d %q %v", res.StatusCode, body, res.Header)
	}
	if seen.Host != "evil.example" || seen.RequestURI != "/a/b?c=d%20e" || string(seenBody) != "payload" ||
		seen.Header.Get("Origin") != "http://other.example" || seen.UserAgent() != "" || seen.Header.Get("Accept-Encoding") != "" || seen.Header.Get("X-Forwarded-For") != "" {
		t.Fatalf("the app saw %s %s Host %q body %q headers %v", seen.Method, seen.RequestURI, seen.Host, seenBody, seen.Header)
	}
}

func TestOriginIsReplaced(t *testing.T) {
	var origin []string
	app := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { origin = r.Header.Values("Origin") }))
	defer app.Close()
	base := startProxy(t, "origin", app)
	req, _ := http.NewRequest("POST", base+"/api/tokens", nil)
	req.Header.Set("Origin", "http://evil.example")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if len(origin) != 1 || origin[0] != "http://gateway.example" {
		t.Fatalf("Origin %v", origin)
	}
}

// The app answers 413 to a large upload without reading it and closes: the answer reaches the client.
func TestAnEarlyAnswerIsRelayed(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				buf := make([]byte, 4096)
				_, _ = c.Read(buf) // the head and a little of the body
				_, _ = c.Write([]byte("HTTP/1.1 413 Payload Too Large\r\nContent-Length: 9\r\nConnection: close\r\n\r\ntoo large"))
				_ = c.Close() // with unread data: a reset
			}(c)
		}
	}()
	app := &httptest.Server{URL: "http://" + ln.Addr().String()}
	base := startProxy(t, "passthrough", app)
	for i := range 20 {
		req, _ := http.NewRequest("POST", base+"/mcp", bytes.NewReader(make([]byte, 10<<20)))
		client := &http.Client{Timeout: 10 * time.Second}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != 413 || string(body) != "too large" {
			t.Fatalf("run %d: %d %q", i, res.StatusCode, body)
		}
	}
}

func TestAnAppThatIsNotListeningIsABadGateway(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	base := startProxy(t, "passthrough", &httptest.Server{URL: "http://" + addr})
	res, err := http.Get(base + "/healthz") //nolint:noctx // a test against a local server
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 502 {
		t.Fatalf("status %d", res.StatusCode)
	}
}
