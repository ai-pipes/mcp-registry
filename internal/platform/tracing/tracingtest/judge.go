package tracingtest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// Spans are exported spans in the order they arrived.
type Spans []Span

// Label is how a path of Expect names the span: its name, for a request of an outbound client with
// the service in brackets ("HTTP POST [oauth]"), for a request to an upstream with the MCP method
// ("upstream.request [tools/list]").
func (s Span) Label() string {
	for _, key := range []string{"mcp_registry.service", "mcp.method.name"} {
		if v, ok := s.Attrs[key].(string); ok && s.Kind != "SPAN_KIND_SERVER" && !strings.HasPrefix(s.Name, v) {
			return s.Name + " [" + v + "]"
		}
	}
	return s.Name
}

// Where are the spans f holds for.
func (ss Spans) Where(f func(Span) bool) Spans {
	var out Spans
	for _, s := range ss {
		if f(s) {
			out = append(out, s)
		}
	}
	return out
}

// Named are the spans of that name.
func (ss Spans) Named(name string) Spans {
	return ss.Where(func(s Span) bool { return s.Name == name })
}

// With are the spans whose attribute has that value.
func (ss Spans) With(key string, value any) Spans {
	return ss.Where(func(s Span) bool { return s.Attrs[key] == value })
}

// Trace are the spans of one trace.
func (ss Spans) Trace(id string) Spans {
	return ss.Where(func(s Span) bool { return s.TraceID == id })
}

// Children are the spans directly under parent.
func (ss Spans) Children(parent Span) Spans {
	return ss.Where(func(s Span) bool { return s.TraceID == parent.TraceID && s.ParentID == parent.SpanID })
}

// Request is the root span of the request answered with that X-Request-Id, which must be there once.
func (ss Spans) Request(t testing.TB, id string) Span {
	t.Helper()
	found := ss.With("mcp_registry.request_id", id)
	if id == "" || len(found) != 1 {
		t.Fatalf("%d spans of the request %q, want one", len(found), id)
	}
	return found[0]
}

// Tree is the spans under root as an indented text, for failures.
func (ss Spans) Tree(root Span) string {
	var b strings.Builder
	var write func(s Span, depth int)
	write = func(s Span, depth int) {
		fmt.Fprintf(&b, "%s%s %v failed=%v\n", strings.Repeat("  ", depth), s.Label(), s.Attrs, s.Failed)
		for _, c := range ss.Children(s) {
			write(c, depth+1)
		}
	}
	write(root, 0)
	return b.String()
}

// Expect checks that every path leads from root to a span: labels joined with " > ", each a direct
// child of the one before.
func (ss Spans) Expect(t testing.TB, root Span, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if len(ss.At(root, path)) == 0 {
			t.Errorf("no span %q under\n%s", path, ss.Tree(root))
		}
	}
}

// At are the spans a path (see Expect) leads to.
func (ss Spans) At(root Span, path string) Spans {
	at := Spans{root}
	for _, label := range strings.Split(path, " > ") {
		var next Spans
		for _, s := range at {
			next = append(next, ss.Children(s).Where(func(c Span) bool { return c.Label() == label })...)
		}
		at = next
	}
	return at
}

// Connected checks that every span's parent was exported too or is one of remotes (span ids the
// test sent as an agent), that no span came twice, and that nothing but a root stands alone.
func (ss Spans) Connected(t testing.TB, remotes ...string) {
	t.Helper()
	seen := map[string]bool{}
	for _, s := range ss {
		key := s.TraceID + "-" + s.SpanID
		if seen[key] {
			t.Errorf("span %s was exported twice", s.Name)
		}
		seen[key] = true
	}
	for _, s := range ss {
		if s.ParentID != "" && !seen[s.TraceID+"-"+s.ParentID] && !slices.Contains(remotes, s.ParentID) {
			t.Errorf("span %s %v has a parent nobody exported", s.Name, s.Attrs)
		}
		for _, l := range s.Links {
			if !seen[l] {
				t.Errorf("span %s links to a span nobody exported", s.Name)
			}
		}
	}
}

// CheckLog checks every record of a JSON log: it names one trace and one span, each key once, and
// that span was exported. A record for which outside holds is one written in no span: it names
// neither. A failure quotes the message only, since a record may carry a sign-in link.
func (ss Spans) CheckLog(t testing.TB, log string, outside func(record map[string]any) bool) {
	t.Helper()
	exported := map[string]bool{}
	for _, s := range ss {
		exported[s.TraceID+"-"+s.SpanID] = true
	}
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Error("a log line that is not JSON")
			continue
		}
		// The raw keys: a decoded map hides a key written twice.
		traces, spans := strings.Count(line, `"traceId":`), strings.Count(line, `"spanId":`)
		if outside(r) {
			if traces+spans != 0 {
				t.Errorf("the record %q is outside every span and names one", r["msg"])
			}
			continue
		}
		if traces != 1 || spans != 1 {
			t.Errorf("the record %q has %d traceId and %d spanId, want one of each", r["msg"], traces, spans)
		} else if !exported[fmt.Sprint(r["traceId"], "-", r["spanId"])] {
			t.Errorf("the record %q names a span nobody exported", r["msg"])
		}
	}
}

// Leaks are the names of the markers found in an export (Collector.Raw), as they are, escaped for a
// URL, in base64 at any offset, or as bytes in hex; never their values, which may be secrets.
func Leaks(raw []byte, markers map[string]string) []string {
	var out []string
	for name, marker := range markers {
		if slices.ContainsFunc(forms(marker), func(f string) bool { return bytes.Contains(raw, []byte(f)) }) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func forms(marker string) []string {
	out := []string{marker, url.QueryEscape(marker), url.PathEscape(marker), fmt.Sprintf("%x", marker)}
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		for offset := range 3 {
			// The marker after offset unknown bytes: the characters that depend on its neighbours are cut.
			text := enc.EncodeToString(append(make([]byte, offset), marker...))
			from, to := (offset*8+5)/6, (offset+len(marker))*8/6
			out = append(out, text[from:to])
		}
	}
	return out
}
