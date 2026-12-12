// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package domain holds the SCIM module's rules: the filters it understands, the PATCH dialects of
// the identity providers (Microsoft Entra ID, Okta) applied to a User or Group resource, and the
// mapping of a resource to the gateway's person and group names. Plain Go, no I/O.
package domain

// The scimType values of RFC 7644 section 3.12 this module answers with.
const (
	ScimTypeInvalidFilter = "invalidFilter"
	ScimTypeInvalidValue  = "invalidValue"
	ScimTypeInvalidPath   = "invalidPath"
	ScimTypeNoTarget      = "noTarget"
	ScimTypeUniqueness    = "uniqueness"
	ScimTypeMutability    = "mutability"
	ScimTypeInvalidSyntax = "invalidSyntax"
)

// Error is a SCIM error (RFC 7644 section 3.12): the HTTP status, the scimType (empty when the
// status says it all) and a detail for the client. The detail names attributes and paths, never
// a value the client sent. RetryAfterSec is set only on a 429 (the Retry-After header).
type Error struct {
	Status        int
	ScimType      string
	Detail        string
	RetryAfterSec int
}

func (e Error) Error() string { return e.Detail }

// badRequest is a 400 with its scimType.
func badRequest(scimType, detail string) Error {
	return Error{Status: 400, ScimType: scimType, Detail: detail}
}

// BadRequest is a 400 with its scimType (a body the http layer cannot read, a bad query value).
func BadRequest(scimType, detail string) Error { return badRequest(scimType, detail) }
