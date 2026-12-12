//go:build compat

package fakes_test

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
)

const rpcListen = `{"jsonrpc":"2.0","id":9,"method":"subscriptions/listen","params":{"notifications":{"toolsListChanged":true},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`

func toolsCaps(t *testing.T, u *fakes.Upstream) map[string]any {
	t.Helper()
	_, _, body := send(t, "POST", u.URL, rpcInit, mcpHeaders...)
	res, _ := rpcAnswer(t, body)["result"].(map[string]any)
	caps, _ := res["capabilities"].(map[string]any)
	tools, _ := caps["tools"].(map[string]any)
	return tools
}

func TestUpstreamAnnouncesListChangedOnlyWhenAsked(t *testing.T) {
	plain := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	if tools := toolsCaps(t, plain); tools == nil || tools["listChanged"] != nil {
		t.Fatalf("without the option: %v", tools)
	}
	if status, _, _ := send(t, "GET", plain.URL, "", "Accept: text/event-stream"); status == 200 {
		t.Fatal("a GET stream without the option")
	}
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo"), ListChanged: true})
	if tools := toolsCaps(t, u); tools["listChanged"] != true {
		t.Fatalf("with the option: %v", tools)
	}
}

// openStream starts a request whose answer is an event stream and returns its data lines.
func openStream(t *testing.T, method, url, body string, hdr ...string) <-chan string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hdr {
		k, v, _ := strings.Cut(h, ": ")
		req.Header.Set(k, v)
	}
	c := &http.Client{Transport: localClient().Transport}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%s: %d %s", method, resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := make(chan string, 16)
	go func() {
		defer func() { _ = resp.Body.Close() }()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				lines <- d
			}
		}
	}()
	return lines
}

func nextLine(t *testing.T, lines <-chan string) string {
	t.Helper()
	select {
	case l := <-lines:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return ""
	}
}

func awaitStreams(t *testing.T, u *fakes.Upstream, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for u.Streams() != n {
		if time.Now().After(deadline) {
			t.Fatalf("%d streams, want %d", u.Streams(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestUpstreamServesChangeStreams(t *testing.T) {
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo"), ListChanged: true})
	listen := openStream(t, "POST", u.URL, rpcListen, modern("subscriptions/listen")...)
	ack := rpcAnswer(t, nextLine(t, listen))
	params, _ := ack["params"].(map[string]any)
	filter, _ := params["notifications"].(map[string]any)
	meta, _ := params["_meta"].(map[string]any)
	if !strings.HasSuffix(ack["method"].(string), "/acknowledged") || filter["toolsListChanged"] != true || meta["io.modelcontextprotocol/subscriptionId"] != float64(9) {
		t.Fatalf("acknowledgment: %v", ack)
	}
	get := openStream(t, "GET", u.URL, "", "Accept: text/event-stream")
	awaitStreams(t, u, 2)
	u.NotifyToolsChanged()
	for _, lines := range []<-chan string{listen, get} {
		if m := rpcAnswer(t, nextLine(t, lines)); m["method"] != "notifications/tools/list_changed" {
			t.Fatalf("notification: %v", m)
		}
	}
	// a legacy-only upstream refuses the modern listen like any modern request
	legacy := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo"), ListChanged: true, Era: fakes.EraLegacyOnly})
	if status, _, _ := send(t, "POST", legacy.URL, rpcListen, modern("subscriptions/listen")...); status != 400 {
		t.Fatalf("legacy-only listen: %d", status)
	}
}
