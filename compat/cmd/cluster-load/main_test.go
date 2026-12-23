//go:build compat

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "sk_test-token"

// gateway answers like /mcp; every answer after the first `good` ones is broken by spoil.
func gateway(t *testing.T, good int32, spoil func(http.ResponseWriter)) *httptest.Server {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if n.Add(1) > good {
			spoil(w)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var rpc struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &rpc)
		if rpc.Method == "tools/list" {
			_, _ = io.WriteString(w, `{"result":{"tools":[{"name":"call_tool"}]}}`)
			return
		}
		_, _ = w.Write(body) // the arguments come back, as from echo
	}))
	t.Cleanup(srv.Close)
	return srv
}

func loadFor(t *testing.T, url, token string, d time.Duration) string {
	t.Helper()
	stop := filepath.Join(t.TempDir(), "stop")
	time.AfterFunc(d, func() { _ = os.WriteFile(stop, nil, 0o600) })
	var out, errOut bytes.Buffer
	if code := run([]string{"-fast", "2", "-slow", "1", "-wait", "0", "-stop", stop, url, "smoke"}, token, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if strings.Contains(out.String(), testToken) {
		t.Fatal("the token was printed")
	}
	return out.String()
}

func TestGoodAnswersAreNoFailures(t *testing.T) {
	srv := gateway(t, 1<<30, nil)
	out := loadFor(t, srv.URL, testToken, 300*time.Millisecond)
	if !regexp.MustCompile(`^total requests=[1-9]\d* failures=0 slow=[1-9]\d* slow_failures=0\n$`).MatchString(out) {
		t.Fatal(out)
	}
}

// Each way an answer can be bad is a failure line with its reason, and is counted.
func TestEveryBadAnswerIsAFailure(t *testing.T) {
	for reason, spoil := range map[string]func(http.ResponseWriter){
		"status:503":        func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) },
		"tool_error":        func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"result":{"isError":true}}`) },
		"unexpected_answer": func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"error":{"code":-32600}}`) },
		"cut_off":           func(http.ResponseWriter) { panic(http.ErrAbortHandler) },
	} {
		srv := gateway(t, 3, spoil)
		out := loadFor(t, srv.URL, testToken, 200*time.Millisecond)
		if !strings.Contains(out, " "+reason+" ") || strings.Contains(out, " failures=0 ") {
			t.Errorf("%s: %s", reason, out)
		}
	}
	if out := loadFor(t, "http://127.0.0.1:1", testToken, 50*time.Millisecond); !strings.Contains(out, " refused new\n") {
		t.Errorf("nothing listens: %s", out)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"http://x"}, {"-nope", "http://x", "smoke"}} {
		if code := run(args, testToken, io.Discard, io.Discard); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if code := run([]string{"http://x", "smoke"}, "", io.Discard, io.Discard); code != 2 {
		t.Errorf("no token: exit %d", code)
	}
}
