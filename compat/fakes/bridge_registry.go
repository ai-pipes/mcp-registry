//go:build compat

package fakes

// The registry's side of the gateway's bridge: the agents the bridge calls (read API), its
// registration (POST /api/v1/register, after which the registry reads its card), the three token
// exchanges and the consent page a person allows a delegation on.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	subjectIDToken    = "urn:ietf:params:oauth:token-type:id_token"                   //nolint:gosec // G101: a token type URN
	subjectConsent    = "urn:agents-registry:params:oauth:token-type:consent-request" //nolint:gosec // G101: a token type URN
	subjectDelegation = "urn:agents-registry:params:oauth:token-type:delegation"      //nolint:gosec // G101: a token type URN
	exchangeGrant     = "urn:ietf:params:oauth:grant-type:token-exchange"             //nolint:gosec // G101: a grant type URN
	requiresExtension = "https://tech-pioneer.info/a2a/ext/agents-registry/requires/v1"
)

// RegistryAgent is an agent of the registry that takes calls on behalf of a person.
type RegistryAgent struct {
	ID, Label string
	URL       string   // origin; the card names <URL>/a2a
	Skills    []string // skill ids
}

// IssuedToken is what the registry issued to the bridge for one call or consent.
type IssuedToken struct {
	Token, SubjectType, Agent, Scope, Txn, Delegation, Person, JTI string
}

type bridgeState struct {
	agents map[string]RegistryAgent

	id                 string // the bridge agent the administrator created
	key                ed25519.PublicKey
	approved           bool // lifecycle active
	cardNeeds          []string
	approvedNeeds      []string // "<agent>:<skill>" of the approved card
	idpIssuer, idpAud  string
	tokens             map[string]bool // registry tokens of the bridge
	consents           map[string]*consentRequest
	delegations        map[string]*delegation
	issued             []IssuedToken
	problems           []string // requests the fake refused as malformed
	registrationsTaken int
}

type consentRequest struct {
	person, agent, scope string
	allowed, redeemed    bool
}

type delegation struct {
	person, agent string
	skills        []string
	revoked       bool
}

// CreateBridge is the administrator creating the agent the gateway registers as.
func (i *CallTokenIssuer) CreateBridge(id string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.bridge.id = id
}

// AddAgent lists an agent.
func (i *CallTokenIssuer) AddAgent(a RegistryAgent) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.bridge.agents[a.ID] = a
}

// TrustIdentity names the ID tokens the registry accepts (DELEGATION_SUBJECT_AUDIENCES).
func (i *CallTokenIssuer) TrustIdentity(issuer, audience string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.bridge.idpIssuer, i.bridge.idpAud = issuer, audience
}

// ApproveBridge is the administrator approving the bridge and the card it last showed.
func (i *CallTokenIssuer) ApproveBridge() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.bridge.approved, i.bridge.approvedNeeds = true, slices.Clone(i.bridge.cardNeeds)
}

// Registrations counts the registrations taken.
func (i *CallTokenIssuer) Registrations() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.bridge.registrationsTaken
}

// BridgeNeeds are the "<agent>:<skill>" pairs of the card the registry last read.
func (i *CallTokenIssuer) BridgeNeeds() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.bridge.cardNeeds)
}

// RevokeDelegations is the person taking every delegation back.
func (i *CallTokenIssuer) RevokeDelegations() {
	i.mu.Lock()
	defer i.mu.Unlock()
	for _, d := range i.bridge.delegations {
		d.revoked = true
	}
}

// Issued are the tokens issued to the bridge, in order.
func (i *CallTokenIssuer) Issued() []IssuedToken {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.bridge.issued)
}

// Problems are the requests the fake refused because they broke the contract.
func (i *CallTokenIssuer) Problems() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.bridge.problems)
}

func (i *CallTokenIssuer) bridgeRoutes(mux *http.ServeMux) {
	i.bridge = bridgeState{
		agents: map[string]RegistryAgent{}, tokens: map[string]bool{},
		consents: map[string]*consentRequest{}, delegations: map[string]*delegation{},
	}
	mux.HandleFunc("POST /api/v1/register", i.register)
	mux.HandleFunc("GET /api/v1/agents", i.listAgents)
	mux.HandleFunc("GET /api/v1/agents/{id}", i.readAgent)
	mux.HandleFunc("GET /api/v1/agents/{id}/card", i.readCard)
	mux.HandleFunc("GET /consent/{id}", i.consentPage)
	mux.HandleFunc("POST /consent/{id}", i.allowConsent)
}

// jwsOf splits a compact JWS and decodes its header and claims.
func jwsOf(raw string, header, claims any) (signed string, signature []byte, ok bool) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return "", nil, false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !decodeSegment(parts[0], header) || !decodeSegment(parts[1], claims) {
		return "", nil, false
	}
	return parts[0] + "." + parts[1], signature, true
}

type jwsHeader struct {
	Alg string            `json:"alg"`
	Typ string            `json:"typ"`
	Kid string            `json:"kid"`
	JWK map[string]string `json:"jwk"`
}

type assertionClaims struct {
	Iss, Sub, Aud, JTI string
	Iat, Exp           int64
	BodySHA256         string `json:"body_sha256"`
}

// takeAssertion checks a one-time assertion of the bridge for audience. The caller holds i.mu.
func (i *CallTokenIssuer) takeAssertion(h jwsHeader, c assertionClaims, signed string, signature []byte, key ed25519.PublicKey, audience string) bool {
	now := time.Now().Unix()
	if h.Alg != "EdDSA" || len(key) != ed25519.PublicKeySize || h.Kid != thumbprintOf(key) ||
		!ed25519.Verify(key, []byte(signed), signature) || i.bridge.id == "" || c.Iss != i.bridge.id || c.Sub != c.Iss ||
		c.Aud != audience || c.JTI == "" || c.Exp <= now || c.Exp-c.Iat > 300 || i.assertions[c.JTI] {
		return false
	}
	i.assertions[c.JTI] = true
	return true
}

// register takes the bridge's registration and then reads its card, as the registry does.
func (i *CallTokenIssuer) register(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	assertion, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var h jwsHeader
	var c assertionClaims
	signed, signature, ok := jwsOf(assertion, &h, &c)
	sum := sha256.Sum256(body)
	var in struct {
		URL     string `json:"url"`
		CardURL string `json:"agent_card_url"`
	}
	i.mu.Lock()
	key := i.bridge.key
	if key == nil && h.JWK != nil {
		key, _ = base64.RawURLEncoding.DecodeString(h.JWK["x"])
	}
	ok = err == nil && ok && h.Typ == "registration+jwt" && c.BodySHA256 == b64(sum[:]) &&
		i.takeAssertion(h, c, signed, signature, key, i.url+"/api/v1/register")
	if ok {
		i.bridge.key = key
	}
	i.mu.Unlock()
	if !ok {
		writeProblem(w, http.StatusUnauthorized, "invalid-key")
		return
	}
	if json.Unmarshal(body, &in) != nil || in.URL == "" || in.CardURL == "" {
		writeProblem(w, http.StatusBadRequest, "validation-error")
		return
	}
	needs, ok := readBridgeCard(in.CardURL)
	if !ok {
		writeProblem(w, http.StatusUnprocessableEntity, "invalid-card")
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.bridge.registrationsTaken++
	i.bridge.cardNeeds = needs
	lifecycle, status := "pending_review", "pending"
	if i.bridge.approved {
		lifecycle = "active"
		if slices.Equal(needs, i.bridge.approvedNeeds) {
			status = "published"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent_id": i.bridge.id, "lifecycle": lifecycle, "card_status": status})
}

// readBridgeCard fetches the card from the test process (PUBLIC_URL is on the loopback) and
// returns its needs; false when the registry would refuse the card.
func readBridgeCard(address string) ([]string, bool) {
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	res, err := client.Get(address)
	if err != nil {
		return nil, false
	}
	defer func() { _ = res.Body.Close() }()
	var card struct {
		Name, Description, Version string
		DefaultInputModes          []string
		DefaultOutputModes         []string
		SupportedInterfaces        []struct{ URL, ProtocolBinding, ProtocolVersion string }
		Skills                     []struct{ ID, Name string }
		Capabilities               *struct {
			Extensions []struct {
				URI    string `json:"uri"`
				Params struct {
					Requires []struct {
						Agent  string   `json:"agent"`
						Skills []string `json:"skills"`
						Modes  []string `json:"modes"`
					} `json:"requires"`
				} `json:"params"`
			}
		}
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&card) != nil ||
		card.Name == "" || card.Description == "" || card.Version == "" || card.Capabilities == nil ||
		len(card.DefaultInputModes) == 0 || len(card.DefaultOutputModes) == 0 || len(card.SupportedInterfaces) == 0 ||
		len(card.Skills) == 0 || card.Skills[0].ID == "" || card.Skills[0].Name == "" {
		return nil, false
	}
	needs := []string{}
	for _, e := range card.Capabilities.Extensions {
		if e.URI != requiresExtension || e.Params.Requires == nil {
			return nil, false
		}
		for _, n := range e.Params.Requires {
			if !slices.Equal(n.Modes, []string{"on_behalf"}) {
				return nil, false
			}
			for _, s := range n.Skills {
				needs = append(needs, n.Agent+":"+s)
			}
		}
	}
	slices.Sort(needs)
	return needs, true
}

// bridgeToken answers the token requests of the bridge: client_credentials and the exchanges. It
// reports false for any other client's request.
func (i *CallTokenIssuer) bridgeToken(w http.ResponseWriter, r *http.Request, form url.Values) bool {
	var h jwsHeader
	var c assertionClaims
	signed, signature, ok := jwsOf(form.Get("client_assertion"), &h, &c)
	i.mu.Lock()
	defer i.mu.Unlock()
	exchange := form.Get("grant_type") == exchangeGrant
	if !exchange && (i.bridge.id == "" || c.Iss != i.bridge.id) {
		return false
	}
	if !ok || form.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" ||
		!i.takeAssertion(h, c, signed, signature, i.bridge.key, i.url+"/oauth/token") {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client", "reason": "assertion_invalid"})
		return true
	}
	if exchange {
		i.exchange(w, r, form)
		return true
	}
	if form.Get("grant_type") != "client_credentials" || form.Get("resource") != i.url {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return true
	}
	access := randomToken("bridge-")
	i.bridge.tokens[access] = true
	writeJSON(w, http.StatusOK, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 60})
	return true
}

func refuse(w http.ResponseWriter, code, reason string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code, "reason": reason})
}

// covered reports whether the approved card needs every skill of scope on the agent.
func (i *CallTokenIssuer) covered(agent string, skills []string) bool {
	return len(skills) > 0 && !slices.ContainsFunc(skills, func(s string) bool {
		return !slices.Contains(i.bridge.approvedNeeds, agent+":"+s)
	})
}

// exchange is one token exchange of an authenticated bridge. The caller holds i.mu.
func (i *CallTokenIssuer) exchange(w http.ResponseWriter, r *http.Request, form url.Values) {
	agent, isAgent := strings.CutPrefix(form.Get("resource"), "urn:uuid:")
	if _, listed := i.bridge.agents[agent]; !isAgent || !listed {
		refuse(w, "invalid_target", "target_unknown")
		return
	}
	skills := strings.Fields(form.Get("scope"))
	subject, txn := form.Get("subject_token"), form.Get("txn")
	if !i.covered(agent, skills) {
		refuse(w, "access_denied", "not_in_manifest")
		return
	}
	switch kind := form.Get("subject_token_type"); kind {
	case subjectIDToken:
		var h jwsHeader
		var claims struct {
			Iss, Sub, Aud string
			Exp           int64
		}
		if _, _, ok := jwsOf(subject, &h, &claims); !ok || claims.Iss != i.bridge.idpIssuer || claims.Aud != i.bridge.idpAud ||
			claims.Sub == "" || claims.Exp <= time.Now().Unix() || txn != "" {
			refuse(w, "invalid_grant", "subject_token_invalid")
			return
		}
		for id, d := range i.bridge.delegations {
			if !d.revoked && d.person == claims.Sub && d.agent == agent &&
				!slices.ContainsFunc(skills, func(s string) bool { return !slices.Contains(d.skills, s) }) {
				i.issue(w, kind, id, agent, form.Get("scope"), "")
				return
			}
		}
		id := randomUUID()
		i.bridge.consents[id] = &consentRequest{person: claims.Sub, agent: agent, scope: form.Get("scope")}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "consent_required", "reason": "consent_pending", "consent_request_id": id,
			"consent_uri": i.url + "/consent/" + id, "interval": 5, "expires_in": 600,
		})
	case subjectConsent:
		c := i.bridge.consents[subject]
		switch {
		case c == nil:
			refuse(w, "invalid_grant", "delegation_unknown")
		case c.redeemed:
			refuse(w, "invalid_grant", "consent_redeemed")
		case c.agent != agent || c.scope != form.Get("scope"):
			i.bridge.problems = append(i.bridge.problems, "consent poll with another resource or scope")
			refuse(w, "invalid_request", "malformed_request")
		case !c.allowed:
			refuse(w, "authorization_pending", "consent_pending")
		default:
			c.redeemed = true
			id := randomUUID()
			i.bridge.delegations[id] = &delegation{person: c.person, agent: c.agent, skills: skills}
			i.issue(w, kind, id, agent, c.scope, txn)
		}
	case subjectDelegation:
		d := i.bridge.delegations[subject]
		switch {
		case !validTxn(txn, r.Header.Get("Traceparent")) || len(skills) != 1:
			i.bridge.problems = append(i.bridge.problems, "delegation exchange without one skill, txn and traceparent")
			refuse(w, "invalid_request", "malformed_request")
		case d == nil || d.agent != agent:
			refuse(w, "invalid_grant", "delegation_unknown")
		case d.revoked:
			refuse(w, "invalid_grant", "delegation_revoked")
		case !slices.Contains(d.skills, skills[0]):
			refuse(w, "access_denied", "outside_delegation")
		default:
			i.issue(w, kind, subject, agent, skills[0], txn)
		}
	default:
		refuse(w, "invalid_request", "malformed_request")
	}
}

// validTxn: txn is 32 lowercase hex, not all zeros, and the trace id of the traceparent header.
func validTxn(txn, traceparent string) bool {
	parts := strings.Split(traceparent, "-")
	return len(txn) == 32 && strings.Trim(txn, "0123456789abcdef") == "" && strings.Trim(txn, "0") != "" &&
		len(parts) == 4 && parts[1] == txn
}

// issue answers with a token of the shape the registry gives an agent audience. The caller holds
// i.mu.
func (i *CallTokenIssuer) issue(w http.ResponseWriter, subjectType, delegationID, agent, scope, txn string) {
	d := i.bridge.delegations[delegationID]
	claimTxn := txn
	if claimTxn == "" {
		claimTxn = strings.ReplaceAll(randomUUID(), "-", "")
	}
	now, jti := time.Now().Unix(), randomToken("jti-")
	encode := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			panic(err) // maps of strings and numbers always marshal
		}
		return b64(raw)
	}
	signed := encode(map[string]string{"alg": "EdDSA", "typ": "at+jwt", "kid": i.kid}) + "." + encode(map[string]any{
		"iss": i.url, "aud": "urn:uuid:" + agent, "sub": "8b0f6d52-3c1a-4e97-9a0d-2f5b7c8e1a64", "sub_profile": "user",
		"idp": map[string]string{"iss": i.bridge.idpIssuer, "sub": d.person}, "client_id": i.bridge.id,
		"act":        map[string]string{"iss": i.url, "sub": i.bridge.id, "sub_profile": "ai_agent"},
		"delegation": delegationID, "txn": claimTxn, "scope": scope, "jti": jti, "iat": now, "exp": now + 60,
	})
	token := signed + "." + b64(ed25519.Sign(i.key, []byte(signed)))
	i.bridge.issued = append(i.bridge.issued, IssuedToken{
		Token: token, SubjectType: subjectType, Agent: agent, Scope: scope, Txn: txn,
		Delegation: delegationID, Person: d.person, JTI: jti,
	})
	//nolint:gosec // G101: a token type URN
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": token, "token_type": "Bearer", "expires_in": 60, "scope": scope,
		"issued_token_type": "urn:ietf:params:oauth:token-type:access_token", "delegation_id": delegationID,
	})
}

func randomUUID() string {
	h := randomToken("")
	return h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-8" + h[17:20] + "-" + h[20:32]
}

// reader reports whether the request carries a registry token of the bridge.
func (i *CallTokenIssuer) reader(w http.ResponseWriter, r *http.Request) bool {
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.bridge.tokens[bearer] {
		writeProblem(w, http.StatusUnauthorized, "invalid-token")
		return false
	}
	return true
}

func agentView(a RegistryAgent) map[string]any {
	skills := []map[string]string{}
	for _, s := range a.Skills {
		skills = append(skills, map[string]string{"id": s, "name": s, "description": "The skill " + s + "."})
	}
	return map[string]any{
		"id": a.ID, "label": a.Label, "lifecycle": "active",
		"agent_card_url": a.URL + "/.well-known/agent-card.json",
		"card": map[string]any{
			"protocol": "1.0", "accepts_delegated": true, "skills": skills, "interface_urls": []string{a.URL + "/a2a"},
		},
	}
}

func (i *CallTokenIssuer) agent(w http.ResponseWriter, r *http.Request) (RegistryAgent, bool) {
	if !i.reader(w, r) {
		return RegistryAgent{}, false
	}
	i.mu.Lock()
	a, ok := i.bridge.agents[r.PathValue("id")]
	i.mu.Unlock()
	if !ok {
		writeProblem(w, http.StatusNotFound, "not-found")
	}
	return a, ok
}

func (i *CallTokenIssuer) listAgents(w http.ResponseWriter, r *http.Request) {
	if !i.reader(w, r) {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	items := []map[string]any{}
	for _, id := range slices.Sorted(maps.Keys(i.bridge.agents)) {
		items = append(items, agentView(i.bridge.agents[id]))
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	total := len(items)
	items = items[min(max(offset, 0), total):]
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": 200, "offset": offset})
}

func (i *CallTokenIssuer) readAgent(w http.ResponseWriter, r *http.Request) {
	if a, ok := i.agent(w, r); ok {
		writeJSON(w, http.StatusOK, agentView(a))
	}
}

// readCard is the raw card, without the manifest.
func (i *CallTokenIssuer) readCard(w http.ResponseWriter, r *http.Request) {
	a, ok := i.agent(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": a.Label, "description": "An agent.", "version": "1.0.0",
		"supportedInterfaces": []map[string]string{{"url": a.URL + "/a2a", "protocolBinding": "JSONRPC", "protocolVersion": "1.0"}},
		"skills":              agentView(a)["card"].(map[string]any)["skills"],
	})
}

// consentPage is what a person sees at consent_uri.
func (i *CallTokenIssuer) consentPage(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	_, known := i.bridge.consents[r.PathValue("id")]
	i.mu.Unlock()
	if !known {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<form method="post" action="/consent/`+html.EscapeString(r.PathValue("id"))+`"><button>Allow</button></form>`)
}

func (i *CallTokenIssuer) allowConsent(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	c := i.bridge.consents[r.PathValue("id")]
	if c == nil {
		http.NotFound(w, r)
		return
	}
	c.allowed = true
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, "<p>Allowed.</p>")
}
