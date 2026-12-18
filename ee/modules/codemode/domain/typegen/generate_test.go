// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package typegen

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

var update = flag.Bool("update", false, "rewrite the golden .pyi files")

const testDigest = "4f1c0a5e9b3d7c2a6e8f0b1d3c5a7e9f2b4d6f8a0c1e3a5c7e9b1d3f5a7c9e0b"

// The golden files are also what the sandbox's type checker is run against (ee/code-runner).
func TestGenerateGolden(t *testing.T) {
	for _, name := range []string{"plain", "variants", "paging", "nested"} {
		t.Run(name, func(t *testing.T) {
			out, collisions := Generate(loadTools(t, name), testDigest)
			if len(collisions) > 0 {
				t.Fatalf("collisions: %v", collisions)
			}
			if first, _, _ := strings.Cut(out.Stubs, "\n"); first != "# codemode-stubs v1 sha256:"+testDigest {
				t.Fatalf("first line %q", first)
			}
			path := "testdata/" + name + ".golden.pyi"
			if *update { // the embedded copy is the old one until the next build
				if err := os.WriteFile(path, []byte(out.Stubs), 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := testdata.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if out.Stubs != string(want) {
				t.Errorf("stubs differ from %s (go test -run TestGenerateGolden -update):\n%s", path, out.Stubs)
			}
		})
	}
}

func TestGeneratePagingFunctions(t *testing.T) {
	out, _ := Generate(loadTools(t, "paging"), testDigest)
	want := []Function{
		{
			Name: "gitea_list_pull_requests", Server: "gitea", Tool: "list_pull_requests",
			Args: map[string]string{"owner": "owner", "page": "page", "per_page": "per_page", "repo": "repo", "state": "state"},
		},
		{
			Name: "gitea_list_pull_requests_all", Server: "gitea", Tool: "list_pull_requests", All: true,
			Args: map[string]string{"owner": "owner", "repo": "repo", "state": "state"},
		},
		{
			Name: "gitea_pull_request_read", Server: "gitea", Tool: "pull_request_read",
			Args: map[string]string{"index": "index", "method": "method", "owner": "owner", "page": "page", "perPage": "perPage", "repo": "repo"},
		},
		{
			Name: "gitea_pull_request_read_all", Server: "gitea", Tool: "pull_request_read", All: true,
			Args: map[string]string{"index": "index", "method": "method", "owner": "owner", "repo": "repo"},
		},
		{
			Name: "youtrack_search_issues", Server: "youtrack", Tool: "search_issues",
			Args: map[string]string{"limit": "limit", "offset": "offset", "query": "query"},
		},
		{
			Name: "youtrack_search_issues_all", Server: "youtrack", Tool: "search_issues", All: true,
			Args: map[string]string{"query": "query"},
		},
	}
	if !reflect.DeepEqual(out.Functions, want) {
		t.Fatalf("functions\n got %+v\nwant %+v", out.Functions, want)
	}
	for _, line := range strings.Split(out.Stubs, "\n") {
		if strings.HasPrefix(line, "def gitea_list_pull_requests_all(") &&
			(strings.Contains(line, "page") || strings.Contains(line, "per_page")) {
			t.Errorf("_all takes a paging argument: %s", line)
		}
	}
}

func TestFunctionName(t *testing.T) {
	for _, c := range []struct{ server, tool, want string }{
		{"my-git", "list.prs", "my_git_list_prs"},
		{"gitea", "list_pull_requests", "gitea_list_pull_requests"},
		{"a", "é b", "a___b"},
		{"1git", "x", "_1git_x"},
		{"", "", "_"},
	} {
		if got := FunctionName(c.server, c.tool); got != c.want {
			t.Errorf("FunctionName(%q, %q) = %q, want %q", c.server, c.tool, got, c.want)
		}
	}
}

func TestArgumentNames(t *testing.T) {
	for arg, want := range map[string]string{
		"from": "from_", "x-id": "x_id_", "class": "class_", "owner": "owner", "_x": "_x",
		"perPage": "perPage", "1st": "_1st_", "": "_", "é": "__", "__debug__": "__debug___", "match": "match",
	} {
		if got := argumentName(arg); got != want {
			t.Errorf("argumentName(%q) = %q, want %q", arg, got, want)
		}
	}
	in := `{"type":"object","required":["from"],"properties":{"from":{"type":"string"},"x-id":{"type":"integer"},"owner":{"type":"string"}}}`
	out, collisions := Generate([]Tool{tool(t, "git", "log", in, `{"type":"object"}`, nil)}, testDigest)
	if len(collisions) > 0 {
		t.Fatal(collisions)
	}
	want := map[string]string{"from_": "from", "x_id_": "x-id", "owner": "owner"}
	if got := out.Functions[0].Args; !reflect.DeepEqual(got, want) {
		t.Fatalf("Args = %v, want %v", got, want)
	}
	if !strings.Contains(out.Stubs, "def git_log(*, from_: str, owner: str = ..., x_id_: int = ...) -> dict[str, object]: ...\n") {
		t.Fatalf("def:\n%s", out.Stubs)
	}
}

func TestCollisions(t *testing.T) {
	in, outSchema := `{"type":"object","properties":{"page":{"type":"integer"}}}`, `{"type":"array"}`
	pg := &domain.Paging{Kind: "page", PageParam: "page", SizeParam: "page", MaxSize: 10}
	for _, c := range []struct {
		name  string
		tools []Tool
		want  []Collision
	}{
		{"similar slugs", []Tool{
			tool(t, "my_git", "list", in, outSchema, nil),
			tool(t, "my-git", "list", in, outSchema, nil),
			tool(t, "other", "list", in, outSchema, nil),
		}, []Collision{{Name: "my_git_list", Tools: []string{"my-git.list", "my_git.list"}}}},
		{"paged list and list_all", []Tool{
			tool(t, "git", "list", in, outSchema, pg),
			tool(t, "git", "list_all", in, outSchema, nil),
			tool(t, "other", "list", in, outSchema, nil),
		}, []Collision{{Name: "git_list_all", Tools: []string{"git.list", "git.list_all"}}}},
		{"type names", []Tool{
			tool(t, "a", "b", in, `{"type":"object","properties":{}}`, nil),
			tool(t, "a", "_b", in, `{"type":"object","properties":{}}`, nil),
			tool(t, "other", "list", in, outSchema, nil),
		}, []Collision{{Name: "ABResult", Tools: []string{"a._b", "a.b"}}}},
		{"arguments of one tool", []Tool{
			tool(t, "git", "log", `{"type":"object","properties":{"x-id":{"type":"string"},"x_id_":{"type":"string"}}}`, outSchema, nil),
			tool(t, "other", "list", in, outSchema, nil),
		}, []Collision{{Name: "git_log(x_id_)", Tools: []string{"git.log"}}}},
		{"same tool twice", []Tool{
			tool(t, "git", "log", in, outSchema, nil),
			tool(t, "git", "log", in, outSchema, nil),
			tool(t, "other", "list", in, outSchema, nil),
		}, []Collision{{Name: "git_log", Tools: []string{"git.log", "git.log"}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, got := Generate(c.tools, testDigest)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("collisions\n got %+v\nwant %+v", got, c.want)
			}
			if names := functionNames(out.Functions); !reflect.DeepEqual(names, []string{"other_list"}) {
				t.Fatalf("functions %v, want only other_list", names)
			}
			for _, coll := range c.want {
				fn, _, _ := strings.Cut(coll.Name, "(")
				if strings.Contains(out.Stubs, fn) {
					t.Fatalf("the stubs still name %s:\n%s", fn, out.Stubs)
				}
			}
		})
	}
}

// Review Focus 1 and 2: a literal or a field name cannot leave its string, and a field that is not
// a Python identifier keeps its real name as a key.
func TestEscaping(t *testing.T) {
	out, _ := Generate(loadTools(t, "nested"), testDigest)
	for _, want := range []string{
		`"content-type": Literal["a\"b\n\\c \u00e9"]`,
		`"class": NotRequired[Literal["public", "private", 1, True, None]]`,
	} {
		if !strings.Contains(out.Stubs, want) {
			t.Errorf("stubs lack %s:\n%s", want, out.Stubs)
		}
	}
	checkStubText(t, out.Stubs)

	for in, want := range map[string]string{
		"a\"b\n\\c é":      `"a\"b\n\\c \u00e9"`,
		"\r\t\x00\x7f":     `"\r\t\x00\x7f"`,
		"😀":                `"\U0001f600"`,
		"\xff":             `"\ufffd"`,
		"\"\"\"; import x": `"\"\"\"; import x"`,
	} {
		if got := pyString(in); got != want {
			t.Errorf("pyString(%q) = %s, want %s", in, got, want)
		}
	}
}

// The digest is the caller's, but a broken one still cannot add a line.
func TestDigestEscaped(t *testing.T) {
	out, _ := Generate(nil, "x\nimport os")
	if out.Stubs != "# codemode-stubs v1 sha256:x\\nimport os\n"+imports+"\n" {
		t.Fatalf("stubs %q", out.Stubs)
	}
}

func TestInputShapes(t *testing.T) {
	out := `{"type":"object","properties":{}}`
	for _, c := range []struct{ name, input, want string }{
		{"no properties", `{"type":"object"}`, "def s_t(**kwargs: object) -> STResult: ..."},
		{"typed extra arguments", `{"type":"object","additionalProperties":{"type":"integer"}}`, "def s_t(**kwargs: int) -> STResult: ..."},
		{"no arguments", `{"type":"object","properties":{}}`, "def s_t() -> STResult: ..."},
		{"not a record", `{"type":"string"}`, "def s_t(**kwargs: object) -> STResult: ..."},
		{"unreadable", `{"type":`, "def s_t(**kwargs: object) -> STResult: ..."},
		{"unsupported root", `{"allOf":[]}`, "def s_t(**kwargs: object) -> STResult: ..."},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _ := Generate([]Tool{tool(t, "s", "t", c.input, out, nil)}, testDigest)
			if !strings.Contains(got.Stubs, "\n"+c.want+"\n") {
				t.Fatalf("want %s in\n%s", c.want, got.Stubs)
			}
		})
	}
}

func TestSelectingArgument(t *testing.T) {
	variant := func(when *domain.Argument) domain.Variant {
		return domain.Variant{When: when, OutputType: &domain.Type{Kind: domain.KindString}}
	}
	for _, c := range []struct {
		name, input string
		variants    []domain.Variant
		want        []string
	}{
		{
			"integers and booleans", `{"type":"object","properties":{"n":{"type":"integer"},"b":{"type":"boolean"}}}`,
			[]domain.Variant{variant(&domain.Argument{Name: "n", Value: json.Number("2")}), variant(&domain.Argument{Name: "n", Value: json.Number("3.0")})},
			[]string{"@overload", "def s_t(*, b: bool = ..., n: Literal[2]) -> str: ...", "@overload", "def s_t(*, b: bool = ..., n: Literal[3]) -> str: ..."},
		},
		{
			"a fraction", `{"type":"object","properties":{"x":{"type":"number"}}}`,
			[]domain.Variant{variant(&domain.Argument{Name: "x", Value: json.Number("1.5")})},
			[]string{"def s_t(*, x: float) -> str: ..."},
		},
		{
			"a boolean", `{"type":"object","properties":{}}`,
			[]domain.Variant{variant(&domain.Argument{Name: "on", Value: true}), variant(&domain.Argument{Name: "on", Value: false})},
			[]string{"@overload", "def s_t(*, on: Literal[True]) -> str: ...", "@overload", "def s_t(*, on: Literal[False]) -> str: ..."},
		},
		{
			"named kwargs", `{"type":"object"}`,
			[]domain.Variant{variant(&domain.Argument{Name: "kwargs", Value: "a"})},
			[]string{`def s_t(*, kwargs: Literal["a"], **kwargs_: object) -> str: ...`},
		},
		{
			"no output type", `{"type":"object","properties":{}}`,
			[]domain.Variant{{}},
			[]string{"def s_t() -> object: ..."},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			tl := Tool{Server: "s", InputSchema: json.RawMessage(c.input), Contract: domain.Contract{Tool: "t", Variants: c.variants}}
			got, _ := Generate([]Tool{tl}, testDigest)
			lines := strings.Split(strings.TrimSuffix(got.Stubs, "\n"), "\n")[2:]
			if !reflect.DeepEqual(lines, c.want) {
				t.Fatalf("lines\n got %q\nwant %q", lines, c.want)
			}
		})
	}
}

func TestTypeNames(t *testing.T) {
	// foo.bar and fooBar both give ...FooBar: the one named second (fields are sorted) is numbered,
	// within the tool. Pascal keeps a run that starts with a digit as it is ("1s").
	output := `{"type":"object","properties":{
		"fooBar":{"type":"object","properties":{}},
		"foo":{"type":"object","properties":{"bar":{"type":"object","properties":{}}}},
		"opt":{"type":["array","object","null"],"items":{"type":"integer"},"properties":{}},
		"m":{"type":"object","additionalProperties":{"type":"object","properties":{}}}}}`
	got, _ := Generate([]Tool{tool(t, "1s", "t", `{"type":"object","properties":{}}`, output, nil)}, testDigest)
	for _, want := range []string{
		`_1sTResultFooBar = TypedDict("_1sTResultFooBar", {})`,
		`_1sTResultFoo = TypedDict("_1sTResultFoo", {"bar": NotRequired[_1sTResultFooBar]})`,
		`_1sTResultFooBar2 = TypedDict("_1sTResultFooBar2", {})`,
		`"fooBar": NotRequired[_1sTResultFooBar2]`,
		`_1sTResultOptOption2 = TypedDict("_1sTResultOptOption2", {})`,
		`"opt": NotRequired[list[int] | _1sTResultOptOption2 | None]`,
		`"m": NotRequired[dict[str, _1sTResultMValue]]`,
		"def _1s_t() -> _1sTResult: ...",
	} {
		if !strings.Contains(got.Stubs, want) {
			t.Errorf("stubs lack %s:\n%s", want, got.Stubs)
		}
	}
	checkStubText(t, got.Stubs)
}

func TestItemType(t *testing.T) {
	out := schemaType(t, `{"type":"object","properties":{"a/b":{"type":"object","properties":{"x~y":{"type":["null","array"],"items":{"type":"string"}}}},"n":{"type":"integer"}}}`)
	for ptr, want := range map[string]domain.Kind{
		"/a~1b/x~0y": domain.KindString,
		"/n":         domain.KindObject,
		"/missing":   domain.KindObject,
		"":           domain.KindObject,
	} {
		if got := itemType(out, ptr).Kind; got != want {
			t.Errorf("itemType(%q) = %v, want %v", ptr, got, want)
		}
	}
}

func TestToolWithoutVariantsIsLeftOut(t *testing.T) {
	out, collisions := Generate([]Tool{{Server: "s", Contract: domain.Contract{Tool: "t"}}}, testDigest)
	if len(out.Functions) != 0 || len(collisions) != 0 || strings.Count(out.Stubs, "\n") != 2 {
		t.Fatalf("got %+v %v", out, collisions)
	}
}

// Shuffling the tools, the order of every JSON object's members and the order of fields never
// changes a byte of the output.
func TestGenerateDeterministic(t *testing.T) {
	cases := []string{"plain", "variants", "paging", "nested"}
	var base []Tool
	for _, c := range cases {
		base = append(base, loadTools(t, c)...)
	}
	want, wantColl := Generate(base, testDigest)
	rng := noise(0x9e3779b97f4a7c15)
	for i := range 50 {
		var tools []Tool
		for _, c := range cases {
			tools = append(tools, shuffledTools(t, c, &rng)...)
		}
		rng.shuffle(len(tools), func(a, b int) { tools[a], tools[b] = tools[b], tools[a] })
		got, gotColl := Generate(tools, testDigest)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotColl, wantColl) {
			t.Fatalf("permutation %d changed the output:\n%s", i, got.Stubs)
		}
	}
}

// shuffledTools loads a fixture with every JSON object re-encoded in a random member order.
func shuffledTools(t *testing.T, name string, rng *noise) []Tool {
	t.Helper()
	tools := loadTools(t, name)
	for i := range tools {
		tools[i].InputSchema = shuffleJSON(t, tools[i].InputSchema, rng)
		for j := range tools[i].Contract.Variants {
			v := &tools[i].Contract.Variants[j]
			v.Output = shuffleJSON(t, v.Output, rng)
			v.OutputType = schemaType(t, string(v.Output))
		}
	}
	return tools
}

func shuffleJSON(t *testing.T, raw []byte, rng *noise) json.RawMessage {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	writeShuffled(&b, v, rng)
	return b.Bytes()
}

func writeShuffled(b *bytes.Buffer, v any, rng *noise) {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		rng.shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			writeShuffled(b, x[k], rng)
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeShuffled(b, e, rng)
		}
		b.WriteByte(']')
	default:
		eb, _ := json.Marshal(x)
		b.Write(eb)
	}
}

// Untrusted field names cannot make type names (repeated wherever the type is used) unbounded, and
// many names cut to the same prefix are numbered in one pass.
func TestTypeNamesBounded(t *testing.T) {
	long := strings.Repeat("a", 1000)
	nested := `{"type":"object","properties":{}}`
	for range 4 {
		nested = `{"type":"object","properties":{"` + long + `":` + nested + `}}`
	}
	props := []string{`"` + long + `":` + nested}
	for i := range 300 {
		props = append(props, `"`+strings.Repeat("b", 64)+strconv.Itoa(i)+`":{"type":"object","properties":{}}`)
	}
	output := `{"type":"object","properties":{` + strings.Join(props, ",") + `}}`
	got, _ := Generate([]Tool{tool(t, "s", "t", `{"type":"object","properties":{}}`, output, nil)}, testDigest)
	if len(got.Refused) > 0 {
		t.Fatal(got.Refused)
	}
	checkStubText(t, got.Stubs)
	seen := map[string]bool{}
	for _, line := range strings.Split(got.Stubs, "\n") {
		name, _, ok := strings.Cut(line, " = TypedDict(")
		if !ok {
			continue
		}
		if len(name) > maxTypeNameBytes+3 {
			t.Errorf("type name of %d bytes: %s", len(name), name)
		}
		if seen[name] {
			t.Errorf("type %s defined twice", name)
		}
		seen[name] = true
	}
	if len(seen) != 306 { // the root, five nested records and 300 siblings
		t.Fatalf("%d types, want 306", len(seen))
	}
	for _, want := range []string{"STResult" + "B" + strings.Repeat("b", 63), "STResult" + "B" + strings.Repeat("b", 63) + "300"} {
		if !seen[want] {
			t.Errorf("no type %s", want)
		}
	}
	if p := pascal(long); len(p) != maxSegmentBytes {
		t.Errorf("pascal kept %d bytes", len(p))
	}
}

// Every variant's def repeats the arguments: a tool whose stubs would pass 256 KiB is refused on
// its own, and the others are written.
func TestToolOverBudgetIsRefused(t *testing.T) {
	enum := make([]string, 200)
	for i := range enum {
		enum[i] = `"` + strings.Repeat("v", 60) + strconv.Itoa(i) + `"`
	}
	input := `{"type":"object","properties":{"a":{"enum":[` + strings.Join(enum, ",") + `]},"b":{"enum":[` + strings.Join(enum, ",") + `]},"m":{"type":"integer"}}}`
	variants := make([]domain.Variant, 32)
	for i := range variants {
		variants[i] = domain.Variant{When: &domain.Argument{Name: "m", Value: json.Number(strconv.Itoa(i))}, OutputType: &domain.Type{Kind: domain.KindString}}
	}
	big := Tool{Server: "s", InputSchema: json.RawMessage(input), Contract: domain.Contract{Tool: "big", Variants: variants}}
	small := tool(t, "s", "small", `{"type":"object","properties":{}}`, `{"type":"object","properties":{}}`, nil)
	out, collisions := Generate([]Tool{big, small}, testDigest)
	if len(collisions) > 0 {
		t.Fatal(collisions)
	}
	if want := []Refusal{{Tool: "s.big", Reason: ReasonTooLarge}}; !reflect.DeepEqual(out.Refused, want) {
		t.Fatalf("refused %v, want %v", out.Refused, want)
	}
	if names := functionNames(out.Functions); !reflect.DeepEqual(names, []string{"s_small"}) || strings.Contains(out.Stubs, "s_big") {
		t.Fatalf("functions %v, stubs:\n%s", names, out.Stubs)
	}
	// Under the budget the same arguments are fine.
	big.Contract.Variants = variants[:2]
	if out, _ := Generate([]Tool{big}, testDigest); len(out.Refused) > 0 || len(out.Functions) != 1 {
		t.Fatalf("two variants: %+v", out.Refused)
	}
}

// A slug or tool starting with "_" could make a Python special name such as __debug__ (which
// cannot even be bound) or __import__: such a tool is refused, and collides with nothing.
func TestReservedFunctionNames(t *testing.T) {
	in, out := `{"type":"object","properties":{}}`, `{"type":"object","properties":{}}`
	got, collisions := Generate([]Tool{
		tool(t, "", "_debug__", in, out, nil),
		tool(t, "_", "import__", in, out, nil),
		tool(t, "", "_x", in, out, nil),
	}, testDigest)
	want := []Refusal{{Tool: "._debug__", Reason: ReasonReserved}, {Tool: "_.import__", Reason: ReasonReserved}}
	if len(collisions) > 0 || !reflect.DeepEqual(got.Refused, want) {
		t.Fatalf("refused %v, collisions %v", got.Refused, collisions)
	}
	if names := functionNames(got.Functions); !reflect.DeepEqual(names, []string{"__x"}) {
		t.Fatalf("functions %v", names)
	}
}
