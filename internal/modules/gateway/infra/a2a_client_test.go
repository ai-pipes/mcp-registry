package infra_test

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/infra"
)

func agentCall(url string) app.AgentCall {
	return app.AgentCall{
		URL: url, Dialect: domain.A2AV1, Token: kernel.NewSecret("t-1"), Traceparent: "00-abc-def-01",
		Body: []byte(`{"jsonrpc":"2.0"}`), Timeout: 5 * time.Second, MaxResponseBytes: 1024,
	}
}

func agentServer(t *testing.T, h http.HandlerFunc) (string, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &hits
}

// agentClient allows the hosts of the test servers, which are loopback ones over http.
func agentClient(t *testing.T, urls ...string) *infra.A2AClient {
	t.Helper()
	list := ""
	for _, u := range urls {
		e, ok := kernel.ParseAgentEndpoint(u)
		if ok {
			list += e.Host + ","
		}
	}
	allowed, err := kernel.ParseAgentHosts(list)
	if err != nil {
		t.Fatal(err)
	}
	return infra.NewA2AClient(infra.A2AClientConfig{AllowedHosts: allowed})
}

func upstreamKind(t *testing.T, err error) kernel.UpstreamErrorKind {
	t.Helper()
	var ue *kernel.UpstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("not an upstream error: %v", err)
	}
	return ue.Kind
}

func TestA2AClientSendsHeaders(t *testing.T) {
	var method, body string
	var header http.Header
	url, _ := agentServer(t, func(w http.ResponseWriter, r *http.Request) {
		method, header = r.Method, r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = io.WriteString(w, `{"result":{}}`)
	})
	got, err := agentClient(t, url).Call(context.Background(), agentCall(url))
	if err != nil || string(got) != `{"result":{}}` {
		t.Fatalf("got %q %v", got, err)
	}
	if method != http.MethodPost || body != `{"jsonrpc":"2.0"}` {
		t.Errorf("%s %s", method, body)
	}
	for name, want := range map[string]string{
		"Content-Type": "application/json", "Accept": "application/json", "Authorization": "Bearer t-1",
		"Traceparent": "00-abc-def-01", "A2a-Version": "1.0",
	} {
		if header.Get(name) != want {
			t.Errorf("%s: got %q", name, header.Get(name))
		}
	}
}

func TestA2AClientV03HasNoVersionHeader(t *testing.T) {
	var version []string
	url, _ := agentServer(t, func(_ http.ResponseWriter, r *http.Request) { version = r.Header.Values("A2A-Version") })
	c := agentCall(url)
	c.Dialect = domain.A2AV03
	if _, err := agentClient(t, url).Call(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(version) != 0 {
		t.Errorf("A2A-Version %v", version)
	}
}

func TestA2AClientUnauthorized(t *testing.T) {
	url, _ := agentServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	_, err := agentClient(t, url).Call(context.Background(), agentCall(url))
	if k := upstreamKind(t, err); k != kernel.UpstreamUnauthorized {
		t.Fatal(k)
	}
}

func TestA2AClientNoRedirects(t *testing.T) {
	other, hits := agentServer(t, func(http.ResponseWriter, *http.Request) {})
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		url, _ := agentServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other, status) })
		_, err := agentClient(t, url, other).Call(context.Background(), agentCall(url))
		if k := upstreamKind(t, err); k != kernel.UpstreamTransport {
			t.Fatal(k)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
}

func TestA2AClientTooLarge(t *testing.T) {
	url, _ := agentServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("x", 11)) })
	c := agentCall(url)
	c.MaxResponseBytes = 10
	_, err := agentClient(t, url).Call(context.Background(), c)
	if k := upstreamKind(t, err); k != kernel.UpstreamTooLarge {
		t.Fatal(k)
	}
	c.MaxResponseBytes = 11
	if got, err := agentClient(t, url).Call(context.Background(), c); err != nil || len(got) != 11 {
		t.Fatalf("at the limit: %q %v", got, err)
	}
}

func TestA2AClientTimeout(t *testing.T) {
	// Before the headers and in the middle of the body.
	for _, headers := range []bool{false, true} {
		release := make(chan struct{})
		url, _ := agentServer(t, func(w http.ResponseWriter, _ *http.Request) {
			if headers {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
			}
			<-release
		})
		c := agentCall(url)
		c.Timeout = 50 * time.Millisecond
		_, err := agentClient(t, url).Call(context.Background(), c)
		close(release)
		if k := upstreamKind(t, err); k != kernel.UpstreamTimeout {
			t.Fatal(headers, k)
		}
	}
}

// A card gives the address: unless the administrator named the host, it goes over https to a
// public address or nothing is sent.
func TestA2AClientGuardsWhatIsNotAllowed(t *testing.T) {
	var conns atomic.Int32
	server := func(tls bool) string {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
			if s == http.StateNew {
				conns.Add(1)
			}
		}
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		if tls {
			srv.StartTLS()
		} else {
			srv.Start()
		}
		t.Cleanup(srv.Close)
		return srv.URL
	}
	plain, secure := server(false), server(true)
	_, port, err := net.SplitHostPort(strings.TrimPrefix(secure, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	other := agentClient(t, "https://agent.example.com")
	for _, url := range []string{plain, secure, "https://localhost:" + port} {
		_, err := other.Call(context.Background(), agentCall(url))
		if k := upstreamKind(t, err); k != kernel.UpstreamTransport {
			t.Fatal(url, k)
		}
	}
	if conns.Load() != 0 {
		t.Fatalf("%d connections to what was not allowed", conns.Load())
	}
	// Named by the administrator: the connection is opened (the test certificate is then refused).
	_, _ = agentClient(t, secure).Call(context.Background(), agentCall(secure))
	if conns.Load() == 0 {
		t.Fatal("an allowed host was not dialled")
	}
}

// Userinfo is refused even on an allowed host.
func TestA2AClientRefusesUserinfo(t *testing.T) {
	url, hits := agentServer(t, func(http.ResponseWriter, *http.Request) {})
	_, err := agentClient(t, url).Call(context.Background(), agentCall(strings.Replace(url, "://", "://user:pw@", 1)))
	if k := upstreamKind(t, err); k != kernel.UpstreamTransport || hits.Load() != 0 {
		t.Fatal(k, hits.Load())
	}
}

func TestA2AClientErrorKeepsNoBody(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound} {
		url, _ := agentServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":1,"message":"internal-host-name"}}`)
		})
		body, err := agentClient(t, url).Call(context.Background(), agentCall(url))
		var ue *kernel.UpstreamError
		if !errors.As(err, &ue) || body != nil {
			t.Fatalf("%q %v", body, err)
		}
		if ue.Kind != kernel.UpstreamRejected || ue.Rejection == nil || *ue.Rejection != (kernel.UpstreamRejection{Code: status}) {
			t.Errorf("%d: %s %+v", status, ue.Kind, ue.Rejection)
		}
		if strings.Contains(err.Error(), "internal-host-name") {
			t.Errorf("error text: %v", err)
		}
	}
}

func TestA2AClientUnreachable(t *testing.T) {
	for _, url := range []string{"http://" + "localhost:1", "://bad"} {
		_, err := agentClient(t, url).Call(context.Background(), agentCall(url))
		if k := upstreamKind(t, err); k != kernel.UpstreamTransport {
			t.Fatal(k)
		}
		if strings.Contains(err.Error(), "localhost") {
			t.Errorf("error text names the address: %v", err)
		}
	}
}

// A server error and "too many requests" say nothing of the request: they are no rejection.
func TestA2AClientTransientStatus(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		url, _ := agentServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		_, err := agentClient(t, url).Call(context.Background(), agentCall(url))
		var ue *kernel.UpstreamError
		if !errors.As(err, &ue) || ue.Kind != kernel.UpstreamTransport || ue.Rejection != nil {
			t.Errorf("%d: %+v", status, err)
		}
	}
}

func TestA2AClientRefusesWhatItCannotSend(t *testing.T) {
	url, hits := agentServer(t, func(http.ResponseWriter, *http.Request) {})
	for name, mutate := range map[string]func(*app.AgentCall){
		"no body":    func(c *app.AgentCall) { c.Body = nil },
		"no timeout": func(c *app.AgentCall) { c.Timeout = 0 },
		"no limit":   func(c *app.AgentCall) { c.MaxResponseBytes = 0 },
	} {
		c := agentCall(url)
		mutate(&c)
		_, err := agentClient(t, url).Call(context.Background(), c)
		if k := upstreamKind(t, err); k != kernel.UpstreamTransport {
			t.Errorf("%s: %s", name, k)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests sent", hits.Load())
	}
}

func TestA2AClientNoEmptyTraceparent(t *testing.T) {
	var sent []string
	url, _ := agentServer(t, func(_ http.ResponseWriter, r *http.Request) { sent = r.Header.Values("Traceparent") })
	c := agentCall(url)
	c.Traceparent = ""
	if _, err := agentClient(t, url).Call(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 0 {
		t.Errorf("traceparent %q", sent)
	}
}
