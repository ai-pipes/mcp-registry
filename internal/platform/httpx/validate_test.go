package httpx_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

func ptr[T any](v T) *T { return &v }

func code(t *testing.T, err error) (string, string) {
	t.Helper()
	de, ok := kernel.AsDomainError(err)
	if !ok {
		t.Fatalf("error %v is not a DomainError", err)
	}
	return de.Code, de.Message
}

// zod 4 counts string min and max in code points, so Fields (which mirrors zod) does too.
func TestFieldsStringCountsCodePoints(t *testing.T) {
	var f httpx.Fields
	if got := f.String("name", strings.Repeat("😀", 100), 1, 100); got == "" {
		t.Error("100 emoji were refused")
	}
	f.TrimmedString("name", " "+strings.Repeat("😀", 100)+" ", 1, 100)
	f.OptionalString("iss", ptr(strings.Repeat("😀", 100)), 100)
	f.RequiredString("code", ptr(strings.Repeat("😀", 100)), 1, 100)
	if f.Err() != nil {
		t.Fatalf("unexpected %v", f.Err())
	}
	for name, run := range map[string]func(*httpx.Fields){
		"String":         func(f *httpx.Fields) { f.String("name", strings.Repeat("😀", 101), 1, 100) },
		"TrimmedString":  func(f *httpx.Fields) { f.TrimmedString("name", strings.Repeat("😀", 101), 1, 100) },
		"OptionalString": func(f *httpx.Fields) { f.OptionalString("name", ptr(strings.Repeat("😀", 101)), 100) },
		"RequiredString": func(f *httpx.Fields) { f.RequiredString("name", ptr(strings.Repeat("😀", 101)), 1, 100) },
	} {
		var f httpx.Fields
		run(&f)
		c, m := code(t, f.Err())
		if c != "invalid_request" || m != "name: must be at most 100 characters" {
			t.Errorf("%s: %s %q", name, c, m)
		}
	}
	var f2 httpx.Fields
	f2.String("name", strings.Repeat("😀", 2), 3, 10)
	if _, m := code(t, f2.Err()); m != "name: must be at least 3 characters" {
		t.Errorf("min counts code points too: %q", m)
	}
}

func TestFieldsKeepTheFirstIssueInCallOrder(t *testing.T) {
	var f httpx.Fields
	f.String("sub", "", 1, 10)
	f.String("name", strings.Repeat("a", 11), 1, 10)
	f.Bool("admin", nil)
	if _, m := code(t, f.Err()); m != "sub: is required" {
		t.Errorf("message %q", m)
	}
	if f.Err() == nil {
		t.Error("Err is not repeatable")
	}
	if (&httpx.Fields{}).Err() != nil {
		t.Error("no issue, no error")
	}
}

func TestFieldsStringPhrases(t *testing.T) {
	for _, tc := range []struct {
		value    string
		min, max int
		want     string
	}{
		{"", 1, 5, "p: is required"},
		{"ab", 3, 5, "p: must be at least 3 characters"},
		{"abcdef", 1, 5, "p: must be at most 5 characters"},
		{"abc", 1, 5, ""},
	} {
		var f httpx.Fields
		f.String("p", tc.value, tc.min, tc.max)
		if tc.want == "" {
			if f.Err() != nil {
				t.Errorf("%q: %v", tc.value, f.Err())
			}
			continue
		}
		if _, m := code(t, f.Err()); m != tc.want {
			t.Errorf("%q: %q, want %q", tc.value, m, tc.want)
		}
	}
}

func TestFieldsTrimmedStringTrimsLikeJavaScriptBeforeChecking(t *testing.T) {
	var f httpx.Fields
	if got := f.TrimmedString("name", "  \u00a0Ann\ufeff ", 1, 10); got != "Ann" || f.Err() != nil {
		t.Errorf("got %q, %v", got, f.Err())
	}
	f.TrimmedString("name", " \t ", 1, 10)
	if _, m := code(t, f.Err()); m != "name: is required" {
		t.Errorf("message %q", m)
	}
}

func TestFieldsRequiredAndOptionalReaders(t *testing.T) {
	var f httpx.Fields
	if got := f.RequiredString("sub", ptr("x"), 1, 5); got != "x" {
		t.Errorf("got %q", got)
	}
	f.RequiredString("sub", nil, 1, 5)
	if _, m := code(t, f.Err()); m != "sub: is required" {
		t.Errorf("message %q", m)
	}

	var g httpx.Fields
	if got := g.OptionalString("note", nil, 5); got != nil {
		t.Errorf("absent: %v", got)
	}
	if got := g.OptionalString("note", ptr("ok"), 5); got == nil || *got != "ok" {
		t.Errorf("present: %v", got)
	}
	if g.Err() != nil {
		t.Fatalf("%v", g.Err())
	}
	g.OptionalString("note", ptr("too long"), 5)
	if _, m := code(t, g.Err()); m != "note: must be at most 5 characters" {
		t.Errorf("message %q", m)
	}

	var h httpx.Fields
	if !h.Bool("admin", ptr(true)) || h.Err() != nil {
		t.Error("true was not read")
	}
	h.Bool("admin", nil)
	if _, m := code(t, h.Err()); m != "admin: is required" {
		t.Errorf("message %q", m)
	}
}

func TestOptionalInt(t *testing.T) {
	var f httpx.Fields
	if got := f.OptionalInt("days", nil, 1, 90); got != 0 || f.Err() != nil {
		t.Fatalf("absent: %d %v", got, f.Err())
	}
	for _, v := range []float64{1, 7, 90} {
		if got := f.OptionalInt("days", ptr(v), 1, 90); got != int(v) || f.Err() != nil {
			t.Fatalf("%v: %d %v", v, got, f.Err())
		}
	}
	cases := map[float64]string{
		7.5:  "days: must be an integer",
		0:    "days: must be from 1 to 90",
		91:   "days: must be from 1 to 90",
		-1:   "days: must be from 1 to 90",
		1e20: "days: must be from 1 to 90",
	}
	for v, want := range cases {
		var g httpx.Fields
		if got := g.OptionalInt("days", ptr(v), 1, 90); got != 0 {
			t.Errorf("%v: value %d", v, got)
		}
		if c, m := code(t, g.Err()); c != "invalid_request" || m != want {
			t.Errorf("%v: %s %q, want %q", v, c, m, want)
		}
	}
}

func TestFieldsQueryIntCoercesLikeJavaScriptNumber(t *testing.T) {
	q := func(raw string) url.Values { return url.Values{"limit": {raw}} }
	for _, tc := range []struct {
		name string
		q    url.Values
		want int
		msg  string
	}{
		{"absent is the default", url.Values{}, 100, ""},
		{"a number", q("25"), 25, ""},
		{"padded", q(" 25 "), 25, ""},
		{"exponent", q("1e2"), 100, ""},
		{"hex", q("0x10"), 16, ""},
		{"the maximum", q("500"), 500, ""},
		{"the minimum", q("1"), 1, ""},
		{"empty counts as 0, below the minimum", q(""), 0, "limit: must be at least 1"},
		{"zero", q("0"), 0, "limit: must be at least 1"},
		{"above the maximum", q("501"), 0, "limit: must be at most 500"},
		{"a fraction", q("1.5"), 0, "limit: must be an integer"},
		{"not a number", q("abc"), 0, "limit: must be a number"},
		{"infinity", q("1e999"), 0, "limit: must be a number"},
		{"Infinity", q("Infinity"), 0, "limit: must be a number"},
		{"+Infinity", q("+Infinity"), 0, "limit: must be a number"},
		{"-Infinity", q("-Infinity"), 0, "limit: must be a number"},
		{"lowercase infinity is NaN", q("infinity"), 0, "limit: must be a number"},
		{"first value wins", url.Values{"limit": {"7", "9"}}, 7, ""},
	} {
		var f httpx.Fields
		got := f.QueryInt("limit", tc.q, "limit", 1, 500, 100)
		if tc.msg == "" {
			if f.Err() != nil || got != tc.want {
				t.Errorf("%s: %d, %v; want %d", tc.name, got, f.Err(), tc.want)
			}
			continue
		}
		if _, m := code(t, f.Err()); m != tc.msg {
			t.Errorf("%s: %q, want %q", tc.name, m, tc.msg)
		}
	}
}

func TestFieldsQueryDigitsIsDigitsOnlyWithAMaximumLength(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		present bool
		want    string
		msg     string
	}{
		{"", false, "", ""},
		{"123", true, "123", ""},
		{"123456789012345678", true, "123456789012345678", ""},
		{"1234567890123456789", true, "", "before: must be at most 18 digits"},
		{"", true, "", "before: must be digits only"},
		{"12a", true, "", "before: must be digits only"},
		{"-1", true, "", "before: must be digits only"},
		{"١٢٣", true, "", "before: must be digits only"}, // Arabic-Indic digits are not \d in JavaScript
	} {
		q := url.Values{}
		if tc.present {
			q.Set("before", tc.raw)
		}
		var f httpx.Fields
		got, present := f.QueryDigits("before", q, "before", 18)
		if tc.msg == "" {
			if f.Err() != nil || got != tc.want || present != tc.present {
				t.Errorf("%q: %q %v %v", tc.raw, got, present, f.Err())
			}
			continue
		}
		if _, m := code(t, f.Err()); m != tc.msg {
			t.Errorf("%q: %q, want %q", tc.raw, m, tc.msg)
		}
	}
}
