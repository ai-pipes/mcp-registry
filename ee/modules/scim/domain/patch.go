// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"sort"
	"strings"
)

// PatchOp is one operation of a SCIM PATCH request (RFC 7644 section 3.5.2) as the client sent it:
// Op in any case ("Replace" from Entra ID, "replace" from Okta), Path possibly empty, Value the
// decoded JSON value (nil, bool, float64, string, []any or map[string]any).
type PatchOp struct {
	Op    string
	Path  string
	Value any
}

// The operations, lower-cased.
const (
	opAdd     = "add"
	opReplace = "replace"
	opRemove  = "remove"
)

// opOf lower-cases the operation; an unknown one is a 400 invalidValue.
func opOf(op string) (string, error) {
	switch o := strings.ToLower(strings.TrimSpace(op)); o {
	case opAdd, opReplace, opRemove:
		return o, nil
	default:
		return "", badRequest(ScimTypeInvalidValue, "op must be add, replace or remove")
	}
}

// valuePath is a parsed PATCH path `attr[filter].sub`, attr and sub lower-cased, the filter's
// attribute too. hasFilter tells a filter was given.
type valuePath struct {
	attr, sub   string
	hasFilter   bool
	rawFilter   string // what follows '[', parsed by filterOf
	filterAttr  string
	filterValue string
}

// target is one attribute an operation applies to: from the path, or from a key of the value
// object of an operation without a path.
type target struct {
	op    string
	path  valuePath
	value any
}

// targetsOf expands the operations into targets: the core schema's URN prefix (any case) is
// dropped; an operation without a path takes its value as an object of attributes, one target
// per key in sorted order (so the result never depends on map order). A remove without a path is
// a 400 noTarget, a path-less value that is not an object a 400 invalidValue.
func targetsOf(ops []PatchOp, coreURN string) ([]target, error) {
	var out []target
	for _, p := range ops {
		op, err := opOf(p.Op)
		if err != nil {
			return nil, err
		}
		path := strings.TrimSpace(p.Path)
		if path != "" {
			out = append(out, target{op: op, path: splitPath(path, coreURN), value: p.Value})
			continue
		}
		if op == opRemove {
			return nil, badRequest(ScimTypeNoTarget, "remove needs a path")
		}
		obj, ok := p.Value.(map[string]any)
		if !ok {
			return nil, badRequest(ScimTypeInvalidValue, "an operation without a path needs an object value")
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, target{op: op, path: splitPath(k, coreURN), value: obj[k]})
		}
	}
	return out, nil
}

// splitPath reads `attr`, `attr.sub`, `attr[filter]` or `attr[filter].sub` after dropping the core
// schema's URN prefix. The filter is kept as written (parsed by filterOf, only for the attributes
// that take one, so an unknown attribute with an odd path is still ignored).
func splitPath(path, coreURN string) valuePath {
	if len(path) > len(coreURN) && strings.EqualFold(path[:len(coreURN)], coreURN) {
		path = path[len(coreURN):]
	}
	var vp valuePath
	if i := strings.IndexByte(path, '['); i >= 0 {
		vp.attr = strings.ToLower(path[:i])
		vp.hasFilter = true
		vp.rawFilter = path[i+1:]
		return vp
	}
	attr, sub, _ := strings.Cut(path, ".")
	vp.attr, vp.sub = strings.ToLower(attr), strings.ToLower(sub)
	return vp
}

// filterOf parses the rest of a filtered path (`<attr> eq "<v>"]` and an optional `.sub`) and
// requires the filter's attribute to be one of allowed. A malformed one is a 400 invalidPath.
func filterOf(vp valuePath, allowed ...string) (valuePath, error) {
	rest := vp.rawFilter
	j := strings.LastIndexByte(rest, ']')
	if j < 0 {
		return vp, badRequest(ScimTypeInvalidPath, "the path's filter is not closed")
	}
	after := rest[j+1:]
	if after != "" {
		if after[0] != '.' {
			return vp, badRequest(ScimTypeInvalidPath, "the path continues after its filter")
		}
		vp.sub = strings.ToLower(after[1:])
	}
	attr, value, ok := parseEq(rest[:j])
	if !ok {
		return vp, badRequest(ScimTypeInvalidPath, `the path's filter must be <attribute> eq "<value>"`)
	}
	attr = strings.ToLower(attr)
	for _, a := range allowed {
		if attr == a {
			vp.filterAttr, vp.filterValue = attr, value
			return vp, nil
		}
	}
	return vp, badRequest(ScimTypeInvalidPath, "the path's filter names an attribute it cannot filter on")
}

// stringOf reads a string attribute: a JSON string, or null for empty.
func stringOf(v any, attr string) (string, error) {
	switch s := v.(type) {
	case nil:
		return "", nil
	case string:
		return s, nil
	default:
		return "", badRequest(ScimTypeInvalidValue, attr+" must be a string")
	}
}

// boolOf reads a boolean attribute: a JSON boolean, or the strings "true" and "false" in any case
// (Entra ID sends "True" and "False").
func boolOf(v any, attr string) (bool, error) {
	switch b := v.(type) {
	case bool:
		return b, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
	}
	return false, badRequest(ScimTypeInvalidValue, attr+" must be a boolean")
}

// objectsOf reads a multi-valued complex attribute: a list of objects, or one object alone.
func objectsOf(v any, attr string) ([]map[string]any, error) {
	if obj, ok := v.(map[string]any); ok {
		return []map[string]any{obj}, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, badRequest(ScimTypeInvalidValue, attr+" must be a list of objects")
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, badRequest(ScimTypeInvalidValue, attr+" must be a list of objects")
		}
		out = append(out, obj)
	}
	return out, nil
}

// field reads a key of a decoded object by its name in any case (SCIM attribute names are case
// insensitive); nil when absent.
func field(obj map[string]any, name string) any {
	if k, ok := fieldKey(obj, name); ok {
		return obj[k]
	}
	return nil
}

// fieldKey is the key of obj that field reads for name: the exact name, else the first key in
// byte order that equals it without case, so an object holding several spellings is read the
// same way every time.
func fieldKey(obj map[string]any, name string) (string, bool) {
	if _, ok := obj[name]; ok {
		return name, true
	}
	found, ok := "", false
	for k := range obj {
		if strings.EqualFold(k, name) && (!ok || k < found) {
			found, ok = k, true
		}
	}
	return found, ok
}
