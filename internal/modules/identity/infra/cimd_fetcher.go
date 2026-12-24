package infra

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/netguard"
)

// The fetcher of client ID metadata documents: the one outbound request of identity whose address an
// anonymous caller chooses (GET /oauth/authorize?client_id=<URL>). It always dials through netguard
// (loopback, private, link-local and the other denied ranges are refused at connect time, after
// name resolution), whatever UPSTREAM_DENY_PRIVATE says; it uses no proxy from the environment,
// follows no redirect, sends no cookie, reads at most 16 KiB of JSON and gives up after 5 s.
const (
	metadataFetchTimeout = 5 * time.Second
	metadataMaxBody      = 16 << 10
	metadataUserAgent    = "mcp-registry"
)

// fetcherSeams are what a test replaces: the base transport (its TLS roots), the dial function and
// the time bound. NewClientMetadataFetcher sets the production values; nothing else may.
// wrap is that constructor's parameter.
type fetcherSeams struct {
	base    *http.Transport
	dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	timeout time.Duration
	wrap    func(http.RoundTripper) http.RoundTripper
}

type metadataFetcher struct{ client *http.Client }

// NewClientMetadataFetcher is the production fetcher: netguard's dialer, the system roots, 5 s.
// wrap is optional: it goes around the finished transport (tracing).
func NewClientMetadataFetcher(wrap func(http.RoundTripper) http.RoundTripper) app.ClientMetadataFetcher {
	return newClientMetadataFetcher(fetcherSeams{
		base:    &http.Transport{TLSHandshakeTimeout: metadataFetchTimeout},
		dial:    netguard.Dialer(metadataFetchTimeout, 30*time.Second).DialContext,
		timeout: metadataFetchTimeout,
		wrap:    wrap,
	})
}

func newClientMetadataFetcher(s fetcherSeams) *metadataFetcher {
	t := s.base.Clone()
	t.Proxy = nil
	t.DialContext = s.dial
	t.DialTLSContext = nil
	t.DisableKeepAlives = true // documents of many hosts, each fetched rarely
	var rt http.RoundTripper = t
	if s.wrap != nil {
		rt = s.wrap(t)
	}
	return &metadataFetcher{client: &http.Client{
		Transport:     rt,
		Timeout:       s.timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func fetchFailed(reason string) error { return app.FetchError{Reason: reason} }

// Fetch GETs the document at url: 200 with a JSON media type (application/json or +json) and at
// most 16 KiB, else a FetchError whose reason is a label (never the URL, an address or the body).
func (f *metadataFetcher) Fetch(ctx context.Context, url string) (app.FetchedMetadata, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil || req.URL.Scheme != "https" {
		return app.FetchedMetadata{}, fetchFailed("transport")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", metadataUserAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return app.FetchedMetadata{}, fetchFailed(transportReason(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return app.FetchedMetadata{}, fetchFailed("status")
	}
	if !jsonMediaType(resp.Header.Get("Content-Type")) {
		return app.FetchedMetadata{}, fetchFailed("content_type")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, metadataMaxBody+1))
	switch {
	case err != nil:
		return app.FetchedMetadata{}, fetchFailed(transportReason(err))
	case len(body) > metadataMaxBody:
		return app.FetchedMetadata{}, fetchFailed("too_large")
	}
	return app.FetchedMetadata{Body: body, CacheControl: resp.Header.Get("Cache-Control")}, nil
}

func jsonMediaType(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mt == "application/json" || (strings.HasPrefix(mt, "application/") && strings.HasSuffix(mt, "+json"))
}

func transportReason(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, netguard.ErrDenied):
		return "denied_address"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	}
	return "transport"
}
