package http

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// Every message is decoded ONCE, into maps keyed by the exact JSON keys: as JSON.parse reads a
// body (the reference), keys are case-sensitive and the last of duplicate keys wins (that is what
// encoding/json does for a map; a struct would match keys case-insensitively). The header checks,
// the dispatch and the tools all read these same maps, so no check sees another value than the
// one that runs.
//
// The shapes of JSON-RPC messages and the envelope of the 2026-07-28 revision, as the reference's
// SDK (@modelcontextprotocol/server 2.4.0) judges them: JSONRPCRequestSchema and friends are
// strict objects, an id is a string or an integer, params (when present) an object whose _meta
// (when present) is an object.

type msgKind int

const (
	kindInvalid msgKind = iota
	kindRequest
	kindNotification
	kindResponse
)

const (
	clientCapabilitiesKey = "io.modelcontextprotocol/clientCapabilities"
	clientInfoKey         = "io.modelcontextprotocol/clientInfo"
	logLevelKey           = "io.modelcontextprotocol/logLevel"
)

// logLevels are the values of LoggingLevel (RFC 5424's severities), the only ones
// io.modelcontextprotocol/logLevel may name.
var logLevels = []string{"debug", "info", "notice", "warning", "error", "critical", "alert", "emergency"}

// message is one JSON-RPC message of a POST.
type message struct {
	kind   msgKind
	id     json.RawMessage // the raw id; nil when absent
	method string
	params map[string]json.RawMessage // the params object by exact key; nil when absent
	meta   map[string]json.RawMessage
	// echo is the id the reference echoes in a refusal (echoableRequestId): the id of an object
	// whose method is a string and whose id is a string or a number; "null" otherwise.
	echo json.RawMessage
}

var nullID = json.RawMessage("null")

// parseMessage judges one JSON value (valid JSON) as a JSON-RPC message.
func parseMessage(raw json.RawMessage) message {
	m := message{echo: nullID}
	var obj map[string]json.RawMessage
	if httpx.JSONKind(raw) != "object" || json.Unmarshal(raw, &obj) != nil {
		return m
	}
	id, hasID := obj["id"]
	methodRaw, hasMethod := obj["method"]
	params, hasParams := obj["params"]
	if hasID {
		m.id = bytes.TrimSpace(id)
	}
	if hasMethod && httpx.JSONKind(methodRaw) == "string" {
		_ = json.Unmarshal(methodRaw, &m.method)
		if k := httpx.JSONKind(id); hasID && (k == "string" || k == "number") {
			m.echo = m.id
		}
	}
	// The claim is seen before the shape is judged (classifyBatch asks hasEnvelopeClaim, which
	// looks only at params._meta, before it validates the element).
	if hasParams && httpx.JSONKind(params) == "object" {
		_ = json.Unmarshal(params, &m.params)
		if metaRaw, ok := m.params["_meta"]; ok && httpx.JSONKind(metaRaw) == "object" {
			_ = json.Unmarshal(metaRaw, &m.meta)
		}
	}
	if !jsonrpcVersion(obj["jsonrpc"]) {
		return m
	}
	switch {
	case hasMethod:
		if httpx.JSONKind(methodRaw) != "string" || (hasID && !requestID(m.id)) || !onlyKeys(obj, "jsonrpc", "id", "method", "params") {
			return m
		}
		if hasParams && (httpx.JSONKind(params) != "object" || !requestMeta(m.params)) {
			return m
		}
		m.kind = kindNotification
		if hasID {
			m.kind = kindRequest
		}
	case hasID && obj["result"] != nil:
		if requestID(m.id) && httpx.JSONKind(obj["result"]) == "object" && onlyKeys(obj, "jsonrpc", "id", "result") {
			m.kind = kindResponse
		}
	case obj["error"] != nil:
		if (!hasID || requestID(m.id)) && errorObject(obj["error"]) && onlyKeys(obj, "jsonrpc", "id", "error") {
			m.kind = kindResponse
		}
	}
	return m
}

// requestMeta is RequestMetaSchema for params._meta (when present): an object whose progressToken
// (when present) is a string or an integer and whose related-task entry (when present) is an
// object with a string taskId.
func requestMeta(params map[string]json.RawMessage) bool {
	raw, ok := params["_meta"]
	if !ok {
		return true
	}
	var meta map[string]json.RawMessage
	if httpx.JSONKind(raw) != "object" || json.Unmarshal(raw, &meta) != nil {
		return false
	}
	if tok, ok := meta["progressToken"]; ok && !requestID(tok) {
		return false
	}
	if task, ok := meta["io.modelcontextprotocol/related-task"]; ok {
		var t map[string]json.RawMessage
		if httpx.JSONKind(task) != "object" || json.Unmarshal(task, &t) != nil || httpx.JSONKind(t["taskId"]) != "string" {
			return false
		}
	}
	return true
}

func jsonrpcVersion(raw json.RawMessage) bool {
	var v string
	return httpx.JSONKind(raw) == "string" && json.Unmarshal(raw, &v) == nil && v == "2.0"
}

// requestID is z.union([z.string(), z.number().int()]).
func requestID(raw json.RawMessage) bool {
	switch httpx.JSONKind(raw) {
	case "string":
		return true
	case "number":
		f, err := strconv.ParseFloat(string(raw), 64)
		return err == nil && f == math.Trunc(f)
	}
	return false
}

func onlyKeys(obj map[string]json.RawMessage, allowed ...string) bool {
	for k := range obj {
		ok := false
		for _, a := range allowed {
			ok = ok || k == a
		}
		if !ok {
			return false
		}
	}
	return true
}

func errorObject(raw json.RawMessage) bool {
	var e map[string]json.RawMessage
	if httpx.JSONKind(raw) != "object" || json.Unmarshal(raw, &e) != nil || httpx.JSONKind(e["message"]) != "string" || !requestID(e["code"]) || httpx.JSONKind(e["code"]) != "number" {
		return false
	}
	return onlyKeys(e, "code", "message", "data")
}

// hasClaim reports the envelope claim (the protocol version key in params._meta, any value).
func (m message) hasClaim() bool {
	_, ok := m.meta[claimKey]
	return ok
}

// claimVersion is the claimed revision when the claim is a string.
func (m message) claimVersion() (string, bool) {
	raw, ok := m.meta[claimKey]
	if !ok || httpx.JSONKind(raw) != "string" {
		return "", false
	}
	var v string
	return v, json.Unmarshal(raw, &v) == nil
}

// envelopeIssue is one problem of a 2026-07-28 envelope: which key, what problem.
type envelopeIssue struct {
	Key     string `json:"key"`
	Problem string `json:"problem"`
}

// envelopeIssues is validateEnvelopeMeta: the missing required keys first, then the type problems
// of the keys that are present (the zod schema's key order).
func envelopeIssues(meta map[string]json.RawMessage) []envelopeIssue {
	var out []envelopeIssue
	missing := map[string]bool{}
	for _, k := range []string{claimKey, clientCapabilitiesKey} {
		if _, ok := meta[k]; !ok {
			out = append(out, envelopeIssue{k, "missing"})
			missing[k] = true
		}
	}
	expect := func(key, want string) {
		raw, ok := meta[key]
		if !ok || missing[key] {
			return
		}
		if got := httpx.JSONKind(raw); got != want {
			out = append(out, envelopeIssue{key, "Invalid input: expected " + want + ", received " + got})
		}
	}
	expect(claimKey, "string")
	if raw, ok := meta[clientInfoKey]; ok {
		var info map[string]json.RawMessage
		if httpx.JSONKind(raw) != "object" || json.Unmarshal(raw, &info) != nil {
			out = append(out, envelopeIssue{clientInfoKey, "Invalid input: expected object, received " + httpx.JSONKind(raw)})
		} else {
			for _, f := range []string{"name", "version"} {
				if k := httpx.JSONKind(info[f]); k != "string" {
					out = append(out, envelopeIssue{clientInfoKey + "." + f, "Invalid input: expected string, received " + k})
				}
			}
		}
	}
	expect(clientCapabilitiesKey, "object")
	// The log level is accepted and ignored (the gateway sends no notifications/message), but a
	// value that is no level is refused (spec "Server > Utilities > Logging", Error Handling: SHOULD
	// be Invalid params; coordinator's reading of the design, 2026-12-11).
	if raw, ok := meta[logLevelKey]; ok {
		var level string
		switch {
		case httpx.JSONKind(raw) != "string" || json.Unmarshal(raw, &level) != nil:
			out = append(out, envelopeIssue{logLevelKey, "Invalid input: expected string, received " + httpx.JSONKind(raw)})
		case !slices.Contains(logLevels, level):
			out = append(out, envelopeIssue{logLevelKey, `Invalid option: expected one of "` + strings.Join(logLevels, `"|"`) + `"`})
		}
	}
	return out
}

// clientCapabilities is the raw io.modelcontextprotocol/clientCapabilities of a message carrying the
// 2026-07-28 claim (an object: the envelope check refused anything else); nil for a classic one.
func (m message) clientCapabilities() json.RawMessage {
	if !m.hasClaim() {
		return nil
	}
	return m.meta[clientCapabilitiesKey]
}

// validModernClaim is carriesValidModernEnvelopeClaim: a claim naming a modern revision in a valid
// envelope.
func (m message) validModernClaim() bool {
	v, ok := m.claimVersion()
	return ok && isModern(v) && len(envelopeIssues(m.meta)) == 0
}

// isInitialization is isInitializeRequest: an initialize request whose params are valid for it
// (the legacy transport skips the version header and allows no other message only for one).
func (m message) isInitialization() bool {
	return m.kind == kindRequest && m.method == "initialize" && len(initializeIssues(m.params, m.params != nil)) == 0
}

// isModern is isModernProtocolVersion: the 2026-07-28 revision or a later one (string order).
func isModern(version string) bool { return version >= modernRevision }

// nameOf is the params.name of a tools/call (the source of the Mcp-Name header), ok false when it
// is not a string.
func (m message) nameOf() (string, bool) { return m.stringParam("name") }

// stringParam is the string params[key]; false when it is absent or not a string.
func (m message) stringParam(key string) (string, bool) {
	raw := m.params[key]
	if httpx.JSONKind(raw) != "string" {
		return "", false
	}
	var name string
	return name, json.Unmarshal(raw, &name) == nil
}

var base64Canonical = regexp.MustCompile(`^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$`)

// decodeMcpParam is decodeMcpParamValue: a value in the =?base64?...?= sentinel is decoded (ok
// false when it is not canonical Base64 of UTF-8), any other value is itself.
func decodeMcpParam(value string) (string, bool) {
	const prefix, suffix = "=?base64?", "?="
	if !strings.HasPrefix(value, prefix) || !strings.HasSuffix(value, suffix) || len(value) < len(prefix)+len(suffix) {
		return value, true
	}
	b64 := value[len(prefix) : len(value)-len(suffix)]
	if !base64Canonical.MatchString(b64) {
		return "", false
	}
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}
