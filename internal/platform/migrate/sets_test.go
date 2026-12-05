package migrate

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"
)

func TestSetOfReadsTheShapeOfAName(t *testing.T) {
	for _, c := range []struct {
		name, set string
		ok        bool
	}{
		{"0019_oauth.sql", "core", true},
		{"ee_0001_platform.sql", "ee", true},
		{"foo.sql", "", false},
		{"EE_0001_x.sql", "", false},
		{"ee_01_x.sql", "", false},
		{"ee_0001.sql", "", false},
	} {
		set, ok := setOf(c.name)
		if set != c.set || ok != c.ok {
			t.Errorf("setOf(%q) = %q, %v; want %q, %v", c.name, set, ok, c.set, c.ok)
		}
	}
}

// The checks run before the pool is used, so a nil pool proves the database is never reached.
func TestRunRefusesAFileOutsideItsSetPattern(t *testing.T) {
	core := Set{Name: "core", Files: fstest.MapFS{}}
	ee := Set{Name: "ee", Files: fstest.MapFS{"0001_x.sql": {Data: []byte("select 1")}}}
	_, err := Run(context.Background(), nil, core, ee)
	var se *SetError
	if !errors.As(err, &se) || se.Set != "ee" || se.File != "0001_x.sql" {
		t.Fatalf("want SetError for ee/0001_x.sql, got %v", err)
	}
	other := Set{Name: "core", Files: fstest.MapFS{"ee_0001_x.sql": {Data: []byte("select 1")}}}
	if _, err := Run(context.Background(), nil, other); !errors.As(err, &se) || se.Set != "core" {
		t.Fatalf("want SetError for a core directory holding an ee file, got %v", err)
	}
}

func TestRunRefusesASecondSetOfOneName(t *testing.T) {
	core := Set{Name: "core", Files: fstest.MapFS{}}
	ee := Set{Name: "ee", Files: fstest.MapFS{}}
	var se *SetError
	if _, err := Run(context.Background(), nil, core, ee, ee); !errors.As(err, &se) || se.Set != "ee" {
		t.Fatalf("want SetError for a repeated ee, got %v", err)
	}
	if _, err := Run(context.Background(), nil, core, core); !errors.As(err, &se) {
		t.Fatalf("want SetError for a repeated core, got %v", err)
	}
	if _, err := Run(context.Background(), nil, core, Set{Name: "EE", Files: fstest.MapFS{}}); !errors.As(err, &se) {
		t.Fatalf("want SetError for a malformed name, got %v", err)
	}
}

func TestTheFirstSetIsTheCore(t *testing.T) {
	var se *SetError
	ee := Set{Name: "ee", Files: fstest.MapFS{}}
	if _, err := Run(context.Background(), nil, ee); !errors.As(err, &se) || se.Set != "ee" {
		t.Fatalf("want SetError for ee first, got %v", err)
	}
	if _, err := Run(context.Background(), nil); !errors.As(err, &se) {
		t.Fatalf("want SetError for no sets, got %v", err)
	}
}
