package infra

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

// wrapSpy is a Wrap that counts the requests that pass through it and keeps the transport it was
// given. One spy serves one client at a time.
type wrapSpy struct {
	inner http.RoundTripper
	seen  atomic.Int32
}

func (s *wrapSpy) wrap(next http.RoundTripper) http.RoundTripper {
	s.inner = next
	return s
}

func (s *wrapSpy) RoundTrip(r *http.Request) (*http.Response, error) {
	s.seen.Add(1)
	return s.inner.RoundTrip(r)
}

// docServer is a TLS server answering with handler, and a fetcher whose dialer sends every
// connection to it (so a document URL on any host reaches it) and trusts its certificate.
func docServer(t *testing.T, handler http.HandlerFunc, timeout time.Duration) (*httptest.Server, app.ClientMetadataFetcher, *atomic.Int32) {
	t.Helper()
	return docServerWrapped(t, handler, timeout, nil)
}

func docServerWrapped(t *testing.T, handler http.HandlerFunc, timeout time.Duration, wrap func(http.RoundTripper) http.RoundTripper) (*httptest.Server, app.ClientMetadataFetcher, *atomic.Int32) {
	t.Helper()
	hits := &atomic.Int32{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	base := srv.Client().Transport.(*http.Transport).Clone()
	addr := srv.Listener.Addr().String()
	var d net.Dialer
	f := newClientMetadataFetcher(fetcherSeams{
		base: base,
		dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		},
		timeout: timeout,
		wrap:    wrap,
	})
	return srv, f, hits
}

// The test certificate names example.com: every document URL is on it.
const fetchURL = "https://example.com/oauth/client.json"

func fetchReason(t *testing.T, err error) string {
	t.Helper()
	var fe app.FetchError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want a FetchError", err)
	}
	return fe.Reason
}

func TestTheFetcherReadsAJSONDocument(t *testing.T) {
	var got *http.Request
	_, f, _ := docServer(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "max-age=600")
		_, _ = w.Write([]byte(`{"client_id":"x"}`))
	}, time.Second)
	doc, err := f.Fetch(context.Background(), fetchURL)
	if err != nil {
		t.Fatal(err)
	}
	if string(doc.Body) != `{"client_id":"x"}` || doc.CacheControl != "max-age=600" {
		t.Fatalf("doc %q %q", doc.Body, doc.CacheControl)
	}
	if got.Method != http.MethodGet || got.URL.Path != "/oauth/client.json" || got.Header.Get("Accept") != "application/json" ||
		got.Header.Get("User-Agent") != "mcp-registry" || got.Header.Get("Cookie") != "" || got.Host != "example.com" {
		t.Fatalf("request %s %s %v host %q", got.Method, got.URL, got.Header, got.Host)
	}
}

func TestTheFetcherAcceptsJSONMediaTypes(t *testing.T) {
	for _, ct := range []string{"application/json", "application/client+json", "APPLICATION/JSON"} {
		_, f, _ := docServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ct)
			_, _ = w.Write([]byte(`{}`))
		}, time.Second)
		if _, err := f.Fetch(context.Background(), fetchURL); err != nil {
			t.Errorf("%s: %v", ct, err)
		}
	}
}

func TestTheFetcherRefusesOtherMediaTypes(t *testing.T) {
	for _, ct := range []string{"text/html", "", "application/jsonx", "text/json+"} {
		_, f, _ := docServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Type"] = []string{ct}
			_, _ = w.Write([]byte(`{}`))
		}, time.Second)
		_, err := f.Fetch(context.Background(), fetchURL)
		if r := fetchReason(t, err); r != "content_type" {
			t.Errorf("%q: reason %s", ct, r)
		}
	}
}

func TestTheFetcherFollowsNoRedirect(t *testing.T) {
	spy := &wrapSpy{}
	for _, wrap := range []func(http.RoundTripper) http.RoundTripper{nil, spy.wrap} {
		_, f, hits := docServerWrapped(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				t.Error("the redirect was followed")
			}
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}, time.Second, wrap)
		_, err := f.Fetch(context.Background(), fetchURL)
		if r := fetchReason(t, err); r != "status" || hits.Load() != 1 {
			t.Fatalf("reason %s, hits %d", r, hits.Load())
		}
	}
	if n := spy.seen.Load(); n != 1 {
		t.Fatalf("%d requests through Wrap, want 1", n)
	}
}

func TestTheFetcherRefusesNon200(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusInternalServerError, http.StatusNoContent} {
		_, f, _ := docServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
		}, time.Second)
		_, err := f.Fetch(context.Background(), fetchURL)
		if r := fetchReason(t, err); r != "status" {
			t.Errorf("%d: reason %s", code, r)
		}
	}
}

func TestTheFetcherCapsTheBody(t *testing.T) {
	for size, want := range map[int]string{16 << 10: "", 16<<10 + 1: "too_large"} {
		_, f, _ := docServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(strings.Repeat(" ", size)))
		}, time.Second)
		doc, err := f.Fetch(context.Background(), fetchURL)
		switch {
		case want == "" && (err != nil || len(doc.Body) != size):
			t.Errorf("%d bytes: %v (%d read)", size, err, len(doc.Body))
		case want != "" && fetchReason(t, err) != want:
			t.Errorf("%d bytes: %v", size, err)
		}
	}
}

func TestTheFetcherTimesOut(t *testing.T) {
	release := make(chan struct{})
	_, f, _ := docServer(t, func(_ http.ResponseWriter, _ *http.Request) { <-release }, 100*time.Millisecond)
	defer close(release)
	start := time.Now()
	_, err := f.Fetch(context.Background(), fetchURL)
	if r := fetchReason(t, err); r != "timeout" || time.Since(start) > 2*time.Second {
		t.Fatalf("reason %s after %v", r, time.Since(start))
	}
}

func TestTheFetcherRefusesAnUntrustedCertificate(t *testing.T) {
	srv, _, hits := docServer(t, func(http.ResponseWriter, *http.Request) {}, time.Second)
	addr := srv.Listener.Addr().String()
	var d net.Dialer
	f := newClientMetadataFetcher(fetcherSeams{ // the system roots: the test certificate is not trusted
		base: &http.Transport{},
		dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		},
		timeout: time.Second,
	})
	_, err := f.Fetch(context.Background(), fetchURL)
	if r := fetchReason(t, err); r != "transport" || hits.Load() != 0 {
		t.Fatalf("reason %s, hits %d", r, hits.Load())
	}
}

// The production fetcher dials through netguard: a document on a loopback address is never fetched.
func TestTheProductionFetcherRefusesLoopback(t *testing.T) {
	srv, _, hits := docServer(t, func(http.ResponseWriter, *http.Request) {}, time.Second)
	spy := &wrapSpy{}
	for _, wrap := range []func(http.RoundTripper) http.RoundTripper{nil, spy.wrap} {
		_, err := NewClientMetadataFetcher(wrap).Fetch(context.Background(), srv.URL+"/c.json")
		if r := fetchReason(t, err); r != "denied_address" || hits.Load() != 0 {
			t.Fatalf("reason %s, hits %d", r, hits.Load())
		}
		_, err = NewClientMetadataFetcher(wrap).Fetch(context.Background(), "https://localhost:1/c.json")
		if r := fetchReason(t, err); r != "denied_address" {
			t.Fatalf("localhost: reason %s", r)
		}
	}
	if tr, ok := spy.inner.(*http.Transport); !ok || tr.Proxy != nil || spy.seen.Load() != 2 {
		t.Fatalf("inner transport %T, %d requests through Wrap", spy.inner, spy.seen.Load())
	}
}

func TestTheFetcherErrorsNameNoURL(t *testing.T) {
	_, f, _ := docServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("secret-body"))
	}, time.Second)
	_, err := f.Fetch(context.Background(), fetchURL+"?q=secret-query")
	for _, piece := range []string{"example.com", "client.json", "secret-body", "secret-query"} {
		if strings.Contains(err.Error(), piece) {
			t.Fatalf("error %q names %q", err, piece)
		}
	}
	if _, err := f.Fetch(context.Background(), "http://example.com/c.json"); fetchReason(t, err) != "transport" {
		t.Fatalf("an http URL: %v", err)
	}
}
