package http

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The request bodies are read the way the TypeScript server reads them: JSON.parse into a tree,
// then a zod schema over the tree. A tree rather than a struct decode keeps what zod sees and a
// Go struct would lose: the order of members (extraAuthorizeParams is ordered), duplicate members
// (JSON.parse keeps the last value), `{}` apart from absent, and all the problems of a body at
// once, so that the first one in schema order can be reported.

type nodeKind uint8

const (
	kindNull nodeKind = iota
	kindBool
	kindNumber
	kindString
	kindArray
	kindObject
)

// zodName is how zod names the type of a value in "expected x, received y".
func (k nodeKind) zodName() string {
	return [...]string{"null", "boolean", "number", "string", "array", "object"}[k]
}

// node is one JSON value. For a number, str is its source text.
type node struct {
	kind  nodeKind
	str   string
	items []*node
	keys  []string // object members in document order, duplicates kept
	vals  []*node
}

// member is the value of an object member: the LAST one when the key is repeated, as JSON.parse
// does; nil when absent.
func (n *node) member(key string) *node {
	for i := len(n.keys) - 1; i >= 0; i-- {
		if n.keys[i] == key {
			return n.vals[i]
		}
	}
	return nil
}

func readNode(dec *jsontext.Decoder) (*node, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch tok.Kind() {
	case 'n':
		return &node{kind: kindNull}, nil
	case 't', 'f':
		return &node{kind: kindBool, str: tok.String()}, nil
	case '"':
		return &node{kind: kindString, str: tok.String()}, nil
	case '0':
		return &node{kind: kindNumber, str: tok.String()}, nil
	case '[':
		n := &node{kind: kindArray, items: []*node{}}
		for dec.PeekKind() != ']' {
			item, err := readNode(dec)
			if err != nil {
				return nil, err
			}
			n.items = append(n.items, item)
		}
		_, err := dec.ReadToken()
		return n, err
	case '{':
		n := &node{kind: kindObject}
		for dec.PeekKind() != '}' {
			keyTok, err := dec.ReadToken()
			if err != nil {
				return nil, err
			}
			key := keyTok.String() // a token is valid only until the next read
			val, err := readNode(dec)
			if err != nil {
				return nil, err
			}
			n.keys, n.vals = append(n.keys, key), append(n.vals, val)
		}
		_, err := dec.ReadToken()
		return n, err
	}
	return nil, errors.New("unexpected token")
}

// readTree parses a whole body. Invalid UTF-8 is replaced and duplicate members are kept, as
// JSON.parse does.
func readTree(raw []byte) (*node, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	n, err := readNode(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, errors.New("data after the value")
	}
	return n, nil
}

// readBody is the body as a tree: an empty (or blank) body is `{}`, a body that is not JSON is
// invalid_request "body is not valid JSON", and one cut by the body limit is the limit's answer.
func readBody(r *http.Request) (*node, error) {
	var raw []byte
	if r.Body != nil {
		var err error
		if raw, err = io.ReadAll(r.Body); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return nil, err
			}
			return nil, httpx.InvalidRequest("body could not be read")
		}
	}
	// Request.text() decodes UTF-8 and so drops one leading byte order mark. Only then does the
	// body count as empty when JavaScript's trim() leaves nothing; otherwise JSON.parse sees the
	// raw text (a leading no-break space is not JSON white space).
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if kernel.JSTrim(string(raw)) == "" {
		raw = []byte("{}")
	}
	n, err := readTree(raw)
	if err != nil {
		return nil, httpx.InvalidRequest("body is not valid JSON")
	}
	return n, nil
}

// issue is one problem of a body: the dotted path as zod reports it ("" for the whole body).
type issue struct{ path, msg string }

func (i issue) err() error {
	if i.path == "" {
		return httpx.InvalidRequest(i.msg)
	}
	return httpx.InvalidRequest(i.path + ": " + i.msg)
}

func join(base, key string) string {
	if base == "" {
		return key
	}
	return base + "." + key
}

// shape collects the type and presence problems of a body (the part of a zod schema that is not
// a limit).
type shape struct{ issues []issue }

func (s *shape) add(path, msg string) { s.issues = append(s.issues, issue{path, msg}) }

// object is the member's object, or nil with an issue (absent, null and other types alike).
func (s *shape) object(parent *node, base, key string) *node {
	p := join(base, key)
	n := parent.member(key)
	switch {
	case n == nil:
		s.add(p, "is required")
	case n.kind != kindObject:
		s.add(p, "expected an object")
	default:
		return n
	}
	return nil
}

// text checks a string value; a NUL cannot be stored (Postgres refuses it), so it is a refusal
// here, where the TypeScript server would answer 500.
func (s *shape) text(n *node, path string) (string, bool) {
	v, ok := s.anyText(n, path)
	if ok && strings.ContainsRune(v, 0) {
		s.add(path, "must not contain a NUL character")
		return "", false
	}
	return v, ok
}

// anyText is a string that may hold a NUL: for the fields whose domain pattern refuses it with
// its own answer (slug, header name, header template), as TypeScript does, and for `secret`, which
// is sealed as bytes (the reference accepts a NUL there).
func (s *shape) anyText(n *node, path string) (string, bool) {
	switch {
	case n == nil:
		s.add(path, "is required")
	case n.kind != kindString:
		s.add(path, "expected a string")
	default:
		return n.str, true
	}
	return "", false
}

func (s *shape) str(parent *node, base, key string) string {
	v, _ := s.text(parent.member(key), join(base, key))
	return v
}

// patterned is str for a field the domain checks against a pattern that refuses a NUL itself.
func (s *shape) patterned(parent *node, base, key string) string {
	v, _ := s.anyText(parent.member(key), join(base, key))
	return v
}

// optionalStr is z.string().optional(): absent is nil; null is not a string.
func (s *shape) optionalStr(parent *node, base, key string) *string {
	n := parent.member(key)
	if n == nil {
		return nil
	}
	if v, ok := s.text(n, join(base, key)); ok {
		return &v
	}
	return nil
}

// strList is z.array(z.string()).max(limit): every element of a list within the limit is checked
// and a wrong one is its own issue; an oversized list is not looked into (zod reports only the
// array). Wrong entries stay in the list as a placeholder so that the limit check counts them.
func (s *shape) strList(n *node, path string, limit int) []string {
	out := []string{}
	switch {
	case n == nil:
		s.add(path, "is required")
	case n.kind != kindArray:
		s.add(path, "expected an array")
	default:
		for i, item := range n.items {
			if len(n.items) > limit {
				out = append(out, "x")
			} else if v, ok := s.text(item, path+"."+strconv.Itoa(i)); ok {
				out = append(out, v)
			} else {
				out = append(out, "x")
			}
		}
	}
	return out
}

// maxExactInt is the largest magnitude a JavaScript number holds as an exact integer, far above
// every limit of the contract; larger values are clamped so that the limit check refuses them.
const maxExactInt = 1 << 53

// integer is z.number().int(): a JSON number with an integral value (1000.0 and 1e3 count).
func (s *shape) integer(n *node, path string) (int, bool) {
	if n.kind != kindNumber {
		s.add(path, "expected a number")
		return 0, false
	}
	f, err := strconv.ParseFloat(n.str, 64)
	switch {
	case err != nil && !errors.Is(err, strconv.ErrRange), math.IsInf(f, 0), math.IsNaN(f):
		s.add(path, "expected a finite number")
		return 0, false
	case f != math.Trunc(f):
		s.add(path, "expected an integer")
		return 0, false
	}
	return int(math.Max(-maxExactInt, math.Min(maxExactInt, f))), true
}

func (s *shape) authMode(parent *node) domain.AuthMode {
	none := domain.AuthMode{Kind: domain.AuthNone}
	n := parent.member("auth")
	switch {
	case n == nil:
		s.add("auth", "is required")
		return none
	case n.kind != kindObject:
		s.add("auth", "expected an object")
		return none
	}
	kind := n.member("kind")
	if kind == nil || kind.kind != kindString {
		s.add("auth.kind", "must be one of none, shared_secret, pat_user, oauth_user")
		return none
	}
	mode := domain.AuthMode{Kind: domain.AuthKind(kind.str)}
	switch mode.Kind {
	case domain.AuthNone:
	case domain.AuthSharedSecret, domain.AuthPATUser:
		mode.Header, mode.Template = s.patterned(n, "auth", "header"), s.patterned(n, "auth", "template")
	case domain.AuthOAuthUser:
		// The members of the union's branch in schema order: kind, oauth, header, template.
		mode.OAuth = s.oauth(n)
		mode.Header, mode.Template = s.patterned(n, "auth", "header"), s.patterned(n, "auth", "template")
	default:
		s.add("auth.kind", "must be one of none, shared_secret, pat_user, oauth_user")
		return none
	}
	return mode
}

func (s *shape) oauth(auth *node) *domain.OAuthClientConfig {
	o := s.object(auth, "auth", "oauth")
	if o == nil {
		return nil
	}
	const base = "auth.oauth"
	cfg := &domain.OAuthClientConfig{
		AuthorizeURL: s.str(o, base, "authorizeUrl"),
		TokenURL:     s.str(o, base, "tokenUrl"),
		RevokeURL:    s.optionalStr(o, base, "revokeUrl"),
		ClientID:     s.str(o, base, "clientId"),
		Scopes:       s.strList(o.member("scopes"), base+".scopes", 50),
	}
	if extra := o.member("extraAuthorizeParams"); extra != nil {
		cfg.ExtraAuthorizeParams = s.params(extra, base+".extraAuthorizeParams")
	}
	return cfg
}

// params is z.record(z.string(), z.string()) as an ordered list, with the semantics of a
// JavaScript object: a repeated key keeps its FIRST position and its LAST value. `{}` is an
// empty, non-nil list.
func (s *shape) params(n *node, path string) []domain.AuthorizeParam {
	if n.kind != kindObject {
		s.add(path, "expected an object")
		return nil
	}
	out := []domain.AuthorizeParam{}
	last := map[string]int{}
	for i, key := range n.keys {
		last[key] = i
	}
	seen := map[string]bool{}
	for _, key := range n.keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		// Only the last value of a repeated key exists in a JavaScript object.
		if value, ok := s.text(n.vals[last[key]], path+"."+key); ok {
			out = append(out, domain.AuthorizeParam{Key: key, Value: value})
		}
	}
	return out
}

func (s *shape) access(parent *node) domain.Access {
	all := domain.Access{Kind: domain.AccessAll}
	n := parent.member("access")
	switch {
	case n == nil:
		s.add("access", "is required")
		return all
	case n.kind != kindObject:
		s.add("access", "expected an object")
		return all
	}
	kind := n.member("kind")
	if kind != nil && kind.kind == kindString {
		switch domain.AccessKind(kind.str) {
		case domain.AccessAll:
			return all
		case domain.AccessGroups:
			a := domain.Access{Kind: domain.AccessGroups, Groups: s.strList(n.member("groups"), "access.groups", 100)}
			// users is optional: absent is nobody, null is not an array.
			if users := n.member("users"); users != nil {
				a.Users = s.strList(users, "access.users", domain.MaxAccessUsers)
			}
			return a
		}
	}
	s.add("access.kind", "must be one of all, groups")
	return all
}

// fields is the editable part of a server (ServerFields of the contract). An a2a server has no
// address and no auth settings of its own, so it may leave both out.
func (s *shape) fields(root *node) app.ServerFields {
	f := app.ServerFields{
		Name:        s.str(root, "", "name"),
		Description: s.str(root, "", "description"),
	}
	if kind := s.optionalStr(root, "", "kind"); kind != nil {
		f.Kind = domain.ServerKind(*kind)
	}
	if id := s.optionalStr(root, "", "agentId"); id != nil {
		f.AgentID = *id
	}
	a2a := f.Kind == domain.KindA2A
	if !a2a || root.member("url") != nil {
		f.URL = s.str(root, "", "url")
	}
	f.Auth = domain.AuthMode{Kind: domain.AuthNone}
	if !a2a || root.member("auth") != nil {
		f.Auth = s.authMode(root)
	}
	f.Access = s.access(root)
	// An absent timeout is the default; null is not a number. An absent or null limit is none.
	if n := root.member("timeoutMs"); n != nil {
		if v, ok := s.integer(n, "timeoutMs"); ok {
			f.TimeoutMs = &v
		}
	}
	if n := root.member("dailyLimit"); n != nil && n.kind != kindNull {
		if v, ok := s.integer(n, "dailyLimit"); ok {
			f.DailyLimit = &v
		}
	}
	if n := root.member("newTools"); n != nil {
		// Any other string is refused by the use case.
		if v, ok := s.text(n, "newTools"); ok {
			newTools := domain.NewTools(v)
			f.NewTools = &newTools
		}
	}
	if n := root.member("openToEcosystem"); n != nil {
		if n.kind != kindBool {
			s.add("openToEcosystem", httpx.InvalidType("boolean", n.kind.zodName()))
		} else {
			open := n.str == "true"
			f.OpenToEcosystem = &open
		}
	}
	return f
}

// Where a path stands in the schema, for ordering issues the way zod reports them (object
// members in schema order, array elements before the array's own check).
var (
	rootOrder   = []string{"kind", "agentId", "name", "description", "url", "auth", "access", "timeoutMs", "dailyLimit", "newTools", "openToEcosystem", "slug", "secret"}
	authOrder   = []string{"kind", "oauth", "header", "template"}
	oauthOrder  = []string{"authorizeUrl", "tokenUrl", "revokeUrl", "clientId", "scopes", "extraAuthorizeParams"}
	accessOrder = []string{"kind", "groups", "users"}
)

func indexOf(order []string, seg string) int {
	for i, s := range order {
		if s == seg {
			return i
		}
	}
	return len(order)
}

func rankOf(path string) []int {
	if path == "" {
		return nil
	}
	var rank []int
	scope := "root"
	segs := strings.Split(path, ".")
	for i := 0; i < len(segs); i++ {
		seg := segs[i]
		switch scope {
		case "root":
			rank = append(rank, indexOf(rootOrder, seg))
			if seg == "auth" || seg == "access" {
				scope = seg
			} else {
				scope = "leaf"
			}
		case "auth":
			rank = append(rank, indexOf(authOrder, seg))
			scope = "leaf"
			if seg == "oauth" {
				scope = "oauth"
			}
		case "oauth":
			rank = append(rank, indexOf(oauthOrder, seg))
			scope = "leaf"
			switch seg {
			case "scopes":
				scope = "list"
			case "extraAuthorizeParams":
				// The rest is a key, which may itself hold dots; keys keep the order they were found in.
				return append(rank, 0)
			}
		case "access":
			rank = append(rank, indexOf(accessOrder, seg))
			scope = "leaf"
			if seg == "groups" || seg == "users" {
				scope = "list"
			}
		case "list":
			n, _ := strconv.Atoi(seg)
			rank = append(rank, n)
			scope = "leaf"
		default:
			rank = append(rank, 0)
		}
	}
	return rank
}

// before reports whether rank a comes before rank b. A path that is the parent of another comes
// after its children (the length check of an array follows the checks of its elements).
func before(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) > len(b)
}

// allIssues is every problem of a body in schema order: the shape problems together with the
// limit problems of the application layer for the same values; a limit problem at or under the
// path of a shape problem is dropped (zod says one thing about a value). Ties keep the order they
// were found in (shape first).
func allIssues(shapeIssues []issue, limits []app.Issue) []issue {
	all := append([]issue{}, shapeIssues...)
next:
	for _, l := range limits {
		for _, s := range shapeIssues {
			if l.Path == s.path || strings.HasPrefix(l.Path, s.path+".") {
				continue next
			}
		}
		all = append(all, issue{l.Path, l.Message})
	}
	ranks := make([][]int, len(all))
	for i, x := range all {
		ranks[i] = rankOf(x.path)
	}
	idx := make([]int, len(all))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return before(ranks[idx[i]], ranks[idx[j]]) })
	out := make([]issue, len(all))
	for i, k := range idx {
		out[i] = all[k]
	}
	return out
}

// parseServer is the one decoder of a server definition: every issue in schema order, and the
// input (valid only when there are none). create adds slug and secret (the REST create body);
// withSlug without secret is a server file; neither is a PUT body.
func parseServer(root *node, create, withSlug bool) (app.ServerInput, kernel.Secret, []issue) {
	if root.kind != kindObject {
		return app.ServerInput{}, kernel.Secret{}, []issue{{"", "expected an object"}}
	}
	var s shape
	in := app.ServerInput{Fields: s.fields(root)}
	var secret kernel.Secret
	if create || withSlug {
		in.Slug = s.patterned(root, "", "slug")
	}
	if create {
		if n := root.member("secret"); n != nil && n.kind != kindNull {
			if v, ok := s.anyText(n, "secret"); ok { // sealed as bytes: a NUL is fine
				secret = kernel.NewSecret(v)
			}
		}
	}
	var limits []app.Issue
	switch {
	case create:
		limits = app.ValidateCreateRequest(in, secret)
	case withSlug:
		limits = app.ValidateServerInput(in)
	default:
		limits = app.ValidateServerFields(in.Fields)
	}
	return in, secret, allIssues(s.issues, limits)
}

// serverRequest is the body of POST (create true: slug and secret too) or PUT /api/servers; the
// answer is the first issue.
func serverRequest(r *http.Request, create bool) (app.ServerInput, kernel.Secret, error) {
	root, err := readBody(r)
	if err != nil {
		return app.ServerInput{}, kernel.Secret{}, err
	}
	in, secret, issues := parseServer(root, create, false)
	if len(issues) > 0 {
		return app.ServerInput{}, kernel.Secret{}, issues[0].err()
	}
	return in, secret, nil
}

// ParseServerFile parses the JSON of a server definition file as the CLI's create-server does: the
// server fields plus slug, without secret (a "secret" member is ignored like any unknown one).
// The text is parsed like JSON.parse: empty or blank text is invalid JSON, and err (a fixed text
// that never quotes the file) is set only then. issues holds EVERY problem in zod's order, with
// the paths and reasons the REST decoder reports (it takes issues[0] of the same code); a root
// that is not an object is one issue with an empty path. With no issues, in is what the REST
// path hands to RegisterServer for the same body without a secret: the URLs as written (the use
// case cleans them), nil TimeoutMs and DailyLimit when absent, extraAuthorizeParams in document
// order.
func ParseServerFile(raw []byte) (in app.ServerInput, issues []app.Issue, err error) {
	root, perr := readTree(raw)
	if perr != nil {
		return app.ServerInput{}, nil, errNotJSON
	}
	in, _, found := parseServer(root, false, true)
	issues = make([]app.Issue, 0, len(found))
	for _, i := range found {
		issues = append(issues, app.Issue{Path: i.path, Message: i.msg})
	}
	if len(issues) > 0 {
		return app.ServerInput{}, issues, nil
	}
	return in, issues, nil
}

var errNotJSON = errors.New("not valid JSON")

// objectBody is a body that must be a JSON object.
func objectBody(r *http.Request) (*node, error) {
	root, err := readBody(r)
	if err != nil {
		return nil, err
	}
	if root.kind != kindObject {
		return nil, issue{"", "expected an object"}.err()
	}
	return root, nil
}

// secretRequest is {"secret": string | null}; null clears (the unset Secret). The length is the
// use case's to check.
func secretRequest(r *http.Request) (kernel.Secret, error) {
	root, err := objectBody(r)
	if err != nil {
		return kernel.Secret{}, err
	}
	n := root.member("secret")
	if n != nil && n.kind == kindNull {
		return kernel.Secret{}, nil
	}
	var s shape
	v, ok := s.anyText(n, "secret") // sealed as bytes: a NUL is fine
	if !ok {
		return kernel.Secret{}, s.issues[0].err()
	}
	return kernel.NewSecret(v), nil
}

// statusRequest is {"status": "active" | "disabled"}.
func statusRequest(r *http.Request) (domain.ServerStatus, error) {
	root, err := objectBody(r)
	if err != nil {
		return "", err
	}
	if n := root.member("status"); n != nil && n.kind == kindString {
		switch status := domain.ServerStatus(n.str); status {
		case domain.StatusActive, domain.StatusDisabled:
			return status, nil
		}
	}
	return "", issue{"status", "must be active or disabled"}.err()
}

// addressRequest is {"url": string}: the address of an agent's card the administrator saw.
func addressRequest(r *http.Request) (string, error) {
	root, err := objectBody(r)
	if err != nil {
		return "", err
	}
	var s shape
	url := s.str(root, "", "url")
	return url, s.first()
}

// hiddenRequest is {"hidden": boolean}.
func hiddenRequest(r *http.Request) (bool, error) {
	root, err := objectBody(r)
	if err != nil {
		return false, err
	}
	var s shape
	hidden := s.boolean(root, "hidden")
	return hidden, s.first()
}

// boolean is z.boolean() of a member of the body.
func (s *shape) boolean(root *node, key string) bool {
	n := root.member(key)
	switch {
	case n == nil:
		s.add(key, "is required")
	case n.kind != kindBool:
		s.add(key, "expected a boolean")
	default:
		return n.str == "true"
	}
	return false
}

// first is the refusal for the first issue found; nil when there is none.
func (s *shape) first() error {
	if len(s.issues) == 0 {
		return nil
	}
	return s.issues[0].err()
}

// maxBatchTools is how many tools one request may change.
const maxBatchTools = 500

// toolNames is the member tools of a batch: 1..500 names. A NUL is refused by text.
func (s *shape) toolNames(root *node) []string {
	names := s.strList(root.member("tools"), "tools", maxBatchTools)
	if len(s.issues) == 0 && (len(names) < 1 || len(names) > maxBatchTools) {
		s.add("tools", "must have 1-"+strconv.Itoa(maxBatchTools)+" items")
	}
	return names
}

// toolsHiddenRequest is {"tools": [name, ...], "hidden": boolean}.
func toolsHiddenRequest(r *http.Request) ([]string, bool, error) {
	root, err := objectBody(r)
	if err != nil {
		return nil, false, err
	}
	var s shape
	names := s.toolNames(root)
	hidden := s.boolean(root, "hidden")
	return names, hidden, s.first()
}

// toolsAccessRequest is {"tools": [name, ...], "access": access | null}; null (nil) removes the rule.
// An absent access is refused: it must not open a tool by accident.
func toolsAccessRequest(r *http.Request) ([]string, *domain.Access, error) {
	root, err := objectBody(r)
	if err != nil {
		return nil, nil, err
	}
	var s shape
	names := s.toolNames(root)
	if n := root.member("access"); n != nil && n.kind == kindNull {
		return names, nil, s.first()
	}
	access := s.access(root)
	if err := s.first(); err != nil {
		return nil, nil, err
	}
	if issues := kernel.AccessRequestIssues("access", access); len(issues) > 0 {
		return nil, nil, issue{issues[0].Path, issues[0].Message}.err()
	}
	return names, &access, nil
}
