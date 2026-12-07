package app

import "testing"

func TestNameOptionFollowsTheCoreParser(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string // "" = ok
	}{
		{[]string{"--name", "x"}, ""},
		{[]string{"--name=x"}, ""},
		{[]string{"--name", "--foo"}, "Option '--name' argument is ambiguous.\nDid you forget to specify the option argument for '--name'?\nTo specify an option argument starting with a dash use '--name=-XYZ'."},
		{[]string{"--name"}, "Option '--name <value>' argument missing"},
		{[]string{"--name", "x", "extra"}, "expected 0 argument(s), got 1"},
		{[]string{"--name", "x", "-q"}, "Unknown option '-q'. To specify a positional argument starting with a '-', place it at the end of the command after '--', as in '-- \"-q\""},
		{[]string{}, "--name is required"},
		{[]string{"--name", ""}, "--name is required"},
	} {
		got, err := NameOption(tc.args)
		if tc.want == "" {
			if err != nil || got != "x" {
				t.Errorf("%v: got %q, %v", tc.args, got, err)
			}
			continue
		}
		if _, ok := err.(*UsageErr); !ok || err.Error() != tc.want {
			t.Errorf("%v: got %v (%T), want usage error %q", tc.args, err, err, tc.want)
		}
	}
}

func TestNoArgumentsFollowsTheCoreParser(t *testing.T) {
	if err := NoArguments(nil); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"x"}, {"--x"}, {"-a"}, {"--", "a"}} {
		if _, ok := NoArguments(args).(*UsageErr); !ok {
			t.Errorf("%v accepted", args)
		}
	}
}
