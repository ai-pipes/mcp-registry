// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// SCIM and SCIM_GROUP_NAME are read exactly (empty is the default); another value is a
// configuration error naming the variable, reported like LICENSE_KEY_FILE's.
func TestSCIMSettings(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want scimSettings
	}{
		{nil, scimSettings{groupName: "displayName"}},
		{map[string]string{"SCIM": "", "SCIM_GROUP_NAME": ""}, scimSettings{groupName: "displayName"}},
		{map[string]string{"SCIM": "off"}, scimSettings{groupName: "displayName"}},
		{map[string]string{"SCIM": "on"}, scimSettings{on: true, groupName: "displayName"}},
		{map[string]string{"SCIM": "on", "SCIM_GROUP_NAME": "externalId"}, scimSettings{on: true, groupName: "externalId"}},
		{map[string]string{"SCIM_GROUP_NAME": "displayName"}, scimSettings{groupName: "displayName"}},
	} {
		got, err := scimSettingsOf(tc.env)
		if err != nil || got != tc.want {
			t.Errorf("%v: %+v (%v)", tc.env, got, err)
		}
	}
	for env, want := range map[string]string{
		"SCIM=On":               "SCIM: must be on or off",
		"SCIM=true":             "SCIM: must be on or off",
		"SCIM_GROUP_NAME=id":    "SCIM_GROUP_NAME: must be displayName or externalId",
		"SCIM_GROUP_NAME=EXTER": "SCIM_GROUP_NAME: must be displayName or externalId",
	} {
		name, value, _ := strings.Cut(env, "=")
		e := map[string]string{name: value}
		if _, err := scimSettingsOf(e); err == nil || err.Error() != want {
			t.Errorf("%s: %v", env, err)
		}
		if _, err := Edition().Extensions(e); err == nil || err.Error() != want {
			t.Errorf("Extensions %s: %v", env, err)
		}
	}
}

// The scim module is there whatever SCIM says, after the licence's: with SCIM off it carries
// only the token commands, so an operator can create the token before turning SCIM on.
func TestTheSCIMModuleIsAlwaysThere(t *testing.T) {
	for _, v := range []string{"", "off", "on"} {
		if ext, err := Edition().Extensions(map[string]string{"SCIM": v}); err != nil || len(ext) != 3 {
			t.Fatalf("SCIM=%q: %d (%v)", v, len(ext), err)
		}
	}
}

// buildSCIM builds the scim module of SCIM=on with the licence key over a fresh identity service.
func buildSCIM(t *testing.T, key string, logs io.Writer) (app.Module, *identity.Service) {
	t.Helper()
	return buildSCIMWith(t, map[string]string{"SCIM": "on"}, key, logs)
}

// buildSCIMWith builds the scim module of env with the licence key over a fresh identity service.
func buildSCIMWith(t *testing.T, env map[string]string, key string, logs io.Writer) (app.Module, *identity.Service) {
	t.Helper()
	if key != "" {
		env["LICENSE_KEY"] = key
	}
	ext, err := extensionsWith(env, testKeys(t))
	if err != nil || len(ext) != 3 {
		t.Fatalf("%d (%v)", len(ext), err)
	}
	id := identity.New(idapp.Deps{DirectoryMode: &idapp.DirectoryMode{}}, identity.Options{})
	rt := app.Runtime{
		Config: config.Config{PublicURL: "https://gw.example.com"}, Clock: kernel.SystemClock{}, Metrics: kernel.NoMetrics,
		Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	}
	return ext[1](rt, app.Core{Identity: id}), id
}

// SCIM=off (or unset), whatever the licence: the three token commands and the pool's closer only;
// no route, no reserved path, directory mode off and no record.
func TestSCIMOffHasOnlyTheTokenCommands(t *testing.T) {
	for name, key := range map[string]string{
		"no key": "",
		"scim":   testLicence(t, time.Now().Add(time.Hour), false, "scim"),
	} {
		for _, v := range []string{"", "off"} {
			var logs bytes.Buffer
			m, id := buildSCIMWith(t, map[string]string{"SCIM": v}, key, &logs)
			if len(m.Routes) != 0 || len(m.Prefixes) != 0 || len(m.Reserved) != 0 || id.DirectoryModeOn() {
				t.Errorf("%s SCIM=%q: routes %d prefixes %d reserved %v directory mode %v", name, v, len(m.Routes), len(m.Prefixes), m.Reserved, id.DirectoryModeOn())
			}
			if got := commandNames(m); !slices.Equal(got, []string{"create-scim-token", "list-scim-tokens", "revoke-scim-token"}) || len(m.Closers) != 1 {
				t.Errorf("%s SCIM=%q: commands %v closers %d", name, v, got, len(m.Closers))
			}
			if m.BeforeServing != nil || m.FirstStart != nil || len(m.Jobs) != 0 {
				t.Errorf("%s SCIM=%q: a hook", name, v)
			}
			if err := m.Closers[0](context.Background()); err != nil {
				t.Errorf("closing a pool never opened: %v", err)
			}
			if logs.Len() != 0 {
				t.Errorf("%s SCIM=%q: %s", name, v, logs.String())
			}
		}
	}
}

func commandNames(m app.Module) []string {
	var names []string
	for _, c := range m.Commands {
		names = append(names, c.Name)
	}
	return names
}

// A licence allowing scim at the start, or a paid one that lapsed before it: the routes under /scim/v2 behind the licence and token
// guards, /scim kept from the web UI, the three token commands, directory mode on, and the
// module's own pool closed with it. Nothing is opened while building.
func TestSCIMWithTheFeature(t *testing.T) {
	for name, exp := range map[string]time.Time{
		"valid": time.Now().Add(time.Hour), "paid, lapsed a year ago": time.Now().Add(-365 * 24 * time.Hour),
	} {
		t.Run(name, func(t *testing.T) { scimIsWhole(t, testLicence(t, exp, false, "scim")) })
	}
}

func scimIsWhole(t *testing.T, key string) {
	t.Helper()
	m, id := buildSCIM(t, key, io.Discard)
	if len(m.Routes) != 6+6+5 || len(m.Prefixes) != 1 || m.Prefixes[0].Path != "/scim/v2" || len(m.Prefixes[0].Middleware) != 2 {
		t.Errorf("routes %d prefixes %+v", len(m.Routes), m.Prefixes)
	}
	if !slices.Equal(m.Reserved, []string{"/scim"}) || !id.DirectoryModeOn() {
		t.Errorf("reserved %v directory mode %v", m.Reserved, id.DirectoryModeOn())
	}
	if got := commandNames(m); !slices.Equal(got, []string{"create-scim-token", "list-scim-tokens", "revoke-scim-token"}) {
		t.Errorf("commands %v", got)
	}
	if len(m.Closers) != 1 || m.BeforeServing != nil {
		t.Fatalf("closers %d", len(m.Closers))
	}
	if err := m.Closers[0](context.Background()); err != nil {
		t.Errorf("closing a pool never opened: %v", err)
	}
}

// SCIM=on without the feature (no key, a licence without scim, a trial that ended before the start): the
// token commands only, no route and no reserved path, directory mode off, and one warn record
// when the server prepares to serve.
func TestSCIMWithoutTheFeature(t *testing.T) {
	for name, key := range map[string]string{
		"no key":        "",
		"other feature": testLicence(t, time.Now().Add(time.Hour), false, "audit-export"),
		"trial ended":   testLicence(t, time.Now().Add(-time.Hour), true, "scim"),
	} {
		var logs bytes.Buffer
		m, id := buildSCIM(t, key, &logs)
		if len(m.Routes) != 0 || len(m.Prefixes) != 0 || len(m.Reserved) != 0 || id.DirectoryModeOn() {
			t.Errorf("%s: routes %d prefixes %d reserved %v directory mode %v", name, len(m.Routes), len(m.Prefixes), m.Reserved, id.DirectoryModeOn())
		}
		if got := commandNames(m); len(got) != 3 || len(m.Closers) != 1 {
			t.Errorf("%s: commands %v closers %d", name, got, len(m.Closers))
		}
		if m.BeforeServing == nil {
			t.Fatalf("%s: no warn record", name)
		}
		m.BeforeServing(context.Background())
		if got := logs.String(); strings.Count(got, `"level":"WARN"`) != 1 ||
			!strings.Contains(got, `"msg":"scim: the licence does not include scim; /scim/v2 is off"`) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// The token commands' arguments: --name (as --name v or --name=v) for create and revoke, nothing
// for list; anything else is a usage error (exit 2).
func TestSCIMTokenCommandArguments(t *testing.T) {
	m, _ := buildSCIM(t, "", io.Discard)
	cmds := map[string]app.CLICommand{}
	for _, c := range m.Commands {
		cmds[c.Name] = c
		if c.Guard != app.GuardWarn || !strings.Contains(c.Usage, c.Name) {
			t.Errorf("%s: guard %v usage %q", c.Name, c.Guard, c.Usage)
		}
	}
	cio := app.CLIIO{Stdout: io.Discard, Stderr: io.Discard}
	for _, tc := range []struct {
		cmd  string
		args []string
		want string
	}{
		// The texts are the core parser's (app.NameOption, app.NoArguments, tested there); here
		// only that each command refuses through it.
		{"create-scim-token", nil, "--name is required"},
		{"revoke-scim-token", []string{"--name", "-x"}, "Option '--name' argument is ambiguous."},
		{"list-scim-tokens", []string{"x"}, "expected 0 argument(s), got 1"},
	} {
		err := cmds[tc.cmd].Run(context.Background(), cio, tc.args)
		var usage *app.UsageErr
		if !errors.As(err, &usage) || !strings.HasPrefix(usage.Msg, tc.want) {
			t.Errorf("%s %v: %v", tc.cmd, tc.args, err)
		}
	}
}
