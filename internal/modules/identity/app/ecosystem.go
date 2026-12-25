package app

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// ecosystemWriteTimeout bounds the writes that follow a call to the registry: they are made even
// when the caller has gone, or a consumed code and a standing attempt would be left behind.
const ecosystemWriteTimeout = 10 * time.Second

// The refusals of the link use cases. Each text is all a person is told; the cause goes to the
// server log as a label.
var (
	errAlreadyLinked    = domain.Err(domain.CodeAlreadyLinked, "already linked")
	errByEnvironment    = domain.Err(domain.CodeConfiguredByEnvironment, "configured by environment")
	errLinkCodeRefused  = domain.Err(domain.CodeLinkCodeRefused, "the link code was refused")
	errRegistryNoAnswer = domain.Err(domain.CodeRegistryUnreachable, "the agents registry cannot be reached")
)

// EcosystemStatus is the link to the agents registry as an administrator sees it; "" is none.
type EcosystemStatus struct {
	Source, Issuer, ResourceID, ResourceName string
	State                                    domain.LinkState
	// FeedEnabled is whether the gateway can read the registry's events feed now.
	FeedEnabled       bool
	FeedLastSuccessAt *time.Time
	// RemoteFailed is set by UnlinkEcosystem when the registry did not take the unlink.
	RemoteFailed bool
}

// LinkEcosystem links the gateway to the agents registry of the link string raw: it reads the
// registry's discovery document, makes the resource's key, stores the attempt with the key sealed,
// trades the code for a resource and completes the link with its audit record and event. The code
// is sent to the registry only, and only once the attempt is stored.
func LinkEcosystem(ctx context.Context, deps Deps, raw kernel.Secret, actor *string) (EcosystemStatus, error) {
	var none EcosystemStatus
	if deps.EnvTrust {
		return none, errByEnvironment
	}
	link, derr := domain.ParseLinkString(raw.Reveal())
	if derr != nil {
		return none, derr
	}
	// An early answer, before a request to the registry and a key: BeginLink is the guard.
	row, err := deps.Links.Get(ctx)
	if err != nil {
		return none, err
	}
	if standingLink(row) {
		return none, errAlreadyLinked
	}
	metadata, err := deps.Registry.Discover(ctx, link.DiscoveryURL)
	if err != nil {
		return none, errRegistryNoAnswer // the adapter has logged why
	}
	endpoints, derr := domain.EcosystemEndpointsOf(metadata, link.Base)
	if derr != nil {
		// The link string is right, the registry is not: 422 is for the string only.
		warnEcosystem(deps, "discovery_refused")
		return none, errRegistryNoAnswer
	}
	sealed, key, err := newSealedKey(deps)
	if err != nil {
		return none, err
	}
	attempt := EcosystemLink{
		Source: EcosystemSourceLink, Issuer: endpoints.Issuer, RegistryURL: link.Base, Endpoints: endpoints, KeySealed: sealed,
	}
	generation, ok, err := deps.Links.BeginLink(ctx, attempt)
	if err != nil {
		return none, err
	}
	if !ok {
		return none, errAlreadyLinked
	}
	attempt.Generation = generation

	// Once the code is sent it is spent: neither the exchange nor the writes after it depend on
	// the caller. The registry client's timeout bounds the exchange.
	answer, err := deps.Registry.Consume(context.WithoutCancel(ctx), endpoints, link.Code, key.PublicJWK)
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ecosystemWriteTimeout)
	defer cancel()
	abort := func(refusal error) (EcosystemStatus, error) {
		if err := deps.Links.AbortLink(wctx, generation); err != nil {
			// A standing attempt is taken over after five minutes.
			warnEcosystem(deps, "abort_failed")
		}
		invalidateTrust(deps)
		return none, refusal
	}
	if errors.Is(err, ErrLinkCodeRefused) {
		return abort(errLinkCodeRefused)
	}
	if err != nil {
		return abort(errRegistryNoAnswer)
	}
	if reason := domain.JudgeLinkAnswer(domain.LinkAnswer(answer), endpoints.Issuer, key.Thumbprint); reason != "" {
		warnEcosystem(deps, reason)
		return abort(errRegistryNoAnswer)
	}

	attempt.State = domain.LinkLinked
	attempt.ResourceID, attempt.ResourceName, attempt.Audience = answer.ResourceID, answer.Name, answer.Audience
	fact := domain.EcosystemLinkedFact(attempt.Issuer, attempt.ResourceID, attempt.ResourceName)
	err = deps.Links.CompleteLink(wctx, attempt,
		[]kernel.AuditEntry{{Action: fact.Action, ActorID: actor, Meta: fact.Meta}},
		[]kernel.Event{domain.EcosystemLinkedEvent(attempt.ResourceID)})
	if errors.Is(err, ErrLinkAttemptLost) {
		return none, lostAttempt(wctx, deps, attempt)
	}
	if err != nil {
		return abort(err)
	}
	invalidateTrust(deps)
	return GetEcosystemStatus(wctx, deps)
}

// standingLink is whether row is a link made with a link string that a new one may not replace.
func standingLink(row *EcosystemLink) bool {
	return row != nil && row.Source == EcosystemSourceLink && row.State != domain.LinkUnlinked && !row.Abandoned
}

// lostAttempt ends an attempt whose row is no longer its own: the registry has made a resource for
// it, which is given back as far as the registry answers. Under another attempt's row the gateway
// is already linked; after an unlink there is no link to speak of, and nothing was linked.
func lostAttempt(ctx context.Context, deps Deps, attempt EcosystemLink) error {
	invalidateTrust(deps)
	row, err := deps.Links.Get(ctx)
	if err != nil {
		return err
	}
	replaced := row != nil && row.State != domain.LinkUnlinked
	// A newer link of the same resource must not be unlinked with it.
	if deps.Trust != nil && (!replaced || row.ResourceID != attempt.ResourceID) {
		if c, ok := deps.Trust.CredentialsOf(attempt); ok {
			_ = deps.Registry.UnlinkSelf(ctx, c) // the adapter logs why not
		}
	}
	if replaced {
		return errAlreadyLinked
	}
	warnEcosystem(deps, "attempt_unlinked")
	return errRegistryNoAnswer
}

func invalidateTrust(deps Deps) {
	if deps.Trust != nil {
		deps.Trust.Invalidate()
	}
}

// newSealedKey makes the resource's key and seals its private half, whose plain bytes are wiped.
// kernel.SecretBox takes a string, so Seal gets a copy of the PEM that cannot be wiped: it lives
// until the garbage collector reuses it.
func newSealedKey(deps Deps) (kernel.SecretBytes, NewResourceKey, error) {
	key, err := deps.NewResourceKey()
	if err != nil {
		return kernel.SecretBytes{}, NewResourceKey{}, errors.New("ecosystem link: the resource key cannot be made")
	}
	defer clear(key.PEM)
	sealed, err := deps.Box.Seal(string(key.PEM))
	if err != nil {
		return kernel.SecretBytes{}, NewResourceKey{}, errors.New("ecosystem link: the resource key cannot be sealed")
	}
	key.PEM = nil
	return kernel.NewSecretBytes(sealed), key, nil
}

func warnEcosystem(deps Deps, reason string) {
	if deps.Logger != nil {
		deps.Logger.Warn("agents registry link failed", "reason", reason)
	}
}

// UnlinkEcosystem breaks the link: the registry is told, as far as it answers, and the gateway
// forgets the link whatever came of that. A link of the CALL_TOKEN_* variables is refused: unset
// them. A link made with a link string is unlinked also while they are set, or the start they stop
// could not be repaired. Without a link it does nothing. An attempt still in flight is aborted,
// with no audit record: there is no resource to name yet.
func UnlinkEcosystem(ctx context.Context, deps Deps, actor *string) (EcosystemStatus, error) {
	var none EcosystemStatus
	row, err := deps.Links.Get(ctx)
	if err != nil {
		return none, err
	}
	if row != nil && row.Source == EcosystemSourceEnv || row == nil && deps.EnvTrust {
		return none, errByEnvironment
	}
	if row == nil || row.State == domain.LinkUnlinked {
		return GetEcosystemStatus(ctx, deps)
	}
	if row.State == domain.LinkLinking {
		if err := deps.Links.AbortLink(ctx, row.Generation); err != nil {
			return none, err
		}
		invalidateTrust(deps)
		// The attempt may have completed meanwhile: that link is then unlinked.
		if row, err = deps.Links.Get(ctx); err != nil {
			return none, err
		}
		if row == nil || row.State == domain.LinkUnlinked {
			return GetEcosystemStatus(ctx, deps)
		}
	}
	told := false
	if deps.Trust != nil {
		if c, ok := deps.Trust.CredentialsOf(*row); ok {
			told = deps.Registry.UnlinkSelf(ctx, c) == nil // the adapter logs why not
		}
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ecosystemWriteTimeout)
	defer cancel()
	fact := domain.EcosystemUnlinkedFact(row.Issuer, row.ResourceID, told)
	if err := deps.Links.Unlink(wctx, []kernel.AuditEntry{{Action: fact.Action, ActorID: actor, Meta: fact.Meta}}); err != nil {
		return none, err
	}
	invalidateTrust(deps)
	status, err := GetEcosystemStatus(wctx, deps)
	status.RemoteFailed = !told
	return status, err
}

// GetEcosystemStatus reads the link. The feed is off without a key that can be used: in that case
// an error record of the trust snapshot says why.
func GetEcosystemStatus(ctx context.Context, deps Deps) (EcosystemStatus, error) {
	row, err := deps.Links.Get(ctx)
	if err != nil {
		return EcosystemStatus{}, err
	}
	// A row of the variables, with them unset, is no configuration.
	if row == nil || row.Source == EcosystemSourceEnv && !deps.EnvTrust {
		return EcosystemStatus{}, nil
	}
	// Without a trust nothing is read of the feed.
	snap, err := currentTrust(ctx, deps)
	if err != nil {
		return EcosystemStatus{}, err
	}
	return EcosystemStatus{
		Source: row.Source, State: row.State, Issuer: row.Issuer, ResourceID: row.ResourceID,
		ResourceName: row.ResourceName, FeedEnabled: snap.Resource != nil, FeedLastSuccessAt: row.FeedOKAt,
	}, nil
}
