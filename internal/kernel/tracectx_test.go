package kernel_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const validParent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func TestParseTraceContext(t *testing.T) {
	for _, c := range []struct {
		name, parent, state string
		ok                  bool
		wantState           string
	}{
		{"valid", validParent, "", true, ""},
		{"valid with state", validParent, "congo=t61rcWkgMzE", true, "congo=t61rcWkgMzE"},
		{"state of 512", validParent, strings.Repeat("a", 512), true, strings.Repeat("a", 512)},
		{"state of 513 dropped", validParent, strings.Repeat("a", 513), true, ""},
		{"state with a newline dropped", validParent, "a=b\nc=d", true, ""},
		{"state with a byte over 0x7e dropped", validParent, "a=\x80", true, ""},
		{"state with a tab dropped", validParent, "a=\tb", true, ""},
		{"version 01", "01-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", "", false, ""},
		{"version ff", "ff-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", "", false, ""},
		{"upper-case hex", "00-0AF7651916CD43DD8448EB211C80319C-b7ad6b7169203331-01", "", false, ""},
		{"zero trace id", "00-00000000000000000000000000000000-b7ad6b7169203331-01", "", false, ""},
		{"zero parent id", "00-0af7651916cd43dd8448eb211c80319c-0000000000000000-01", "", false, ""},
		{"too short", validParent[:54], "", false, ""},
		{"too long", validParent + "0", "", false, ""},
		{"trailing space", validParent + " ", "", false, ""},
		{"wrong separator", "00_0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", "", false, ""},
		{"non-hex flags", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-0g", "", false, ""},
		{"empty", "", "a=b", false, ""},
	} {
		tc, ok := kernel.ParseTraceContext(c.parent, c.state)
		if ok != c.ok {
			t.Errorf("%s: ok %v", c.name, ok)
			continue
		}
		if !ok {
			if tc != (kernel.TraceContext{}) {
				t.Errorf("%s: %+v", c.name, tc)
			}
			continue
		}
		if tc.Traceparent != c.parent || tc.Tracestate != c.wantState {
			t.Errorf("%s: %+v", c.name, tc)
		}
		if tc.TraceID() != "0af7651916cd43dd8448eb211c80319c" {
			t.Errorf("%s: trace id %q", c.name, tc.TraceID())
		}
	}
	if (kernel.TraceContext{}).TraceID() != "" {
		t.Fatal("zero trace id")
	}
}

func TestTraceContextRidesTheContext(t *testing.T) {
	if _, ok := kernel.TraceContextOf(context.Background()); ok {
		t.Fatal("none expected")
	}
	tc, _ := kernel.ParseTraceContext(validParent, "a=b")
	ctx := context.WithoutCancel(kernel.WithTraceContext(context.Background(), tc))
	got, ok := kernel.TraceContextOf(ctx)
	if !ok || got != tc {
		t.Fatalf("%+v %v", got, ok)
	}
	// the zero value clears it
	if _, ok := kernel.TraceContextOf(kernel.WithTraceContext(ctx, kernel.TraceContext{})); ok {
		t.Fatal("cleared expected")
	}
}
