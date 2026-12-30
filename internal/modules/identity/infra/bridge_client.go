package infra

import (
	"context"
	"crypto"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	grantTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"             //nolint:gosec // G101: a grant type URN, not a credential
	typeIDToken        = "urn:ietf:params:oauth:token-type:id_token"                   //nolint:gosec // G101: a token type URN
	typeConsentRequest = "urn:agents-registry:params:oauth:token-type:consent-request" //nolint:gosec // G101: a token type URN
	typeDelegation     = "urn:agents-registry:params:oauth:token-type:delegation"      //nolint:gosec // G101: a token type URN

	// The read API's list: the registry's largest page, the most agents taken, and the bound of one
	// page, which holds the cards of all its agents.
	agentsPageLimit  = 200
	agentsMax        = 1000
	agentsAnswerMax  = 16 << 20
	exchangeFieldMax = 128
	exchangeURIMax   = 2048
)

// BridgeClient is app.BridgeRegistry. It authenticates with the bridge's own key; with a shared
// cache it keeps the bridge's registry token. No token, assertion or key reaches a log or an error.
type BridgeClient struct {
	resourceConn
	log *slog.Logger
}

var _ app.BridgeRegistry = (*BridgeClient)(nil)

// NewBridgeClient builds the adapter; it makes no request.
func NewBridgeClient(cfg RegistryClientConfig) *BridgeClient {
	c := NewRegistryClient(cfg)
	return &BridgeClient{resourceConn: c.resourceConn, log: c.log}
}

func (c *BridgeClient) failed(ctx context.Context, msg string, sentinel error, reason string) error {
	c.log.WarnContext(ctx, msg, slog.String("reason", reason))
	return &app.RegistryError{Err: sentinel, Reason: reason}
}

func bridgeURL(c app.BridgeCredentials, path string) string {
	return strings.TrimRight(c.RegistryURL, "/") + path
}

// bridgeKey is the bridge's private key with its public JWK and thumbprint.
func bridgeKey(c app.BridgeCredentials) (crypto.Signer, []byte, string, bool) {
	key, ok := signerOf(c.Key)
	if !ok {
		return nil, nil, "", false
	}
	jwk, thumbprint, err := PublicJWK(key)
	if err != nil {
		return nil, nil, "", false
	}
	return key, jwk, thumbprint, true
}

// Register implements app.BridgeRegistry.
func (c *BridgeClient) Register(ctx context.Context, cred app.BridgeCredentials, firstTime bool, publicURL string) (app.Registration, error) {
	const msg = "agents registry registration of the bridge failed"
	none := app.Registration{}
	key, jwk, thumbprint, ok := bridgeKey(cred)
	if !ok {
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonSigning)
	}
	if !firstTime {
		jwk = nil
	}
	base := strings.TrimRight(publicURL, "/") + "/bridge"
	body, err := json.Marshal(struct {
		URL          string `json:"url"`
		AgentCardURL string `json:"agent_card_url"`
	}{base, base + "/agent-card.json"})
	if err != nil {
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonSigning)
	}
	assertion, err := registrationAssertion(cred, key, thumbprint, jwk, body, c.clock.Now())
	if err != nil {
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonSigning)
	}
	a := c.do(ctx, http.MethodPost, bridgeURL(cred, "/api/v1/register"), "application/json",
		kernel.NewSecret(assertion), string(body))
	if reason := a.expect(http.StatusOK); reason != "" {
		why, sentinel := registrationFailure(a, reason)
		return none, c.failed(ctx, msg, sentinel, why)
	}
	var doc struct {
		Lifecycle  string            `json:"lifecycle"`
		CardStatus domain.CardStatus `json:"card_status"`
	}
	if json.Unmarshal(a.body, &doc) != nil || len(doc.Lifecycle) > exchangeFieldMax ||
		doc.CardStatus != domain.CardPublished && doc.CardStatus != domain.CardPending && doc.CardStatus != domain.CardRejected {
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonMalformed)
	}
	return app.Registration{CardStatus: doc.CardStatus, Lifecycle: doc.Lifecycle}, nil
}

// registrationFailure is what a refused registration means; the registry's own text is not kept.
func registrationFailure(a answer, reason string) (why string, sentinel error) {
	switch {
	case a.status == http.StatusForbidden && a.problem("credential-pending"):
		return reason, app.ErrCredentialPending
	case a.status == http.StatusUnauthorized && a.problem("invalid-key"):
		return reason, app.ErrBridgeRefused
	case a.status == http.StatusUnprocessableEntity:
		return app.RegistrationInvalidCard, app.ErrRegistrationRefused
	case a.status == http.StatusBadRequest:
		var p struct {
			Detail string `json:"detail"`
		}
		if json.Unmarshal(a.body, &p) == nil && strings.HasPrefix(p.Detail, app.RegistrationHostNotAllowed) {
			return app.RegistrationHostNotAllowed, app.ErrRegistrationRefused
		}
	}
	return reason, app.ErrRegistryUnreachable
}

// ExchangeIDToken implements app.BridgeRegistry.
func (c *BridgeClient) ExchangeIDToken(ctx context.Context, cred app.BridgeCredentials, idToken kernel.Secret, agentID string, skills []string) (app.ExchangeAnswer, error) {
	form := exchangeForm(typeIDToken, agentID, strings.Join(skills, " "))
	form.Set("subject_token", idToken.Reveal())
	return c.exchange(ctx, cred, form, "")
}

// PollConsent implements app.BridgeRegistry.
func (c *BridgeClient) PollConsent(ctx context.Context, cred app.BridgeCredentials, consentRequestID, agentID, scope, txn, traceparent string) (app.ExchangeAnswer, error) {
	form := exchangeForm(typeConsentRequest, agentID, scope)
	form.Set("subject_token", consentRequestID)
	if txn != "" {
		form.Set("txn", txn)
	}
	return c.exchange(ctx, cred, form, traceparent)
}

// ExchangeDelegation implements app.BridgeRegistry.
func (c *BridgeClient) ExchangeDelegation(ctx context.Context, cred app.BridgeCredentials, delegationID, agentID, skill, txn, traceparent string) (app.ExchangeAnswer, error) {
	form := exchangeForm(typeDelegation, agentID, skill)
	form.Set("subject_token", delegationID)
	form.Set("txn", txn)
	return c.exchange(ctx, cred, form, traceparent)
}

// exchangeForm is a token exchange without its subject token and client assertion.
func exchangeForm(subjectType, agentID, scope string) url.Values {
	return url.Values{
		"grant_type":         {grantTokenExchange},
		"subject_token_type": {subjectType},
		"resource":           {"urn:uuid:" + agentID},
		"scope":              {scope},
	}
}

// exchange sends one token exchange. A refusal of the token service is an answer, not an error.
func (c *BridgeClient) exchange(ctx context.Context, cred app.BridgeCredentials, form url.Values, traceparent string) (app.ExchangeAnswer, error) {
	const msg = "agents registry token exchange failed"
	none := app.ExchangeAnswer{}
	key, _, thumbprint, ok := bridgeKey(cred)
	if !ok {
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonSigning)
	}
	assertion, err := clientAssertion(app.ResourceCredentials{ID: cred.AgentID, Issuer: cred.Issuer}, key, thumbprint, c.clock.Now())
	if err != nil {
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonSigning)
	}
	form.Set("client_assertion_type", jwtBearerAssertion)
	form.Set("client_assertion", assertion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cred.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonNetwork)
	}
	if traceparent != "" {
		req.Header.Set("Traceparent", traceparent)
	}
	a := c.send(req, "application/x-www-form-urlencoded", kernel.Secret{})
	switch a.status {
	case http.StatusOK:
		if out, ok := issuedToken(a); ok {
			return out, nil
		}
		return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, reasonMalformed)
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		if refusal, ok := stsRefusal(a); ok {
			return app.ExchangeAnswer{Refusal: refusal}, nil
		}
	}
	return none, c.failed(ctx, msg, app.ErrRegistryUnreachable, a.unwanted())
}

// issuedToken reads a success of the token service.
func issuedToken(a answer) (app.ExchangeAnswer, bool) {
	// Decoded into a map: the token goes into a kernel.Secret, never into a plain field.
	var doc map[string]any
	if a.reason != "" || json.Unmarshal(a.body, &doc) != nil {
		return app.ExchangeAnswer{}, false
	}
	value, _ := doc["access_token"].(string)
	tokenType, _ := doc["token_type"].(string)
	delegation, _ := doc["delegation_id"].(string)
	jti, exp, ok := unverifiedJTI(value)
	if !ok || !strings.EqualFold(tokenType, "Bearer") || delegation != "" && !isUUID(delegation) {
		return app.ExchangeAnswer{}, false
	}
	return app.ExchangeAnswer{Token: kernel.NewSecret(value), JTI: jti, ExpiresAt: exp, DelegationID: delegation}, true
}

// stsRefusal reads an error answer of the token service. Its values are bounded: they are stored
// and shown, never logged.
func stsRefusal(a answer) (*app.STSRefusal, bool) {
	var doc struct {
		Error            string  `json:"error"`
		Reason           string  `json:"reason"`
		ConsentRequestID string  `json:"consent_request_id"`
		ConsentURI       string  `json:"consent_uri"`
		ConfirmationURI  string  `json:"confirmation_uri"`
		DelegationID     string  `json:"delegation_id"`
		Interval         float64 `json:"interval"`
		ExpiresIn        float64 `json:"expires_in"`
	}
	if a.reason != "" || json.Unmarshal(a.body, &doc) != nil || doc.Error == "" ||
		max(len(doc.Error), len(doc.Reason), len(doc.ConsentRequestID)) > exchangeFieldMax ||
		max(len(doc.ConsentURI), len(doc.ConfirmationURI)) > exchangeURIMax ||
		doc.DelegationID != "" && !isUUID(doc.DelegationID) {
		return nil, false
	}
	seconds := func(v float64) int { return int(min(max(v, 0), retryAfterMaxSeconds)) }
	return &app.STSRefusal{
		Code: doc.Error, Reason: doc.Reason, ConsentRequestID: doc.ConsentRequestID, ConsentURI: doc.ConsentURI,
		ConfirmationURI: doc.ConfirmationURI, DelegationID: doc.DelegationID,
		Interval: seconds(doc.Interval), ExpiresIn: seconds(doc.ExpiresIn), RetryAfter: a.retryAfter,
	}, true
}

// agentDocument is an agent of the read API.
type agentDocument struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Lifecycle string `json:"lifecycle"`
	CardURL   string `json:"agent_card_url"`
	Card      *struct {
		Protocol         string `json:"protocol"`
		AcceptsDelegated bool   `json:"accepts_delegated"`
		Skills           []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"skills"`
	} `json:"card"`
}

func (d agentDocument) read() app.AgentRead {
	a := app.AgentRead{ID: d.ID, Label: d.Label, Lifecycle: d.Lifecycle, CardURL: d.CardURL}
	if d.Card == nil {
		return a
	}
	a.Protocol, a.AcceptsDelegated = d.Card.Protocol, d.Card.AcceptsDelegated
	for _, s := range d.Card.Skills {
		a.Skills = append(a.Skills, app.AgentSkillRead{ID: s.ID, Name: s.Name, Description: s.Description})
	}
	return a
}

// read makes one GET of the read API with the bridge's registry token (client_credentials, the
// resource being the registry itself).
func (c *BridgeClient) read(ctx context.Context, cred app.BridgeCredentials, path string, answerMax int) (answer, error) {
	const msg = "agents registry read failed"
	conn := c.resourceConn
	conn.answerMax = answerMax
	credentials := app.ResourceCredentials{
		ID: cred.AgentID, Issuer: cred.Issuer, Key: cred.Key,
		Endpoints: domain.RegistryEndpoints{Issuer: cred.Issuer, Token: cred.TokenEndpoint},
	}
	a, failure := conn.authorized(ctx, credentials, http.MethodGet, bridgeURL(cred, path), "", "")
	if failure != nil {
		sentinel := app.ErrRegistryUnreachable
		if failure.refused {
			sentinel = app.ErrBridgeRefused
		}
		return answer{}, c.failed(ctx, msg, sentinel, failure.reason)
	}
	reason := a.expect(http.StatusOK)
	switch {
	case reason == "":
		return a, nil
	case a.status == http.StatusUnauthorized:
		return answer{}, c.failed(ctx, msg, app.ErrBridgeRefused, reason)
	case a.status == http.StatusNotFound:
		// The caller's case to judge: an agent waiting for review is not listed either.
		return answer{}, &app.RegistryError{Err: app.ErrAgentNotFound, Reason: reason}
	}
	return answer{}, c.failed(ctx, msg, app.ErrRegistryUnreachable, reason)
}

// ReadAgent implements app.BridgeRegistry.
func (c *BridgeClient) ReadAgent(ctx context.Context, cred app.BridgeCredentials, agentID string) (app.AgentRead, error) {
	a, err := c.read(ctx, cred, "/api/v1/agents/"+url.PathEscape(agentID), 0)
	if err != nil {
		return app.AgentRead{}, err
	}
	var doc agentDocument
	if json.Unmarshal(a.body, &doc) != nil || doc.ID == "" {
		return app.AgentRead{}, c.failed(ctx, "agents registry read failed", app.ErrRegistryUnreachable, reasonMalformed)
	}
	return doc.read(), nil
}

// ReadCard implements app.BridgeRegistry.
func (c *BridgeClient) ReadCard(ctx context.Context, cred app.BridgeCredentials, agentID string) ([]byte, error) {
	a, err := c.read(ctx, cred, "/api/v1/agents/"+url.PathEscape(agentID)+"/card", 0)
	if err != nil {
		return nil, err
	}
	return a.body, nil
}

// ListAgents implements app.BridgeRegistry.
func (c *BridgeClient) ListAgents(ctx context.Context, cred app.BridgeCredentials) ([]app.AgentRead, error) {
	out := []app.AgentRead{}
	for offset := 0; offset < agentsMax; offset += agentsPageLimit {
		query := "?limit=" + strconv.Itoa(agentsPageLimit) + "&offset=" + strconv.Itoa(offset)
		a, err := c.read(ctx, cred, "/api/v1/agents"+query, agentsAnswerMax)
		if err != nil {
			return nil, err
		}
		var page struct {
			Items []agentDocument `json:"items"`
			Total int             `json:"total"`
		}
		if json.Unmarshal(a.body, &page) != nil || len(page.Items) > agentsPageLimit {
			return nil, c.failed(ctx, "agents registry read failed", app.ErrRegistryUnreachable, reasonMalformed)
		}
		for _, d := range page.Items {
			out = append(out, d.read())
		}
		if len(page.Items) == 0 || offset+len(page.Items) >= page.Total {
			break
		}
	}
	return out, nil
}
