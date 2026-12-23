// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package runner

// The engine and numbers groups of the conformance suite: what a script does and how its steps
// read. The texts the Monty engine produces (type checker diagnostics, the messages of a timeout
// or of memory) are matched with regular expressions; the runner's own texts exactly.

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// looseStubs let a script call anything with anything, to reach the runner's own checks of
// arguments.
const looseStubs = "from typing import Any\ndef anything(*args: Any, **kwargs: Any) -> Any: ...\n"

// anyStubs declare one function that answers with any value.
const anyStubs = "def f() -> object: ...\n"

const listCall = `gitea_list_pull_requests(owner="a", repo="b")`

var pagingNames = []string{"gitea_list_pull_requests", "gitea_list_pull_requests_all"}

// run starts the script and returns the first step with the raw body.
func (c *conformance) run(t *testing.T, s scriptRun) (Step, string) {
	t.Helper()
	_, a := c.start(t, s)
	return a.step(t), a.body
}

// resumeFailed posts a resume that carries a failed tool answer.
func (c *conformance) resumeFailed(t *testing.T, id string, seq int, message string) answer {
	t.Helper()
	body := fmt.Sprintf(`{"seq":%d,"outcome":{"ok":false,"message":%q}}`, seq, message)
	return c.send(t, http.MethodPost, "/v1/runs/"+id+"/resume", []byte(body))
}

// failure is what a failed step must be: its kind, its limit, its line (0 for none) and its
// message, an exact text or a regular expression when it starts with "^". A line of 0 means the
// step has no line: that is asserted, not optional (limit and not-JSON failures carry none).
type failure struct {
	kind, limit string
	line        int64
	message     string
}

func (w failure) check(t *testing.T, s Step) {
	t.Helper()
	ok := s.Type == "failed" && s.Kind == w.kind && s.Limit == w.limit && s.Line == w.line
	if strings.HasPrefix(w.message, "^") {
		ok = ok && regexp.MustCompile(w.message).MatchString(s.Message)
	} else {
		ok = ok && s.Message == w.message
	}
	if !ok {
		t.Fatalf("step = %+v, want failed %s %q line %d, message %q", s, w.kind, w.limit, w.line, w.message)
	}
}

func conformEngine(t *testing.T, c *conformance) {
	paging := testdata(t, "paging.golden.pyi")
	withPaging := func(script string) scriptRun {
		return scriptRun{script: script, stubs: paging, functions: pagingNames}
	}
	runtimeFailure := func(t *testing.T, s scriptRun, w failure) {
		t.Helper()
		step, _ := c.run(t, s)
		w.check(t, step)
	}

	t.Run("done", func(t *testing.T) {
		if _, body := c.run(t, scriptRun{script: "result = 1+1"}); body != `{"type":"done","result":2}` {
			t.Fatalf("body = %s", body)
		}
	})
	t.Run("call then done", func(t *testing.T) {
		m, a := c.start(t, withPaging("result = "+listCall))
		const call = `{"type":"call","seq":1,"function":"gitea_list_pull_requests","arguments":{"owner":"a","repo":"b"},"line":1}`
		if a.body != call {
			t.Fatalf("body = %s, want %s", a.body, call)
		}
		if got := c.resume(t, m.RunID, 1, "[]"); got.body != `{"type":"done","result":[]}` {
			t.Fatalf("resume = %d %s", got.status, got.body)
		}
	})
	t.Run("unicode lines", func(t *testing.T) {
		script := "x = \"é€😀\"\na = " + listCall + "\nb = gitea_list_pull_requests_all(owner=\"a\", repo=\"b\")\nresult = 1"
		m, a := c.start(t, withPaging(script))
		if s := a.step(t); s.Type != "call" || s.Seq != 1 || s.Line != 2 {
			t.Fatalf("first step %+v, want call 1 on line 2", s)
		}
		if s := c.resume(t, m.RunID, 1, "[]").step(t); s.Type != "call" || s.Seq != 2 || s.Line != 3 {
			t.Fatalf("second step %+v, want call 2 on line 3", s)
		}
		if got := c.resume(t, m.RunID, 2, "[]"); got.body != `{"type":"done","result":1}` {
			t.Fatalf("last step %s", got.body)
		}
	})
	t.Run("name not allowed", func(t *testing.T) {
		s := withPaging("result = " + listCall)
		s.functions = []string{"gitea_list_pull_requests_all"}
		runtimeFailure(t, s, failure{kind: "runtime", line: 1, message: "^NameError: "})
	})
	t.Run("positional args", func(t *testing.T) {
		runtimeFailure(t, scriptRun{script: "result = anything(1)", stubs: looseStubs, functions: []string{"anything"}},
			failure{kind: "runtime", line: 1, message: "^TypeError: .*keyword"})
	})
	t.Run("set argument", func(t *testing.T) {
		runtimeFailure(t, scriptRun{script: "result = anything(x={1, 2})", stubs: looseStubs, functions: []string{"anything"}},
			failure{kind: "runtime", line: 1, message: "TypeError: anything() argument x is not JSON: set"})
	})
	t.Run("tuple and big int argument", func(t *testing.T) {
		_, body := c.run(t, scriptRun{script: "result = anything(t=(1, 2), n=9007199254740993)", stubs: looseStubs, functions: []string{"anything"}})
		const want = `{"type":"call","seq":1,"function":"anything","arguments":{"t":[1,2],"n":9007199254740993},"line":1}`
		if body != want {
			t.Fatalf("body = %s, want %s", body, want)
		}
	})
	t.Run("syntax", func(t *testing.T) {
		runtimeFailure(t, scriptRun{script: "a = 1\nif a\n    result = 2"}, failure{kind: "syntax", line: 2, message: `^main\.py:2:\d+: `})
	})
	t.Run("type", func(t *testing.T) {
		runtimeFailure(t, withPaging("x = list\nresult = [p[\"merged_by_login\"] for p in "+listCall+"]"),
			failure{kind: "type", line: 2, message: `^main\.py:2:\d+: `})
	})
	t.Run("no result", func(t *testing.T) {
		_, body := c.run(t, scriptRun{script: "x = 1"})
		const want = `{"type":"failed","kind":"runtime","message":"The script must assign its answer to result, as in: result = {...}"}`
		if body != want {
			t.Fatalf("body = %s, want %s", body, want)
		}
	})
	t.Run("tool error uncaught", func(t *testing.T) {
		m, a := c.start(t, withPaging("a = 1\nresult = "+listCall))
		a.step(t)
		got := c.resumeFailed(t, m.RunID, 1, "upstream said no")
		const want = `{"type":"failed","kind":"tool","message":"upstream said no","line":2}`
		if got.body != want {
			t.Fatalf("body = %s, want %s", got.body, want)
		}
	})
	t.Run("tool error caught", func(t *testing.T) {
		script := "try:\n    result = " + listCall + "\nexcept RuntimeError as e:\n    result = str(e)"
		m, a := c.start(t, withPaging(script))
		a.step(t)
		got := c.resumeFailed(t, m.RunID, 1, "upstream said no")
		if got.body != `{"type":"done","result":"upstream said no"}` {
			t.Fatalf("body = %s", got.body)
		}
	})
	// Only the error a failed answer raised is a tool failure; one the script raises itself after
	// catching it is its own, whatever its class or message.
	t.Run("raise anew", func(t *testing.T) {
		for _, raise := range []struct{ code, text string }{
			{`raise ValueError(str(e))`, "ValueError: upstream said no"},
			{`raise RuntimeError("upstream said no") from e`, "RuntimeError: upstream said no"},
			{`x = "é😀"; raise RuntimeError(str(e))`, "RuntimeError: upstream said no"},
		} {
			script := "try:\n    " + listCall + "\nexcept RuntimeError as e:\n    " + raise.code + "\nresult = 1"
			m, a := c.start(t, withPaging(script))
			a.step(t)
			failure{kind: "runtime", line: 4, message: raise.text}.check(t, c.resumeFailed(t, m.RunID, 1, "upstream said no").step(t))
		}
	})
	t.Run("raise again", func(t *testing.T) {
		for _, raise := range []struct {
			code string
			line int64
		}{{"raise", 5}, {"raise e", 6}} {
			script := "def g():\n    return " + listCall + "\ntry:\n    " + listCall + "\nexcept RuntimeError as e:\n    " + raise.code + "\nresult = 1"
			m, a := c.start(t, withPaging(script))
			a.step(t)
			failure{kind: "tool", line: raise.line, message: "upstream said no"}.check(t, c.resumeFailed(t, m.RunID, 1, "upstream said no").step(t))
		}
		script := "try:\n    " + listCall + "\nexcept RuntimeError as e:\n    raise e from None\nresult = 1"
		m, a := c.start(t, withPaging(script))
		a.step(t)
		failure{kind: "tool", line: 4, message: "upstream said no"}.check(t, c.resumeFailed(t, m.RunID, 1, "upstream said no").step(t))
	})
	t.Run("own RuntimeError", func(t *testing.T) {
		runtimeFailure(t, scriptRun{script: `raise RuntimeError("mine")`}, failure{kind: "runtime", line: 1, message: "RuntimeError: mine"})
	})
	t.Run("message cut", func(t *testing.T) {
		step, _ := c.run(t, scriptRun{script: `raise ValueError("é" * 5000)`})
		if step.Type != "failed" || step.Kind != "runtime" || utf8.RuneCountInString(step.Message) != 2000 {
			t.Fatalf("step = %+v (%d code points), want failed runtime of 2000", step, utf8.RuneCountInString(step.Message))
		}
	})
	t.Run("os calls", func(t *testing.T) {
		runtimeFailure(t, scriptRun{script: "f = open(\"x\")\nresult = 1"}, failure{kind: "runtime", line: 1, message: "^PermissionError: "})
		if _, body := c.run(t, scriptRun{script: "import os\nresult = os.getcwd()"}); body != `{"type":"done","result":"/"}` {
			t.Fatalf("os.getcwd(): %s", body)
		}
		runtimeFailure(t, scriptRun{script: "import os\nresult = os.environ"},
			failure{kind: "runtime", line: 2, message: "RuntimeError: 'os.environ' is not supported in this environment"})
	})
	t.Run("cpu", func(t *testing.T) {
		l := DefaultLimits
		l.CPUMs = 300
		t0 := time.Now()
		step, _ := c.run(t, scriptRun{script: "while True:\n    pass", limits: &l})
		failure{kind: "limit", limit: "cpu_time", message: "^TimeoutError: "}.check(t, step)
		if took := time.Since(t0); took > 3*time.Second {
			t.Fatalf("answered after %s, want under 3 s", took)
		}
	})
	t.Run("cpu not charged while waiting", func(t *testing.T) {
		l := DefaultLimits
		l.CPUMs = 300
		m, a := c.start(t, scriptRun{script: "result = " + listCall, stubs: paging, functions: pagingNames, limits: &l})
		a.step(t)
		time.Sleep(500 * time.Millisecond)
		if got := c.resume(t, m.RunID, 1, "[]"); got.body != `{"type":"done","result":[]}` {
			t.Fatalf("resume = %d %s", got.status, got.body)
		}
	})
	t.Run("memory", func(t *testing.T) {
		l := DefaultLimits
		l.MemoryBytes = 16 << 20
		step, _ := c.run(t, scriptRun{script: "x = []\nwhile True:\n    x.append('a' * 1000000)", limits: &l})
		failure{kind: "limit", limit: "memory", message: "^MemoryError: memory limit exceeded"}.check(t, step)
	})
	t.Run("recursion", func(t *testing.T) {
		step, _ := c.run(t, scriptRun{script: "def f(n):\n    return f(n + 1)\nresult = f(0)"})
		if step.Type != "failed" || step.Kind != "runtime" || !strings.HasPrefix(step.Message, "RecursionError: ") {
			t.Fatalf("step = %+v", step)
		}
	})
	t.Run("result size", func(t *testing.T) {
		step, _ := c.run(t, scriptRun{script: `result = "x" * 30000`})
		failure{kind: "limit", limit: "result_size", message: "result is more than 24000 bytes of JSON"}.check(t, step)
	})
	t.Run("deep answer", func(t *testing.T) {
		script := "try:\n    result = f()\nexcept RuntimeError as e:\n    result = str(e)"
		m, a := c.start(t, scriptRun{script: script, stubs: anyStubs, functions: []string{"f"}})
		a.step(t)
		deep := strings.Repeat("[", 600) + strings.Repeat("]", 600)
		if got := c.resume(t, m.RunID, 1, deep); got.body != `{"type":"done","result":"the answer is nested deeper than 512 levels"}` {
			t.Fatalf("resume = %d %s", got.status, got.body)
		}
	})
	t.Run("idle", func(t *testing.T) {
		l := DefaultLimits
		l.IdleMs = 500
		m, a := c.start(t, scriptRun{script: pauseScript, stubs: pauseStubs, functions: []string{"f"}, limits: &l})
		a.step(t)
		time.Sleep(time.Second)
		c.resume(t, m.RunID, 1, "1").wantError(t, 404, "unknown run")
	})
}

func conformNumbers(t *testing.T, c *conformance) {
	t.Run("results", func(t *testing.T) {
		for _, n := range []struct{ script, result string }{
			{"2.0", "2"},
			{"-0.0", "0"},
			{"1e300", "1e+300"},
			{"1.5", "1.5"},
			{"1e16", "10000000000000000"},
			{"2**60", "1152921504606846976"},
			{"-(2**70)", "-1180591620717411303424"},
			// Past a double's range: the digits, as Python writes them (up to its 4300).
			{"10**400", "1" + strings.Repeat("0", 400)},
			{"(1, 2)", "[1,2]"},
		} {
			t.Run(n.script, func(t *testing.T) {
				if _, body := c.run(t, scriptRun{script: "result = " + n.script}); body != `{"type":"done","result":`+n.result+`}` {
					t.Fatalf("body = %s", body)
				}
			})
		}
	})
	t.Run("not JSON", func(t *testing.T) {
		for _, n := range []struct{ script, what string }{
			{"{1, 2}", "set"},
			{`b"ab"`, "bytes"},
			{`float("nan")`, "float"},
			{"{1: 2}", "dict with int keys"},
			{"1j", "complex"},
		} {
			t.Run(n.what, func(t *testing.T) {
				step, _ := c.run(t, scriptRun{script: "result = " + n.script})
				failure{kind: "runtime", message: "result is not JSON: " + n.what}.check(t, step)
			})
		}
	})
	t.Run("tool answers", func(t *testing.T) {
		for _, v := range []string{"1.0", "-0", "1e2"} {
			t.Run(v, func(t *testing.T) {
				m, a := c.start(t, scriptRun{script: "x = f()\nresult = type(x).__name__", stubs: anyStubs, functions: []string{"f"}})
				a.step(t)
				if got := c.resume(t, m.RunID, 1, v); got.body != `{"type":"done","result":"int"}` {
					t.Fatalf("resume of %s = %d %s", v, got.status, got.body)
				}
			})
		}
		t.Run("past 2^53", func(t *testing.T) {
			m, a := c.start(t, scriptRun{script: "result = f() + 1", stubs: "def f() -> int: ...\n", functions: []string{"f"}})
			a.step(t)
			if got := c.resume(t, m.RunID, 1, "9007199254740993"); got.body != `{"type":"done","result":9007199254740994}` {
				t.Fatalf("resume = %d %s", got.status, got.body)
			}
		})
	})
}
