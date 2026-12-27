package entry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/app"
)

// version and core are what a binary's main hands to Run.
const version = "9.9.9-test"

var core = Edition{Name: "core", Version: version}

func TestVersionFlagPrintsVersionAndExitsZero(t *testing.T) {
	var out bytes.Buffer
	code := Run(context.Background(), core, []string{"--version"}, nil, strings.NewReader(""), &out, io.Discard)
	if code != 0 || out.String() != version+"\n" {
		t.Fatalf("code=%d out=%q want %q", code, out.String(), version)
	}
}

// validEnv passes the configuration check; the database address is unreachable.
var validEnv = map[string]string{
	"DATABASE_URL": "postgres://u@127.0.0.1:1/db",
	"PUBLIC_URL":   "http://localhost:3000",
	"SECRETS_KEY":  "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
}

// Like v1.0.1:apps/server/src/platform/cli.ts, a command is looked up after the migrations: with the database unreachable the
// run is an operation failure (exit 1, no usage), whatever the command is called. The unknown
// command with a database (exit 2) is in main_int_test.go.
func TestACommandNeedsTheDatabaseFirst(t *testing.T) {
	var errOut, out bytes.Buffer
	code := Run(context.Background(), core, []string{"anything"}, validEnv, strings.NewReader(""), &out, &errOut)
	if code != 1 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "error: cannot connect to the database") || strings.Contains(errOut.String(), "Usage:") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}

// The configuration is read first: a bare environment is a configuration error, not usage.
func TestUnknownCommandWithBareEnvironmentReportsTheConfiguration(t *testing.T) {
	var errOut, out bytes.Buffer
	code := Run(context.Background(), core, []string{"version"}, nil, strings.NewReader(""), &out, &errOut)
	if code != 1 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "Invalid configuration:\n") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	if strings.Contains(errOut.String(), "unknown command") {
		t.Fatal("the command was looked at before the configuration")
	}
}

// Browsers still send the names a zone had before it was renamed.
func TestOldNamesOfTimeZonesAreKnown(t *testing.T) {
	for old, now := range map[string]string{"Asia/Calcutta": "Asia/Kolkata", "Europe/Kiev": "Europe/Kyiv", "US/Eastern": "America/New_York"} {
		at := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
		var offsets [2]int
		for i, name := range []string{old, now} {
			zone, err := time.LoadLocation(name)
			if err != nil {
				t.Fatal(err)
			}
			_, offsets[i] = at.In(zone).Zone()
		}
		if offsets[0] != offsets[1] {
			t.Errorf("%s and %s differ: %v", old, now, offsets)
		}
	}
}

func TestVersionNeedsNoConfiguration(t *testing.T) {
	var out bytes.Buffer
	if code := Run(context.Background(), core, []string{"--version"}, nil, strings.NewReader(""), &out, io.Discard); code != 0 || out.String() != version+"\n" {
		t.Fatalf("code=%d out=%q", code, out.String())
	}
}

// compat: TestConfigRefused: the report on stderr, exit 1, nothing on stdout.
func TestBadConfigurationExitsOneWithReportOnStderr(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), core, nil, map[string]string{"PORT": "99999"}, strings.NewReader(""), &out, &errOut)
	if code != 1 || out.Len() != 0 {
		t.Fatalf("code=%d stdout=%q", code, out.String())
	}
	got := errOut.String()
	if !strings.HasPrefix(got, "Invalid configuration:\n") || !strings.HasSuffix(got, "\n") {
		t.Fatalf("stderr=%q", got)
	}
	for _, name := range []string{"PORT", "DATABASE_URL", "SECRETS_KEY", "PUBLIC_URL"} {
		if !strings.Contains(got, "  "+name+": ") {
			t.Errorf("the report does not name %s: %q", name, got)
		}
	}
	if strings.Contains(got, "99999") {
		t.Errorf("the report quotes a value: %q", got)
	}
}

func TestEnvironIsAMap(t *testing.T) {
	env := environ([]string{"A=1", "B=x=y", "C=", "noequals"})
	if env["A"] != "1" || env["B"] != "x=y" || env["C"] != "" || len(env) != 3 {
		t.Fatalf("%v", env)
	}
}

// A second signal neither changes the cause nor ends the pump.
func TestOnlyTheFirstSignalCounts(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigs := make(chan os.Signal, 2)
	done := make(chan struct{})
	go func() { watchSignals(sigs, cancel); close(done) }()
	sigs <- syscall.SIGINT
	sigs <- syscall.SIGTERM
	close(sigs)
	<-done
	if cause := context.Cause(ctx); cause != app.Signal("SIGINT") {
		t.Fatalf("cause %v", cause)
	}
}

// An edition's settings are configuration: an error of Extensions is reported as one, exit 1,
// before the database is reached; Extensions sees the environment and runs after config.Load.
func TestAnEditionsExtensionErrorIsAConfigurationError(t *testing.T) {
	var seen map[string]string
	ed := Edition{Name: "ee", Version: version, Extensions: func(env map[string]string) ([]app.Extension, error) {
		seen = env
		return nil, errors.New("LICENSE_KEY: malformed")
	}}
	var out, errOut bytes.Buffer
	code := Run(context.Background(), ed, nil, validEnv, strings.NewReader(""), &out, &errOut)
	if code != 1 || out.Len() != 0 || errOut.String() != "Invalid configuration:\n  LICENSE_KEY: malformed\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	if seen["PUBLIC_URL"] != validEnv["PUBLIC_URL"] {
		t.Fatalf("Extensions got %v", seen)
	}

	// A broken configuration is reported first; the edition is not asked.
	seen, errOut = nil, bytes.Buffer{}
	if code := Run(context.Background(), ed, []string{"anything"}, nil, strings.NewReader(""), &out, &errOut); code != 1 || seen != nil || strings.Contains(errOut.String(), "LICENSE_KEY") {
		t.Fatalf("code=%d asked=%v stderr=%q", code, seen != nil, errOut.String())
	}
}

// help, --help and -h print the usage of every command, the edition's included, on stdout and exit
// 0 before the configuration (decided cli-own-usage): no database, no variable needed.
func TestHelpPrintsEveryCommandWithoutConfiguration(t *testing.T) {
	ed := Edition{Name: "ee", Version: version, Extensions: func(env map[string]string) ([]app.Extension, error) {
		if len(env) != 0 {
			t.Errorf("help handed the edition the environment: %v", env)
		}
		return []app.Extension{func(app.Runtime, app.Core) app.Module {
			return app.Module{Commands: []app.CLICommand{{Name: "license", Usage: "  license\n      Show the licence.\n"}}}
		}}, nil
	}}
	bad := map[string]string{"PORT": "99999", "LICENSE_KEY_FILE": "/nonexistent"}
	for _, arg := range []string{"help", "--help", "-h"} {
		for _, e := range []Edition{core, ed} {
			var out, errOut bytes.Buffer
			code := Run(context.Background(), e, []string{arg}, bad, strings.NewReader(""), &out, &errOut)
			if code != 0 || errOut.Len() != 0 || !strings.HasPrefix(out.String(), "Usage: mcp-registry <command>\n") {
				t.Fatalf("%s (%s): code=%d stdout=%q stderr=%q", arg, e.Name, code, out.String(), errOut.String())
			}
			for _, c := range []string{"create-user", "create-token", "rotate-token", "login-link", "create-service-account", "create-server", "sync", "reindex", "rotate-secrets-key", "reset-key-check"} {
				if !strings.Contains(out.String(), "\n  "+c+" ") && !strings.Contains(out.String(), "\n  "+c+"\n") {
					t.Errorf("%s (%s): the usage does not name %s", arg, e.Name, c)
				}
			}
			if hasLicense := strings.Contains(out.String(), "\n  license\n"); hasLicense != (e.Name == "ee") {
				t.Errorf("%s (%s): the edition's command listed = %v", arg, e.Name, hasLicense)
			}
		}
	}
}

// EXPECT_EDITION: the wrong image is a configuration error, exit 1, for the server and a command
// alike, before the edition's extensions and the (unreachable) database.
func TestTheExpectedEditionIsJudgedBeforeTheDatabase(t *testing.T) {
	expect := func(v string) map[string]string {
		env := maps.Clone(validEnv)
		env["EXPECT_EDITION"] = v
		return env
	}
	for _, args := range [][]string{nil, {"migrate"}} {
		var out, errOut bytes.Buffer
		code := Run(context.Background(), core, args, expect("ee"), strings.NewReader(""), &out, &errOut)
		want := "Invalid configuration:\n  EXPECT_EDITION: ee is expected, but this is the core edition: check the image name\n"
		if code != 1 || out.Len() != 0 || errOut.String() != want {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", args, code, out.String(), errOut.String())
		}
	}
	for _, v := range []string{"core", ""} {
		var errOut bytes.Buffer
		if code := Run(context.Background(), core, []string{"migrate"}, expect(v), strings.NewReader(""), io.Discard, &errOut); code != 1 || !strings.HasPrefix(errOut.String(), "error: cannot connect to the database") {
			t.Fatalf("%q: code=%d stderr=%q", v, code, errOut.String())
		}
	}
}
