package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/netguard"
)

// The fake listens on 127.0.0.1: with DenyPrivate every operation is a transport failure and the
// fake receives nothing; without it the same target works.
func TestDenyPrivateRefusesAPrivateUpstream(t *testing.T) {
	f := newFake(t)
	deny := New(Options{DenyPrivate: true})
	_, err := deny.ListTools(context.Background(), target(f))
	if ue := wantKind(t, err, kernel.UpstreamTransport); strings.Contains(ue.Error(), "127.0.0.1") {
		t.Fatalf("the error names the address: %v", ue)
	}
	_, err = callTool(context.Background(), deny, target(f), "echo", nil, json.RawMessage(`{}`))
	_ = wantKind(t, err, kernel.UpstreamTransport)
	if got := f.requests(); len(got) != 0 {
		t.Fatalf("the upstream received %d requests: %v", len(got), f.methods())
	}

	if _, err := New(Options{DenyPrivate: false}).ListTools(context.Background(), target(f)); err != nil {
		t.Fatalf("without DenyPrivate: %v", err)
	}
	if f.count("initialize") != 1 {
		t.Fatalf("requests: %v", f.methods())
	}
}

// A name is judged by the address it resolves to at connect time (the dialer's Control sees the
// resolved address), so a public-looking name of a private address, or one that resolves
// differently on the second lookup (DNS rebinding), is refused all the same.
func TestDenyPrivateJudgesTheResolvedAddressOfAName(t *testing.T) {
	f := newFake(t)
	u, err := url.Parse(f.url())
	if err != nil {
		t.Fatal(err)
	}
	u.Host = "localhost:" + u.Port()
	byName := target(f, func(tg *kernel.UpstreamTarget) { tg.URL = u.String() })
	_, err = New(Options{DenyPrivate: true}).ListTools(context.Background(), byName)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	if got := f.requests(); len(got) != 0 {
		t.Fatalf("the upstream received %d requests", len(got))
	}
}

// The transport's dialer carries the guard: the error the HTTP layer sees is netguard's.
func TestDenyPrivateDialerUsesNetguard(t *testing.T) {
	f := newFake(t)
	tr := newTransport(true)
	defer tr.CloseIdleConnections()
	client := newHTTPClient(&operation{ctx: context.Background(), cancel: func() {}, limit: mib}, tr)
	resp, err := client.Get(f.url())
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("connected to 127.0.0.1")
	}
	if !errors.Is(err, netguard.ErrDenied) {
		t.Fatalf("err = %v", err)
	}
}
