package domain

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// EventEcosystemLinked is written to the outbox in the transaction that links the gateway to an
// agents registry. Payload {resourceId}.
const EventEcosystemLinked = "identity.ecosystem_linked"

// ecosystemAuditMax is the most bytes of a value the registry chose that an audit record holds.
const ecosystemAuditMax = 512

var canonicalUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// LinkAnswer is the registry's answer to an exchanged link code.
type LinkAnswer struct{ ResourceID, Name, Audience, Issuer, CredentialThumbprint string }

// JudgeLinkAnswer is "" for an answer the gateway can use, and otherwise a fixed label of what is
// wrong with it, safe to log. issuer is the discovery document's, thumbprint that of the key the
// gateway sent; an answer may leave its own thumbprint out.
func JudgeLinkAnswer(a LinkAnswer, issuer, thumbprint string) string {
	switch {
	case !canonicalUUID.MatchString(a.ResourceID):
		return "resource_id"
	case a.Audience != "urn:uuid:"+a.ResourceID:
		return "audience_mismatch"
	case a.Issuer != issuer:
		return "issuer_mismatch"
	case a.CredentialThumbprint != "" && a.CredentialThumbprint != thumbprint:
		return "thumbprint_mismatch"
	case a.Name == "" || strings.ContainsFunc(a.Name, unicode.IsControl):
		return "resource_name"
	}
	return ""
}

// EcosystemLinkedEvent is the event of a new link.
func EcosystemLinkedEvent(resourceID string) kernel.Event {
	return kernel.Event{Type: EventEcosystemLinked, Payload: map[string]any{"resourceId": resourceID}}
}

// EcosystemLinkedFact is the audit record of a new link.
func EcosystemLinkedFact(issuer, resourceID, resourceName string) AuditFact {
	return AuditFact{Action: "ecosystem.linked", Meta: map[string]any{
		"issuer": auditValue(issuer), "resourceId": resourceID, "resourceName": auditValue(resourceName),
	}}
}

// EcosystemUnlinkedFact is the audit record of an unlink; told is whether the registry took it.
func EcosystemUnlinkedFact(issuer, resourceID string, told bool) AuditFact {
	remote := "failed"
	if told {
		remote = "done"
	}
	return AuditFact{Action: "ecosystem.unlinked", Meta: map[string]any{
		"issuer": auditValue(issuer), "resourceId": resourceID, "remote": remote,
	}}
}

// EcosystemLinkRefusedFact is the audit record of a registry that stopped taking the resource.
func EcosystemLinkRefusedFact(issuer, resourceID string) AuditFact {
	return ecosystemFact("ecosystem.link_refused", issuer, resourceID)
}

// EcosystemLinkRestoredFact is the audit record of a refused link that works again.
func EcosystemLinkRestoredFact(issuer, resourceID string) AuditFact {
	return ecosystemFact("ecosystem.link_restored", issuer, resourceID)
}

// EcosystemFeedResyncedFact is the audit record of a feed read again from its head.
func EcosystemFeedResyncedFact(issuer, resourceID string) AuditFact {
	return ecosystemFact("ecosystem.feed_resynced", issuer, resourceID)
}

func ecosystemFact(action, issuer, resourceID string) AuditFact {
	return AuditFact{Action: action, Meta: map[string]any{"issuer": auditValue(issuer), "resourceId": auditValue(resourceID)}}
}

// auditValue cuts s to ecosystemAuditMax bytes, between characters.
func auditValue(s string) string {
	if len(s) <= ecosystemAuditMax {
		return s
	}
	n := ecosystemAuditMax
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
