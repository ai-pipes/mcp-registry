// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "testing"

func TestParseFilterAcceptsTheEqualityFiltersOfTheIdentityProviders(t *testing.T) {
	cases := []struct {
		in   string
		want Filter
	}{
		{`userName eq "alice@example.com"`, Filter{Attr: "userName", Value: "alice@example.com"}},
		{`USERNAME EQ "Alice"`, Filter{Attr: "userName", Value: "Alice"}},
		{`externalId eq "0f3c-11"`, Filter{Attr: "externalId", Value: "0f3c-11"}},
		{`  displayName   Eq   "Engineering"  `, Filter{Attr: "displayName", Value: "Engineering"}},
		{`displayname eq "say \"hi\" \\ there"`, Filter{Attr: "displayName", Value: `say "hi" \ there`}},
		{`userName eq ""`, Filter{Attr: "userName", Value: ""}},
	}
	for _, c := range cases {
		got, err := ParseFilter(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParseFilter(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
}

func TestParseFilterRefusesEverythingElse(t *testing.T) {
	for _, in := range []string{
		"",
		"userName",
		`userName eq`,
		`userName ne "x"`,
		`userName co "x"`,
		`emails eq "x"`,
		`userName eq x`,
		`userName eq "x" and externalId eq "y"`,
		`userName eq "x`,
		`userName eq "x\n"`,
		`userName eq "x\`,
		`userName"eq "x"`,
		`userNameeq "x"`,
		`(userName eq "x")`,
	} {
		_, err := ParseFilter(in)
		wantSCIMError(t, err, ScimTypeInvalidFilter)
	}
}
