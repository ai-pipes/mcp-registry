package http

import (
	"html"
	"io"
	"net/http"
	"net/url"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

const (
	callbackPath = "/api/connections/callback"
	// resumedParam marks a callback the resume page asked for.
	resumedParam = "resumed"

	maxStateLength = 256
	maxCodeLength  = 4096
)

// mayResume reports whether a callback without a session may get the resume page: only one the page
// has not sent already (whatever the marker's value, so there is no way to a loop), and never a
// request with an Authorization header, which no browser sends on a navigation.
func mayResume(r *http.Request) bool {
	_, resumed := httpx.QueryParam(r.URL.RawQuery, resumedParam)
	return !resumed && len(r.Header.Values("Authorization")) == 0
}

// resume answers a callback that came without a session with a page that opens the callback once
// more. The session cookie is SameSite=Strict, so a browser coming back from a provider on another
// site does not send it; it does on a navigation the gateway's own page starts. Nothing is spent
// here: the attempt, the code and the provider are untouched, and the second pass judges the
// session as any callback does.
//
// The address is this fixed path with the state and the code alone, encoded again, each only within
// its limits (the second pass then refuses what is missing). The page works without scripts, loads
// nothing, and a refresh without delay replaces its history entry, so the code does not stay there;
// the link is for a browser that has refreshes turned off. SecurityHeaders adds no-store and
// no-referrer.
func resume(w http.ResponseWriter, r *http.Request) {
	target := callbackPath + "?"
	for _, p := range []struct {
		name string
		max  int
	}{{"state", maxStateLength}, {"code", maxCodeLength}} {
		raw, _ := httpx.QueryParam(r.URL.RawQuery, p.name)
		var f httpx.Fields
		value := f.String(p.name, raw, 1, p.max)
		if f.Err() == nil {
			target += p.name + "=" + url.QueryEscape(value) + "&"
		}
	}
	address := html.EscapeString(target + resumedParam + "=1")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<meta http-equiv="refresh" content="0;url=`+address+`">
<title>Finishing the connection</title>
</head>
<body>
<p>Finishing the connection. <a href="`+address+`">Continue</a></p>
</body>
</html>
`) //nolint:gosec // G705: the address is a fixed path with percent-encoded values, escaped for an attribute
}
