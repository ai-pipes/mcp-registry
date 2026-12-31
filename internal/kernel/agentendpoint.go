package kernel

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// An agent's card gives the address the gateway calls with a person's token. The rules that judge
// such an address (the catalog) and the client that dials it (the gateway) read it the same way,
// with the parser the HTTP client itself uses, so they are here.

const (
	httpPort  = "80"
	httpsPort = "443"
)

// AgentEndpoint is where an agent is called, as parsed from an address its card gave.
type AgentEndpoint struct {
	// Host is host:port, the host in lower case and the port never left out.
	Host string
	// TLS says whether the address is https.
	TLS bool
}

// ParseAgentEndpoint parses an http or https address without userinfo whose host is an ASCII name
// or an IP address: anything another parser could read differently is refused.
func ParseAgentEndpoint(raw string) (AgentEndpoint, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return AgentEndpoint{}, false
	}
	tls := u.Scheme == "https"
	host, ok := canonicalHost(u)
	if !ok || strings.HasSuffix(u.Host, ":") {
		return AgentEndpoint{}, false
	}
	port := u.Port()
	if port == "" {
		port = defaultPort(tls)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return AgentEndpoint{}, false
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return AgentEndpoint{Host: host + ":" + strconv.FormatUint(n, 10), TLS: tls}, true
}

func canonicalHost(u *url.URL) (string, bool) {
	name := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		a, err := netip.ParseAddr(name)
		if err != nil || !a.Is6() || a.Zone() != "" {
			return "", false
		}
		return a.String(), true
	}
	other := func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '.' && r != '-' && r != '_'
	}
	if name == "" || strings.ContainsFunc(name, other) {
		return "", false
	}
	return strings.ToLower(name), true
}

func defaultPort(tls bool) string {
	if tls {
		return httpsPort
	}
	return httpPort
}

// AgentHosts are the hosts an administrator allows agents on (A2A_ALLOWED_HOSTS): such a host may
// be called over http, at a private address, and need not be the one the agent's card came from.
// The zero value allows none.
type AgentHosts struct {
	// exact are host:port entries; bare are entries without a port, for the scheme's default port.
	exact, bare map[string]bool
}

var errAgentHost = errors.New("an agent host is a name or an IP address, with an optional port")

// ParseAgentHosts reads a comma-separated list of host or host:port entries; empty allows none.
func ParseAgentHosts(list string) (AgentHosts, error) {
	h := AgentHosts{exact: map[string]bool{}, bare: map[string]bool{}}
	for entry := range strings.SplitSeq(list, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if a, err := netip.ParseAddr(entry); err == nil && a.Is6() {
			entry = "[" + entry + "]"
		}
		e, ok := ParseAgentEndpoint("http://" + entry)
		if !ok || strings.ContainsAny(entry, `/\?#@`) {
			return AgentHosts{}, errAgentHost
		}
		if u, err := url.Parse("http://" + entry); err == nil && u.Port() != "" {
			h.exact[e.Host] = true
			continue
		}
		host, _ := splitAgentHost(e.Host)
		h.bare[host] = true
	}
	return h, nil
}

// Allows reports whether the administrator named the endpoint's host.
func (h AgentHosts) Allows(e AgentEndpoint) bool {
	host, port := splitAgentHost(e.Host)
	return h.exact[e.Host] || (port == defaultPort(e.TLS) && h.bare[host])
}

// splitAgentHost splits an AgentEndpoint.Host, which always has its port.
func splitAgentHost(hostPort string) (host, port string) {
	i := strings.LastIndexByte(hostPort, ':')
	if i < 0 {
		return hostPort, ""
	}
	return hostPort[:i], hostPort[i+1:]
}
