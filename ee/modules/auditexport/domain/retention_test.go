// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"reflect"
	"testing"
)

func TestParseRetention(t *testing.T) {
	ok := []struct {
		in   string
		want []Rule
	}{
		{"", nil},
		{"auth.=90", []Rule{{"auth.", 90}}},
		{" auth.=90 , token.=365 ", []Rule{{"auth.", 90}, {"token.", 365}}},
		{"a=1,b=36500", []Rule{{"a", 1}, {"b", 36500}}},
		{"a = 7", []Rule{{"a", 7}}},
	}
	for _, c := range ok {
		got, err := ParseRetention(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	bad := []struct{ in, names string }{
		{"auth.=0", "auth.=0"},
		{"auth.=36501", "auth.=36501"},
		{"=5", "=5"},
		{"auth.", "auth."},
		{"auth.=x", "auth.=x"},
		{"auth.=1,auth.=2", "auth."},
		{"a=1,,b=2", "item 2 is empty"},
		{",a=1", "item 1 is empty"},
		{"a=1,", "item 2 is empty"},
		{"a=-3", "a=-3"},
		{"a=+5", "a=+5"},
		{"a=05", "a=05"},
		{"a=0x1", "a=0x1"},
		{"a=1_0", "a=1_0"},
	}
	for _, c := range bad {
		_, err := ParseRetention(c.in)
		if err == nil || !contains(err.Error(), c.names) {
			t.Errorf("%q: want an error naming %q, got %v", c.in, c.names, err)
		}
	}
}

func TestLongestRule(t *testing.T) {
	rules := []Rule{{"auth.", 90}, {"auth.login", 30}, {"token.", 365}}
	if r, ok := LongestRule(rules, "auth.login_failed"); !ok || r.Days != 30 {
		t.Fatalf("got %v %v", r, ok)
	}
	if r, ok := LongestRule(rules, "auth.logout"); !ok || r.Days != 90 {
		t.Fatalf("got %v %v", r, ok)
	}
	if _, ok := LongestRule(rules, "server.sync"); ok {
		t.Fatal("no rule should match")
	}
	if _, ok := LongestRule(nil, "x"); ok {
		t.Fatal("no rules")
	}
}

func TestLongestRetention(t *testing.T) {
	rules := []Rule{{"auth.", 90}, {"token.", 365}}
	if d, ok := LongestRetention(rules, 0); !ok || d != 365 {
		t.Fatalf("rules only: %d %v", d, ok)
	}
	if d, ok := LongestRetention(rules, 400); !ok || d != 400 {
		t.Fatalf("rest longer: %d %v", d, ok)
	}
	if d, ok := LongestRetention(nil, 30); !ok || d != 30 {
		t.Fatalf("rest only: %d %v", d, ok)
	}
	if _, ok := LongestRetention(nil, 0); ok {
		t.Fatal("nothing is pruned: no retention")
	}
}
