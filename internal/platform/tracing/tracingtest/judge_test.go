package tracingtest

import (
	"encoding/base64"
	"net/url"
	"testing"
)

// The judge itself must see what it is there for: a marker in every form, and no other text.
func TestLeaksFindsAMarkerInEveryForm(t *testing.T) {
	const marker = "MARKER one/two+three"
	markers := map[string]string{"argument": marker}
	for name, text := range map[string]string{
		"plain": marker, "query": url.QueryEscape(marker), "path": url.PathEscape(marker),
		"base64 at 0": base64.StdEncoding.EncodeToString([]byte(marker + "xy")),
		"base64 at 1": base64.StdEncoding.EncodeToString([]byte("a" + marker + "xy")),
		"base64 at 2": base64.URLEncoding.EncodeToString([]byte("ab" + marker)),
	} {
		if got := Leaks([]byte("before "+text+" after"), markers); len(got) != 1 || got[0] != "argument" {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := Leaks([]byte("MARKER one"), markers); len(got) != 0 {
		t.Errorf("a clean export: %v", got)
	}
}
