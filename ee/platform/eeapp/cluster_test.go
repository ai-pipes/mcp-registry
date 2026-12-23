// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"bytes"
	"context"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
)

func TestClusterModeIsReadExactly(t *testing.T) {
	for value, want := range map[string]int{"": 3, "off": 3, "on": 4} {
		if ext, err := Edition().Extensions(map[string]string{"CLUSTER_MODE": value}); err != nil || len(ext) != want {
			t.Errorf("CLUSTER_MODE=%q: %d extensions (%v), want %d", value, len(ext), err, want)
		}
	}
	for _, value := range []string{"On", "true", "1"} {
		if _, err := Edition().Extensions(map[string]string{"CLUSTER_MODE": value}); err == nil || err.Error() != "CLUSTER_MODE: must be on or off" {
			t.Errorf("CLUSTER_MODE=%q: %v", value, err)
		}
	}
}

// Without the feature, whatever the reason, the cluster gets one warn record and nothing else: the
// module has no other hook.
func TestTheClusterOnlyWarnsWithoutTheFeature(t *testing.T) {
	day := 24 * time.Hour
	now := time.Now()
	for name, tc := range map[string]struct {
		key  string
		warn bool
	}{
		"licensed":       {testLicence(t, now.Add(day), false, "ha"), false},
		"in its grace":   {testLicence(t, now.Add(-13*day), false, "ha"), false},
		"past its grace": {testLicence(t, now.Add(-15*day), false, "ha"), true},
		"trial ended":    {testLicence(t, now.Add(-day), true, "ha"), true},
		"no feature":     {testLicence(t, now.Add(day), false, "scim"), true},
		"no key":         {"", true},
		"a broken key":   {"mrl1.broken", true},
	} {
		ext, err := extensionsWith(map[string]string{"CLUSTER_MODE": "on", "LICENSE_KEY": tc.key}, testKeys(t))
		if err != nil || len(ext) != 4 {
			t.Fatalf("%s: %d (%v)", name, len(ext), err)
		}
		var logs bytes.Buffer
		m := ext[3](app.Runtime{Clock: kernel.SystemClock{}, Logger: slog.New(slog.NewJSONHandler(&logs, nil))}, app.Core{})
		if logs.Len() != 0 {
			t.Errorf("%s: building the module logs %s", name, logs.String())
		}
		m.FirstStart(context.Background())
		want := 0
		if tc.warn {
			want = 1
		}
		if got := strings.Count(logs.String(), `"level":"WARN","msg":"`+msgClusterNotLicensed+`"`); got != want || strings.Count(logs.String(), "\n") != want {
			t.Errorf("%s: want %d warn record, got %s", name, want, logs.String())
		}
		m.FirstStart = nil
		if !reflect.ValueOf(m).IsZero() {
			t.Errorf("%s: the module does more than warn: %+v", name, m)
		}
	}
}
