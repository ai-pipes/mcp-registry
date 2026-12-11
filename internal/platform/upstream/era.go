package upstream

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
)

// modernVersion is the one modern protocol revision the client speaks.
const modernVersion = "2026-07-28"

// maxUnsupportedVersions bounds the list an "unsupported" failure carries.
const maxUnsupportedVersions = 5

// RFC 3339 full-date shape of a protocol revision.
var versionShape = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// era is the protocol generation an upstream speaks.
type era int

const (
	// eraUnknown is no verdict: the probe saw a 5xx (the caller treats it as a
	// transport failure) or nothing is stored yet.
	eraUnknown era = iota
	eraLegacy
	eraModern
	// eraModernOnly is no era an upstream speaks but run's mode of a task request: the modern era
	// without probe, fallback or re-probe (never cached).
	eraModernOnly
)

// probeAnswer is what the client saw of a server/discover probe: the HTTP status,
// and the JSON-RPC result or error (unparsable when the body was no JSON-RPC answer).
// 401, timeouts, byte limits and network failures never reach classifyProbe.
type probeAnswer struct {
	status     int
	result     json.RawMessage
	rpcCode    *int
	rpcData    json.RawMessage
	unparsable bool
}

// probeVerdict is the era found. A non-nil unsupported is the failure "the server
// supports no version the gateway knows" and lists the upstream's versions.
type probeVerdict struct {
	era         era
	version     string
	unsupported []string
}

// classifyProbe applies the probe rules: only a discover result, or the modern
// errors -32020/-32021/-32022, mean modern; every other answer means legacy
// (-32601 included). A 5xx or a 429 gives eraUnknown, which the caller treats
// as a transport failure (no legacy verdict, nothing cached; ruling 3).
func classifyProbe(a probeAnswer) probeVerdict {
	if a.status >= 500 || a.status == http.StatusTooManyRequests {
		return probeVerdict{era: eraUnknown}
	}
	if a.unparsable {
		return probeVerdict{era: eraLegacy}
	}
	if a.rpcCode != nil {
		switch *a.rpcCode {
		case -32020, -32021:
			return probeVerdict{era: eraModern, version: modernVersion}
		case -32022:
			return supportedVerdict(a.rpcData)
		}
		return probeVerdict{era: eraLegacy}
	}
	if a.status == 200 && a.result != nil {
		var r struct {
			SupportedVersions []any `json:"supportedVersions"`
		}
		if json.Unmarshal(a.result, &r) == nil && r.SupportedVersions != nil {
			return judgeVersions(r.SupportedVersions)
		}
	}
	return probeVerdict{era: eraLegacy}
}

// supportedVerdict judges the data.supported list of a -32022 error (bad data: no versions, so
// unsupported).
func supportedVerdict(data json.RawMessage) probeVerdict {
	var d struct {
		Supported []any `json:"supported"`
	}
	_ = json.Unmarshal(data, &d)
	return judgeVersions(d.Supported)
}

// judgeVersions decides over an upstream's version list: a known modern one wins,
// then a known legacy one, else the failure with the well-formed entries.
func judgeVersions(list []any) probeVerdict {
	var versions []string
	for _, v := range list {
		if s, ok := v.(string); ok {
			versions = append(versions, s)
		}
	}
	if slices.Contains(versions, modernVersion) {
		return probeVerdict{era: eraModern, version: modernVersion}
	}
	for _, v := range versions {
		if slices.Contains(supportedVersions, v) {
			return probeVerdict{era: eraLegacy}
		}
	}
	shown := []string{}
	for _, v := range versions {
		if versionShape.MatchString(v) && len(shown) < maxUnsupportedVersions {
			shown = append(shown, v)
		}
	}
	return probeVerdict{unsupported: shown}
}

// eraOfStored reads a stored protocol_version.
func eraOfStored(version string) era {
	switch {
	case version == modernVersion:
		return eraModern
	case slices.Contains(supportedVersions, version):
		return eraLegacy
	}
	return eraUnknown
}
