package domain_test

import (
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func TestCanonicalJSONMatchesRFC8785Fixtures(t *testing.T) {
	cases := []struct{ in, want string }{
		// RFC 8785 appendix B and section 3.2.2.3 numbers
		{
			`[1e30, 4.50, 0.002, 1e-7, -0, 1E+21, 1e20, 123456789012345680000, 0.000001, 9007199254740993]`,
			`[1e+30,4.5,0.002,1e-7,0,1e+21,100000000000000000000,123456789012345680000,0.000001,9007199254740992]`,
		},
		// member order by UTF-16 code units (RFC 8785 section 3.2.3)
		{
			`{"\u20ac":"Euro Sign","\r":"Carriage Return","\ufb33":"Hebrew Letter Dalet With Dagesh","1":"One","\ud83d\ude00":"Emoji: Grinning Face","\u0080":"Control","\u00f6":"Latin Small Letter O With Diaeresis"}`,
			"{\"\\r\":\"Carriage Return\",\"1\":\"One\",\"\u0080\":\"Control\",\"\u00f6\":\"Latin Small Letter O With Diaeresis\",\"\u20ac\":\"Euro Sign\",\"\U0001F600\":\"Emoji: Grinning Face\",\"\ufb33\":\"Hebrew Letter Dalet With Dagesh\"}",
		},
		// strings: only the quote, the backslash and control characters escaped; U+2028 raw
		{"\"a\\u2028b\\u001f\\\"\\\\\\/<>&\\t\"", "\"a\u2028b\\u001f\\\"\\\\/<>&\\t\""},
		// whitespace removed, nested, literals, last duplicate wins
		{` { "b" : [ true , null , { "z":1, "a" : 2.0 } ], "a": "x", "a": "y" } `, `{"a":"y","b":[true,null,{"a":2,"z":1}]}`},
	}
	for _, c := range cases {
		got, err := domain.CanonicalJSON([]byte(c.in))
		if err != nil || string(got) != c.want {
			t.Errorf("CanonicalJSON(%s)\n got %s (%v)\nwant %s", c.in, got, err, c.want)
		}
	}
}

func TestCanonicalJSONRefusals(t *testing.T) {
	for _, in := range []string{
		``, `{`, `1e400`, `-1e999`, `{} {}`, `[1,]`,
		// lone surrogates (RFC 8785 refuses them; Go would read each as U+FFFD)
		`"\ud800"`, `"\udc00"`, `"a\ud83dx"`, `"\ud83d\u0041"`, `{"\udfff":1}`, `["\ud800"]`, `"\uD800\uD800"`,
		// invalid UTF-8
		"\"\xff\"", "\"\xed\xa0\x80\"",
	} {
		if _, err := domain.CanonicalJSON([]byte(in)); !errors.Is(err, domain.ErrNotCanonicalizable) {
			t.Errorf("CanonicalJSON(%q): %v, want ErrNotCanonicalizable", in, err)
		}
	}
}

// A paired surrogate escape and a literal U+FFFD are canonical and stay apart.
func TestCanonicalJSONKeepsPairsAndTheReplacementCharacter(t *testing.T) {
	for in, want := range map[string]string{
		`"\ud83d\ude00"`:         "\"\U0001F600\"",
		`"\uD83D\uDE00x"`:        "\"\U0001F600x\"",
		`"\ufffd"`:               "\"\uFFFD\"",
		`"\\ud800"`:              `"\\ud800"`, // an escaped backslash, not an escape
		`"\u0041\"\ud83d\ude00"`: "\"A\\\"\U0001F600\"",
	} {
		got, err := domain.CanonicalJSON([]byte(in))
		if err != nil || string(got) != want {
			t.Errorf("CanonicalJSON(%s) = %s, %v; want %s", in, got, err, want)
		}
	}
}

func TestCanonicalJSONIgnoresSpelling(t *testing.T) {
	a, _ := domain.CanonicalJSON([]byte(`{"b":1,"a":[2.0,"\u0041"]}`))
	b, _ := domain.CanonicalJSON([]byte(`{"a":[2,"A"],"b":1.00e0}`))
	if string(a) != string(b) {
		t.Fatalf("%s != %s", a, b)
	}
}
