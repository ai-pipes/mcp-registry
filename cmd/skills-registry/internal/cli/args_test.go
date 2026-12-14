package cli

import (
	"errors"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var testOpts = []opt{
	{name: "copy", kind: boolOpt},
	{name: "global", short: 'g', kind: boolOpt},
	{name: "dir", kind: stringOpt},
	{name: "agent", short: 'a', kind: multiOpt},
}

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		min, max int
		want     parsed
		err      string
	}{
		{
			name: "options anywhere", args: []string{"pdf", "-a", "x", "--copy", "b"}, min: 1, max: -1,
			want: parsed{bools: map[string]bool{"copy": true}, multi: map[string][]string{"agent": {"x"}}, positionals: []string{"pdf", "b"}},
		},
		{name: "inline value", args: []string{"--dir=out"}, max: 0, want: parsed{strings: map[string]string{"dir": "out"}}},
		{name: "separate value", args: []string{"--dir", "out"}, max: 0, want: parsed{strings: map[string]string{"dir": "out"}}},
		{name: "an empty inline value", args: []string{"--dir="}, max: 0, want: parsed{strings: map[string]string{"dir": ""}}},
		{
			name: "repeated -a and --agent", args: []string{"-a", "x", "--agent", "y", "-a", "z"}, max: 0,
			want: parsed{multi: map[string][]string{"agent": {"x", "y", "z"}}},
		},
		{name: "a short bool", args: []string{"-g"}, max: 0, want: parsed{bools: map[string]bool{"global": true}}},
		{name: "-- ends options", args: []string{"--", "-g"}, min: 1, max: 1, want: parsed{positionals: []string{"-g"}}},
		{name: "a lone dash is a positional", args: []string{"-"}, max: 1, want: parsed{positionals: []string{"-"}}},
		{name: "unknown long option", args: []string{"--x"}, max: -1, err: `unknown option "--x"`},
		{name: "unknown short option", args: []string{"-x"}, max: -1, err: `unknown option "-x"`},
		{name: "unknown inline option", args: []string{"--x=1"}, max: -1, err: `unknown option "--x"`},
		{name: "missing value", args: []string{"--dir"}, max: -1, err: `option "--dir" needs a value`},
		{name: "missing short value", args: []string{"pdf", "-a"}, max: -1, err: `option "-a" needs a value`},
		{name: "a value for a bool", args: []string{"--copy=1"}, max: -1, err: `option "--copy" takes no value`},
		{name: "missing argument", args: []string{"--copy"}, min: 1, max: 1, err: "missing argument"},
		{name: "unexpected argument", args: []string{"a", "b"}, min: 1, max: 1, err: `unexpected argument "b"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArgs(tc.args, testOpts, tc.min, tc.max)
			if tc.err != "" {
				var u *usage.Error
				if !errors.As(err, &u) || u.Msg != tc.err {
					t.Fatalf("err = %#v, want usage error %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want.bools == nil {
				want.bools = map[string]bool{}
			}
			if want.strings == nil {
				want.strings = map[string]string{}
			}
			if want.multi == nil {
				want.multi = map[string][]string{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}
