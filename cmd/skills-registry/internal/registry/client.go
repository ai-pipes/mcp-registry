// Package registry is the client CLI's REST client of the registry: an API token as the only
// credential, the artifacts and folders routes, and the response shapes it reads. Every failure is
// an *Error.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Error is a failed registry call. Status is the HTTP status, 0 when the server was not reached;
// Code is the server's error code (or network_error, bad_response, http_<status>); Message is
// what the user is shown; URL is the client's base URL (the server the user logged in to).
type Error struct {
	Status        int
	Code, Message string
	URL           string
}

func (e *Error) Error() string { return e.Message }

// Client talks to one registry with one token. It follows no redirect: the token must not travel
// to another URL, and a POST must not turn into a GET.
type Client struct {
	base, token, userAgent string
	hc                     *http.Client
}

// New is a client of the registry at baseURL (trailing slashes dropped). It copies hc with
// CheckRedirect = http.ErrUseLastResponse and without a cookie jar: a request carries the bearer
// token and nothing else of the user's.
func New(baseURL, token, userAgent string, hc *http.Client) *Client {
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Jar = nil
	return &Client{base: strings.TrimRight(baseURL, "/"), token: token, userAgent: userAgent, hc: &c}
}

// ListFolders is GET /api/folders?status=<status>.
func (c *Client) ListFolders(ctx context.Context, status string) ([]Folder, error) {
	var out []Folder
	err := c.getJSON(ctx, "/api/folders?"+url.Values{"status": {status}}.Encode(), &out)
	return out, err
}

// ListQuery filters a list of artifacts; an empty field is not sent.
type ListQuery struct{ Folder, Q, Status string }

// List is GET /api/artifacts/{kind}?status=&folder=&q= (q searches).
func (c *Client) List(ctx context.Context, kind Kind, q ListQuery) ([]Summary, error) {
	params := url.Values{}
	for k, v := range map[string]string{"folder": q.Folder, "q": q.Q, "status": q.Status} {
		if v != "" {
			params.Set(k, v)
		}
	}
	path := "/api/artifacts/" + url.PathEscape(string(kind))
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	var out []Summary
	err := c.getJSON(ctx, path, &out)
	return out, err
}

// Get is GET /api/artifacts/{kind}/{slug}; nil, nil when there is no such artifact (404).
func (c *Client) Get(ctx context.Context, kind Kind, slug string) (*Artifact, error) {
	var out *Artifact
	err := c.getJSON(ctx, "/api/artifacts/"+url.PathEscape(string(kind))+"/"+url.PathEscape(slug), &out)
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound {
		return nil, nil
	}
	if err == nil && out == nil {
		return nil, c.badResponse(http.StatusOK)
	}
	return out, err
}

// getJSON GETs path and decodes the JSON answer into out.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	res, err := c.send(ctx, http.MethodGet, path)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }() // read to the end or abandoned: nothing to report
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if len(raw) > maxBody {
		return &Error{Status: res.StatusCode, Code: "bad_response", Message: fmt.Sprintf("the registry's answer exceeds %d bytes", maxBody), URL: c.base}
	}
	if err != nil || json.Unmarshal(raw, out) != nil {
		return c.badResponse(res.StatusCode)
	}
	return nil
}

// send makes one request; any answer outside 2xx is an *Error (the body closed).
func (c *Client) send(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, http.NoBody)
	if err != nil {
		return nil, c.unreachable(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	res, err := c.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL is in the message already
		}
		return nil, c.unreachable(err)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer func() { _ = res.Body.Close() }() // the error body is read whole or abandoned
	return nil, c.errorFrom(res)
}

func (c *Client) unreachable(err error) *Error {
	return &Error{Code: "network_error", Message: fmt.Sprintf("cannot reach %s: %v", c.base, err), URL: c.base}
}

func (c *Client) badResponse(status int) *Error {
	return &Error{Status: status, Code: "bad_response", Message: "unexpected response from the registry", URL: c.base}
}

// maxBody bounds what is read of a successful answer: far above any list or manifest the
// registry sends, it keeps a broken or hostile server from filling memory.
const maxBody = 16 << 20

// maxErrorBody bounds what is read of an error answer.
const maxErrorBody = 1 << 20

// errorFrom turns a refusal into an *Error: the server's {"error":{code,message}} as sent, else
// the status; a redirect names its target, the URL to log in with.
func (c *Client) errorFrom(res *http.Response) *Error {
	status := res.StatusCode
	if loc := res.Header.Get("Location"); status >= 300 && status < 400 && loc != "" {
		msg := fmt.Sprintf("the registry answered HTTP %d (redirect to %s); log in with that URL", status, loc)
		return &Error{Status: status, Code: fmt.Sprintf("http_%d", status), Message: msg, URL: c.base}
	}
	var body struct {
		Error *struct {
			Code    *string `json:"code"`
			Message *string `json:"message"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody)) // a cut body fails to decode below
	if json.Unmarshal(raw, &body) == nil && body.Error != nil && body.Error.Code != nil && body.Error.Message != nil {
		return &Error{Status: status, Code: *body.Error.Code, Message: *body.Error.Message, URL: c.base}
	}
	return &Error{Status: status, Code: fmt.Sprintf("http_%d", status), Message: fmt.Sprintf("the registry answered HTTP %d", status), URL: c.base}
}
