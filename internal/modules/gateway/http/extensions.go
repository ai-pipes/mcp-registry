package http

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// MCPExtension is what another module adds to /mcp. It names only standard-library and identity
// types, so a module satisfies it without importing the gateway.
type MCPExtension interface {
	// MCPTools are tool definitions (JSON objects with a string name), listed after the gateway's
	// four, in order.
	MCPTools() []json.RawMessage
	// MCPCallTool serves tools/call of a name the gateway does not know; handled false: not its
	// tool. A non-nil err is answered "Internal error." (isError) and logged.
	MCPCallTool(ctx context.Context, p identity.Principal, name string, args map[string]json.RawMessage) (result []byte, handled bool, err error)
	// MCPMethods are the JSON-RPC methods it serves, e.g. "skills/list".
	MCPMethods() []string
	// MCPServe answers one of its methods: the result object, or a JSON-RPC error (rpcCode not 0),
	// or err (answered -32603 Internal error and logged).
	MCPServe(ctx context.Context, p identity.Principal, method string, params map[string]json.RawMessage) (result []byte, rpcCode int, rpcMessage string, err error)
	// MCPCapabilities are merged into the capabilities, e.g. "resources".
	MCPCapabilities() map[string]json.RawMessage
	// MCPExtensions are merged into capabilities.extensions.
	MCPExtensions() map[string]json.RawMessage
	// MCPInstructions is appended to the instructions after one space ("" adds nothing).
	MCPInstructions() string
}

// gatewayMethods are the JSON-RPC methods the gateway serves itself; no extension may take one.
var gatewayMethods = []string{
	"initialize", "ping", "tools/list", "tools/call", "server/discover", "subscriptions/listen",
	kernel.TaskMethodGet, kernel.TaskMethodUpdate, kernel.TaskMethodCancel,
}

// methodResourcesRead is the method whose Mcp-Name carries params.uri (2026-07-28).
const methodResourcesRead = "resources/read"

// surface is what /mcp answers about itself, the gateway's own merged with its extensions' once at
// construction.
type surface struct {
	extensions []MCPExtension
	methods    map[string]MCPExtension
	// toolsList is the tools/list result; capabilities those of initialize, discoverCapabilities
	// those of server/discover (plus Options.ServerExtensions); instructions the full text.
	toolsList            []byte
	capabilities         []byte
	discoverCapabilities []byte
	instructions         string
}

// newSurface merges the extensions into the gateway's surface. It panics on a tool name repeated
// across the gateway and the extensions, a tool definition that is not a JSON object with a string
// name, a repeated method or one the gateway serves, a capability key tools or extensions or one
// repeated, a capability or an extension entry that is not a JSON object, or an extension key
// repeated (Options.ServerExtensions included).
func newSurface(exts []MCPExtension, serverExtensions json.RawMessage) surface {
	s := surface{extensions: exts, methods: map[string]MCPExtension{}, instructions: Instructions}
	tools := map[string]bool{"list_servers": true, "search_tools": true, "describe_tool": true, "call_tool": true}
	var defs [][]byte
	caps := map[string][]byte{}
	entries := map[string][]byte{}
	for _, ext := range exts {
		for _, def := range ext.MCPTools() {
			var head struct {
				Name *string `json:"name"`
			}
			if httpx.JSONKind(def) != "object" || json.Unmarshal(def, &head) != nil || head.Name == nil {
				panic("gateway http: an MCP extension's tool is not a JSON object with a string name")
			}
			if tools[*head.Name] {
				panic("gateway http: the MCP tool " + *head.Name + " is defined twice")
			}
			tools[*head.Name] = true
			defs = append(defs, compactObject(def, "tool "+*head.Name))
		}
		for _, m := range ext.MCPMethods() {
			if slices.Contains(gatewayMethods, m) {
				panic("gateway http: the MCP method " + m + " is the gateway's")
			}
			if _, taken := s.methods[m]; taken {
				panic("gateway http: the MCP method " + m + " is served twice")
			}
			s.methods[m] = ext
		}
		for k, v := range ext.MCPCapabilities() {
			if _, taken := caps[k]; taken || k == "tools" || k == "extensions" {
				panic("gateway http: the MCP capability " + k + " is taken")
			}
			caps[k] = compactObject(v, "capability "+k)
		}
		for k, v := range ext.MCPExtensions() {
			if _, taken := entries[k]; taken {
				panic("gateway http: the MCP extension " + k + " is declared twice")
			}
			entries[k] = compactObject(v, "extension "+k)
		}
		if text := ext.MCPInstructions(); text != "" {
			s.instructions += " " + text
		}
	}
	s.toolsList = toolsListResult
	if len(defs) > 0 {
		list := bytes.TrimSuffix(slices.Clone(toolsListResult), []byte("]}"))
		for _, d := range defs {
			list = append(append(list, ','), d...)
		}
		s.toolsList = append(list, "]}"...)
	}
	s.capabilities = capabilitiesJSON(caps, objectJSON(entries))
	s.discoverCapabilities = capabilitiesJSON(caps, discoverExtensions(entries, serverExtensions))
	return s
}

// discoverExtensions is capabilities.extensions of server/discover: Options.ServerExtensions as
// given when no extension declares one (nil when it is empty or {}), else every entry in key order.
func discoverExtensions(entries map[string][]byte, serverExtensions json.RawMessage) []byte {
	var given bytes.Buffer
	if len(bytes.TrimSpace(serverExtensions)) > 0 && json.Compact(&given, serverExtensions) == nil && given.String() != "{}" {
		if len(entries) == 0 {
			return given.Bytes()
		}
		var server map[string]json.RawMessage
		_ = json.Unmarshal(given.Bytes(), &server) // a JSON object (MCPHandler checked it)
		entries = maps.Clone(entries)
		for k, v := range server {
			if _, taken := entries[k]; taken {
				panic("gateway http: the MCP extension " + k + " is declared twice")
			}
			entries[k] = compactObject(v, "extension "+k)
		}
	}
	return objectJSON(entries)
}

// capabilitiesJSON is {"tools":{"listChanged":false}, the capabilities in key order, then
// "extensions" when there is one}.
func capabilitiesJSON(caps map[string][]byte, extensions []byte) []byte {
	var b bytes.Buffer
	b.WriteString(`{"tools":{"listChanged":false}`)
	for _, k := range slices.Sorted(maps.Keys(caps)) {
		writeMember(&b, k, caps[k])
	}
	if extensions != nil {
		writeMember(&b, "extensions", extensions)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// objectJSON is the members in key order as one object; nil when there is none.
func objectJSON(members map[string][]byte) []byte {
	if len(members) == 0 {
		return nil
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range slices.Sorted(maps.Keys(members)) {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := httpx.MarshalJS(k) // a string always encodes
		b.Write(key)
		b.WriteByte(':')
		b.Write(members[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}

func writeMember(b *bytes.Buffer, key string, value []byte) {
	k, _ := httpx.MarshalJS(key) // a string always encodes
	b.WriteByte(',')
	b.Write(k)
	b.WriteByte(':')
	b.Write(value)
}

// compactObject is a JSON object compacted; it panics naming what when raw is not one.
func compactObject(raw json.RawMessage, what string) []byte {
	var b bytes.Buffer
	if httpx.JSONKind(raw) != "object" || json.Compact(&b, raw) != nil {
		panic("gateway http: the MCP " + what + " is not a JSON object")
	}
	return b.Bytes()
}

// serves reports whether an extension serves method.
func (s surface) serves(method string) bool {
	_, ok := s.methods[method]
	return ok
}

// extensionMethod answers a method an extension serves (ok false: none does).
func (x *exchange) extensionMethod(m message) (outcome, bool) {
	ext, ok := x.h.surface.methods[m.method]
	if !ok {
		return outcome{}, false
	}
	ctx := kernel.WithTraceContext(x.r.Context(), x.trace)
	res, code, msg, err := ext.MCPServe(ctx, x.p, m.method, m.params)
	switch {
	case err != nil:
		// Only the method's name and the error's label: never the params or the error's text.
		x.h.log.Error("mcp method failed", append([]any{"method", m.method, logging.ErrAttr(err)}, x.traceAttrs()...)...)
		return outcome{err: &rpcErr{Code: codeInternalError, Message: "Internal error"}}, true
	case code != 0:
		return outcome{err: &rpcErr{Code: code, Message: msg}}, true
	}
	return outcome{result: res}, true
}

// extensionTool asks the extensions in order to serve tools/call of name (ok false: none takes it).
func (x *exchange) extensionTool(ctx context.Context, name string, args map[string]json.RawMessage) (outcome, bool) {
	for _, ext := range x.h.surface.extensions {
		res, handled, err := ext.MCPCallTool(ctx, x.p, name, args)
		if !handled {
			continue
		}
		if err != nil {
			// Only the tool's name and the error's label: never the arguments or the error's text.
			x.h.log.Error("mcp tool failed", append([]any{"tool", name, logging.ErrAttr(err)}, x.traceAttrs()...)...)
			return outcome{result: httpx.Failure(msgInternal)}, true
		}
		return outcome{result: res}, true
	}
	return outcome{}, false
}

// cacheHints reports a modern result that carries ttlMs and cacheScope: server/discover and every
// list method.
func cacheHints(method string) bool {
	return method == "server/discover" || strings.HasSuffix(method, "/list")
}
