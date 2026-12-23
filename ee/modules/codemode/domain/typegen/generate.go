// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package typegen

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// Tool is one tool to write stubs for: its server's slug, its installed input schema and its
// contract.
type Tool struct {
	Server      string
	InputSchema json.RawMessage
	Contract    domain.Contract
}

// Function is one Python function of the stubs and the tool call behind it.
type Function struct {
	Name, Server, Tool string
	Args               map[string]string // Python argument -> upstream argument
	All                bool              // <name>_all, read by the gateway page by page
}

// Output is the stub text, its functions sorted by Name, and the tools left out for a reason of
// their own (not a Collision), sorted.
type Output struct {
	Stubs     string
	Functions []Function
	Refused   []Refusal
}

// Refusal is a tool left out of the stubs on its own account: its stubs would be too large, or its
// function name is one Python reserves. Tool is "<server>.<tool>". (A Collision names two or more
// tools and a shared name, so it does not fit.)
type Refusal struct {
	Tool, Reason string
}

// Collision is a name two tools would both define, or a Python argument two arguments of one
// tool would both get (Name "<function>(<argument>)"). Every tool it names is left out of the
// stubs (design 6.1). Tools are "<server>.<tool>", sorted.
type Collision struct {
	Name  string
	Tools []string
}

const (
	header  = "# codemode-stubs v1 sha256:"
	imports = "from typing import Literal, NotRequired, TypedDict, overload"
	// allSuffix names the function that reads every page of a paged variant (design 6.3).
	allSuffix = "_all"
	// maxToolStubBytes bounds what one tool adds to the stubs: each variant's def repeats the
	// arguments, so a few large argument types times many variants could otherwise grow the text
	// past what the sandbox should load.
	maxToolStubBytes = 256 << 10
)

// The reasons of a Refusal.
const (
	// ReasonTooLarge: what the tool adds to the stubs would pass 256 KiB.
	ReasonTooLarge = "the tool's stubs are larger than 256 KiB"
	// ReasonReserved: the function name starts and ends with "__", as Python's special names do.
	ReasonReserved = "the function name is a Python special name (__name__)"
)

// Generate writes the stubs of tools (design 6). The first line names the digest of the canonical
// contracts, which the caller computes. A tool whose function, argument or type name collides is
// left out and reported as a Collision; one that is refused on its own account (Refusal) is left
// out before names are compared, so it collides with nothing. The others are written in the order of their function names, each from
// its own contract and input schema alone, so the output depends on the set of tools only, never
// on their order.
func Generate(tools []Tool, digest string, hash Hash) (Output, []Collision) {
	var out Output
	stubs := make([]*toolStubs, 0, len(tools))
	for _, t := range tools {
		if len(t.Contract.Variants) == 0 {
			continue
		}
		if s := buildTool(t, hash); s.refusal != "" {
			out.Refused = append(out.Refused, Refusal{Tool: s.owner, Reason: s.refusal})
		} else {
			stubs = append(stubs, s)
		}
	}
	sort.Slice(out.Refused, func(i, j int) bool {
		if out.Refused[i].Tool != out.Refused[j].Tool {
			return out.Refused[i].Tool < out.Refused[j].Tool
		}
		return out.Refused[i].Reason < out.Refused[j].Reason
	})
	sort.SliceStable(stubs, func(i, j int) bool {
		if stubs[i].fn != stubs[j].fn {
			return stubs[i].fn < stubs[j].fn
		}
		return stubs[i].owner < stubs[j].owner
	})
	collisions := findCollisions(stubs)
	refused := map[*toolStubs]bool{}
	for _, c := range collisions {
		for _, s := range c.owners {
			refused[s] = true
		}
	}

	var b strings.Builder
	b.WriteString(header + escapeASCII(digest) + "\n" + imports + "\n")
	for _, s := range stubs {
		if refused[s] {
			continue
		}
		for _, line := range s.lines {
			b.WriteString(line + "\n")
		}
		out.Functions = append(out.Functions, s.functions...)
	}
	out.Stubs = b.String()
	sort.Slice(out.Functions, func(i, j int) bool { return out.Functions[i].Name < out.Functions[j].Name })
	cs := make([]Collision, len(collisions))
	for i, c := range collisions {
		cs[i] = c.Collision
	}
	return out, cs
}

// toolStubs is what one tool adds to the stubs: its lines, functions and the names it defines.
type toolStubs struct {
	owner     string // "<server>.<tool>"
	fn        string
	lines     []string // type definitions, then the functions' defs
	functions []Function
	names     []string // every module-level name the lines define
	clashes   []string // Python arguments two upstream arguments map to
	refusal   string   // why the tool is left out on its own account, "" if it is not
}

// param is one keyword parameter of a def.
type param struct {
	py, upstream, typ string
	required          bool
}

// buildTool writes the stubs of one tool on its own.
func buildTool(t Tool, hash Hash) *toolStubs {
	c := t.Contract
	s := &toolStubs{owner: t.Server + "." + c.Tool, fn: FunctionName(hash, t.Server, c.Tool)}
	if len(s.fn) >= 4 && strings.HasPrefix(s.fn, "__") && strings.HasSuffix(s.fn, "__") {
		s.refusal = ReasonReserved
		return s
	}
	ts := newTypeSpace(pascal(s.fn))

	in, issues := domain.ParseSchema(t.InputSchema, domain.ModeInput)
	known := len(issues) == 0 && in.Kind == domain.KindRecord
	var rest string // the type of **kwargs: arguments beyond the declared ones, "" for none
	if len(issues) > 0 {
		rest = "object"
	} else {
		ts.count(in)
		switch in.Kind {
		case domain.KindRecord:
		case domain.KindMap:
			rest = ts.expr(in.Elem, []string{"Args", "Value"})
		default:
			rest = "object"
		}
	}

	params := map[string]param{} // by upstream name
	if known {
		for _, f := range in.Fields {
			params[f.Name] = param{
				py: argumentName(f.Name), upstream: f.Name, required: f.Required,
				typ: ts.expr(f.Type, []string{"Args", pascal(f.Name)}),
			}
		}
	}
	s.clashes = clashingArguments(params, c.Variants)

	var plain, all []string // the defs of fn and of fn_all
	plainArgs, allArgs := map[string]string{}, map[string]string{}
	size := 0 // the defs' bytes so far; ts.size counts the types'
	for _, v := range c.Variants {
		if ts.size+size > maxToolStubBytes {
			s.refusal = ReasonTooLarge
			return s
		}
		ps := variantParams(params, v.When)
		result := "object"
		if v.OutputType != nil {
			ts.count(v.OutputType)
			result = ts.expr(v.OutputType, resultPath(v.When))
		}
		plain = append(plain, def(s.fn, ps, rest, result))
		size += len(plain[len(plain)-1]) + len("@overload\n\n")
		addArgs(plainArgs, ps)
		if v.Paging != nil {
			ps = withoutPaging(ps, v.Paging)
			item := "object"
			if v.OutputType != nil {
				item = ts.expr(itemType(v.OutputType, v.Paging.Items), resultPath(v.When))
			}
			all = append(all, def(AllFunctionName(hash, s.fn), ps, rest, "list["+item+"]"))
			size += len(all[len(all)-1]) + len("@overload\n\n")
			addArgs(allArgs, ps)
		}
	}
	if ts.size+size > maxToolStubBytes {
		s.refusal = ReasonTooLarge
		return s
	}

	s.lines = append(s.lines, ts.defs...)
	s.lines = append(s.lines, overloads(plain)...)
	s.lines = append(s.lines, overloads(all)...)
	s.names = append([]string{s.fn}, ts.order...)
	s.functions = []Function{{Name: s.fn, Server: t.Server, Tool: c.Tool, Args: plainArgs}}
	if len(all) > 0 {
		s.names = append(s.names, AllFunctionName(hash, s.fn))
		s.functions = append(s.functions,
			Function{Name: AllFunctionName(hash, s.fn), Server: t.Server, Tool: c.Tool, Args: allArgs, All: true})
	}
	return s
}

// clashingArguments are the Python names that two upstream arguments (declared ones and the
// variants' selecting one) both map to, sorted.
func clashingArguments(params map[string]param, variants []domain.Variant) []string {
	upstream := map[string]bool{}
	for name := range params {
		upstream[name] = true
	}
	for _, v := range variants {
		if v.When != nil {
			upstream[v.When.Name] = true
		}
	}
	byPy := map[string]int{}
	for name := range upstream {
		byPy[argumentName(name)]++
	}
	var clashes []string
	for py, n := range byPy {
		if n > 1 {
			clashes = append(clashes, py)
		}
	}
	sort.Strings(clashes)
	return clashes
}

// variantParams are the parameters of a def for one variant, sorted by Python name: the declared
// arguments, with the selecting one (declared or not) required and typed by its value.
func variantParams(params map[string]param, when *domain.Argument) []param {
	ps := make([]param, 0, len(params)+1)
	for name, p := range params {
		if when == nil || name != when.Name {
			ps = append(ps, p)
		}
	}
	if when != nil {
		ps = append(ps, param{
			py: argumentName(when.Name), upstream: when.Name, required: true, typ: argumentType(when.Value),
		})
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].py != ps[j].py {
			return ps[i].py < ps[j].py
		}
		return ps[i].upstream < ps[j].upstream // two only when they clash, and the tool is refused
	})
	return ps
}

// withoutPaging is ps without the paging parameters, which the gateway sets when reading every
// page.
func withoutPaging(ps []param, pg *domain.Paging) []param {
	out := make([]param, 0, len(ps))
	for _, p := range ps {
		switch p.upstream {
		case pg.PageParam, pg.OffsetParam, pg.SizeParam:
			continue
		}
		out = append(out, p)
	}
	return out
}

func addArgs(args map[string]string, ps []param) {
	for _, p := range ps {
		args[p.py] = p.upstream
	}
}

// resultPath is the path of a variant's output: "Result", after the selecting value when there is
// one (GiteaPullRequestReadGetFilesResult).
func resultPath(when *domain.Argument) []string {
	if when == nil {
		return []string{"Result"}
	}
	return []string{pascal(whenText(when.Value)), "Result"}
}

func whenText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return ""
}

// itemType is the element type of the list that ptr (a JSON Pointer into the output, "" for the
// whole value) points to; a nullable list counts as the list. It is object when ptr does not lead
// to a list, which a contract that passed domain.Paging.Check does.
func itemType(t *domain.Type, ptr string) *domain.Type {
	unknown := &domain.Type{Kind: domain.KindObject}
	if ptr != "" {
		for _, tok := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
			if t = field(t, strings.NewReplacer("~1", "/", "~0", "~").Replace(tok)); t == nil {
				return unknown
			}
		}
	}
	if t.Kind == domain.KindUnion {
		for _, o := range t.Options {
			if o.Kind == domain.KindList {
				return o.Elem
			}
		}
	}
	if t.Kind == domain.KindList {
		return t.Elem
	}
	return unknown
}

// field is the type of a record's field, nil if t is not a record or has no such field.
func field(t *domain.Type, name string) *domain.Type {
	for _, f := range t.Fields {
		if f.Name == name {
			return f.Type
		}
	}
	return nil
}

// def is one def line: keyword-only parameters, the optional ones defaulting to "...", and
// **kwargs of type rest unless rest is "".
func def(name string, ps []param, rest, result string) string {
	parts := make([]string, 0, len(ps)+2)
	if len(ps) > 0 {
		parts = append(parts, "*")
	}
	taken := map[string]bool{}
	for _, p := range ps {
		taken[p.py] = true
		a := p.py + ": " + p.typ
		if !p.required {
			a += " = ..."
		}
		parts = append(parts, a)
	}
	if rest != "" {
		kw := "kwargs"
		for taken[kw] {
			kw += "_"
		}
		parts = append(parts, "**"+kw+": "+rest)
	}
	return "def " + name + "(" + strings.Join(parts, ", ") + ") -> " + result + ": ..."
}

// overloads are the def lines of one function: one def as it is, two or more each after an
// @overload line.
func overloads(defs []string) []string {
	if len(defs) < 2 {
		return defs
	}
	lines := make([]string, 0, 2*len(defs))
	for _, d := range defs {
		lines = append(lines, "@overload", d)
	}
	return lines
}

// collision is a Collision and the tools it refuses.
type collision struct {
	Collision
	owners []*toolStubs
}

// findCollisions are the names defined by two or more tools and the arguments that clash within a
// tool, sorted by name.
func findCollisions(stubs []*toolStubs) []collision {
	byName := map[string][]*toolStubs{}
	var names []string
	var out []collision
	for _, s := range stubs {
		for _, n := range s.names {
			if len(byName[n]) == 0 {
				names = append(names, n)
			}
			byName[n] = append(byName[n], s) // a tool's own names are distinct
		}
		for _, py := range s.clashes {
			out = append(out, collision{
				Collision: Collision{Name: s.fn + "(" + py + ")", Tools: []string{s.owner}},
				owners:    []*toolStubs{s},
			})
		}
	}
	for _, n := range names {
		owners := byName[n]
		if len(owners) < 2 {
			continue
		}
		tools := make([]string, len(owners))
		for i, s := range owners {
			tools[i] = s.owner
		}
		sort.Strings(tools)
		out = append(out, collision{Collision: Collision{Name: n, Tools: tools}, owners: owners})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return strings.Join(out[i].Tools, "\x00") < strings.Join(out[j].Tools, "\x00")
	})
	return out
}
