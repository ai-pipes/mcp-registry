package domain

import (
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Error codes of the identity module (the TypeScript IdentityErrorCode).
const (
	CodeInvalidState   = "invalid_state"
	CodeNotAllowed     = "not_allowed"
	CodeDisabled       = "disabled"
	CodeInvalidToken   = "invalid_token"
	CodeRateLimited    = "rate_limited"
	CodeForbidden      = "forbidden"
	CodeNotFound       = "not_found"
	CodeInvalidInput   = "invalid_input"
	CodeInvalidLink    = "invalid_link"    // a login link is unknown, already used or expired
	CodeIDPUnavailable = "idp_unavailable" // the identity provider cannot be reached right now
	// CodeCallTokenIssuerUnavailable: the keys of the call token issuer cannot be fetched right now.
	CodeCallTokenIssuerUnavailable = "call_token_issuer_unavailable"
	// CodeServiceAccount refuses what only a person may do (sign in, be provisioned) for a service account.
	CodeServiceAccount = "service_account"
	// CodeServiceAccountExists refuses a service account whose sub is taken.
	CodeServiceAccountExists = "service_account_exists"
	// CodeGroupExists refuses a local group whose name is taken.
	CodeGroupExists = "group_exists"
	// CodeSubTaken refuses a rekey to a sub another row already holds (the same code as CodeLastAdmin).
	CodeSubTaken = "conflict"
	// CodeDirectoryManaged refuses an admin's edit of what the identity provider owns for a person
	// it manages through SCIM (ErrDirectoryManaged).
	CodeDirectoryManaged = "directory_managed"
	// The refusals of the link to an agents registry.
	CodeAlreadyLinked           = "already_linked"
	CodeConfiguredByEnvironment = "configured_by_environment"
	CodeLinkCodeRefused         = "link_code_refused"
	CodeRegistryUnreachable     = "registry_unreachable"

	// CodeBridgeNotReady: the gateway's agent in the agents registry is not registered and approved.
	CodeBridgeNotReady = "bridge_not_ready"

	// OAuth error codes of RFC 6749 / 7591 / 8707, spelled as the RFCs do.
	CodeInvalidRedirectURI      = "invalid_redirect_uri"
	CodeInvalidClientMetadata   = "invalid_client_metadata"
	CodeInvalidScope            = "invalid_scope"
	CodeInvalidTarget           = "invalid_target"
	CodeInvalidRequest          = "invalid_request"
	CodeInvalidGrant            = "invalid_grant"
	CodeInvalidClient           = "invalid_client"
	CodeUnsupportedGrantType    = "unsupported_grant_type"
	CodeUnsupportedResponseType = "unsupported_response_type"
	CodeAccessDenied            = "access_denied"
)

// Error is a refusal of the identity module: a kernel domain error with an optional retry delay.
// It unwraps to its *kernel.DomainError, so kernel.AsDomainError finds it.
type Error struct {
	*kernel.DomainError
	// RetryAfterSec is the suggested wait in seconds; 0 means none.
	RetryAfterSec int
	// Challenge is the error_description of a refused bearer token (WWW-Authenticate); "" means the
	// plain "Bearer" challenge.
	Challenge string
}

// ErrTokenRefused is invalid_token whose message is text, also given to the client as the
// challenge's error_description.
func ErrTokenRefused(text string) *Error {
	e := Err(CodeInvalidToken, text)
	e.Challenge = text
	return e
}

// Unwrap exposes the embedded domain error to errors.As and errors.Is.
func (e *Error) Unwrap() error { return e.DomainError }

// Err builds a refusal without a retry delay.
func Err(code, message string) *Error {
	return &Error{DomainError: kernel.NewDomainError(code, message)}
}

// ErrRetryAfter builds a refusal that tells the caller how long to wait.
func ErrRetryAfter(code, message string, retryAfterSec int) *Error {
	e := Err(code, message)
	e.RetryAfterSec = retryAfterSec
	return e
}

// AsError finds an identity *Error in err's chain.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}
