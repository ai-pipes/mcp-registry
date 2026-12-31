package app

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	cathttp "github.com/ai-pipes/mcp-registry/internal/modules/catalog/http"
	catinfra "github.com/ai-pipes/mcp-registry/internal/modules/catalog/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
	"github.com/ai-pipes/mcp-registry/internal/platform/upstream"
)

// Operator-facing texts of the reference v1.0.1:apps/server/src/platform/scheduler.ts.
const (
	msgCatalogSyncDone = "catalog sync: done"
	msgCatalogSyncFail = "catalog sync: run failed"
)

// catalogWiring is the catalog module built from the runtime. Building it makes no request.
type catalogWiring struct {
	rt      Runtime
	id      identityWiring
	deps    catalog.Deps
	service *catalog.Service
	creds   *lateSyncCredentials // bound to the connections service by newConnectionsWiring
	// upstream is the one client of the process: the gateway shares it.
	upstream kernel.UpstreamClient
	interval time.Duration
}

// failedSync is one entry of the `failed` field of the `catalog sync: done` record.
type failedSync struct {
	Server string `json:"server"`
	Code   string `json:"code"`
}

func newCatalogWiring(rt Runtime, id identityWiring) catalogWiring {
	// The one client of the process: the catalog (the scheduler, the REST sync, the CLI) and the
	// gateway (call_tool) share it, and with it the pooled connections of each upstream URL.
	return catalogWiringOver(rt, id, catinfra.NewPg(rt.Pool), upstream.New(upstream.Options{DenyPrivate: rt.Config.UpstreamDenyPrivate}))
}

// catalogWiringOver builds the module over the given repositories and upstream client (tests hand
// in memory repositories and a fake client). It panics when Deps.Credentials would be nil.
func catalogWiringOver(rt Runtime, id identityWiring, repos catinfra.Repos, client kernel.UpstreamClient) catalogWiring {
	if id.service == nil {
		// A catalog without credentials would panic at the first personal-auth synchronisation.
		panic("catalog wiring: no sync credentials (the identity service is missing)")
	}
	creds := &lateSyncCredentials{identity: id.service}
	deps := catalog.Deps{
		Servers: repos.Servers, Tools: repos.Tools,
		Box: rt.Box, Clock: rt.Clock,
		Upstream:         client,
		Credentials:      creds,
		People:           catalogPeople{id.service},
		MaxResponseBytes: int64(rt.Config.UpstreamMaxResponseBytes),
		MaxTools:         rt.Config.SyncMaxTools,
		Logger:           rt.Logger,
		Checker:          toolChecker{},
	}
	// UPSTREAM_WATCH=on: the same client follows the upstreams' change streams (design Part H).
	if wt, ok := client.(kernel.UpstreamWatcher); ok && rt.Config.UpstreamWatch {
		deps.Watcher = wt
		deps.PanicFrames = logging.PanicFrames
	}
	// Whether anything is published is told at each publication: a link may come at any time.
	deps.Ecosystem = catalogEcosystem{id.service}
	// a2a servers: their cards are read, and what they need is required, through the bridge.
	deps.Agents, deps.Bridge = catalogAgents{id.service}, catalogBridge{id.service}
	deps.AgentHosts = rt.Config.A2AAllowedHosts
	service := catalog.New(deps)
	if id.catalog != nil {
		id.catalog.service = service
	}
	return catalogWiring{
		rt: rt, id: id, deps: deps, service: service, creds: creds, upstream: client,
		interval: time.Duration(rt.Config.SyncIntervalHours) * time.Hour,
	}
}

// toolChecker is the catalog's ToolChecker over the content checks of skills: the same rules for
// everything an agent reads.
type toolChecker struct{}

func (toolChecker) CheckTool(ctx context.Context, texts []catalog.ToolText) (catalog.ToolChecks, error) {
	in := make([]artifacts.NamedText, len(texts))
	for i, t := range texts {
		in[i] = artifacts.NamedText{Name: t.Field, Text: t.Text}
	}
	report, err := artifacts.CheckTexts(ctx, in)
	if err != nil {
		return catalog.ToolChecks{}, err
	}
	out := catalog.ToolChecks{High: report.High, Warnings: report.Warnings}
	for _, f := range report.Findings {
		out.Findings = append(out.Findings, catalog.ToolFinding{Rule: f.Rule, Severity: string(f.Severity), Field: f.Path, Description: f.Description})
	}
	return out, nil
}

// catalogPeople is the catalog's People port over identity's root: which user ids name a stored
// person or service account, for an access that grants a server to people by id.
type catalogPeople struct{ svc *identity.Service }

func (p catalogPeople) Existing(ctx context.Context, ids []string) ([]string, error) {
	return p.svc.ExistingUsers(ctx, ids)
}

// catalogEcosystem is the catalog's EcosystemPublisher port over identity's root, which holds the
// key of the gateway's resource in the agents registry.
type catalogEcosystem struct{ svc *identity.Service }

func (e catalogEcosystem) PublishSections(ctx context.Context, sections []catalog.EcosystemSection) error {
	out := make([]identity.Section, len(sections))
	for i, s := range sections {
		out[i] = identity.Section{Name: s.Name, Title: s.Title}
	}
	return e.svc.PublishSections(ctx, out)
}

// module is what the catalog adds to the server: its routes with identity's guards, the jobs and
// the handlers of ecosystem_changed and identity.ecosystem_linked, which publish the list of the
// open servers (a failure is retried by the outbox and later made good by the job). Its events
// tools_changed, tools_removed and server_changed go to platform.outbox in the aggregate's transaction; the search module's
// handlers (registered in search.go) deliver those, and the outbox worker starts because the
// handler table is not empty.
func (w catalogWiring) module() Module {
	routes, prefixes := cathttp.Routes(w.id.service, w.deps)
	m := Module{
		Routes:   routes,
		Prefixes: prefixes,
		Jobs:     w.jobs(),
		Emits:    catalog.EventTypes(),
		Handlers: map[string]outbox.Handler{
			catalog.EventEcosystemChanged: func(ctx context.Context, _ map[string]any) error {
				return w.publishSections(ctx)
			},
			// What the bridge card must require changed.
			catalog.EventBridgeNeedsChanged: func(ctx context.Context, _ map[string]any) error {
				return w.service.PublishBridgeNeeds(ctx)
			},
			// A new link: its registry has no sections of this gateway yet. The link may have been
			// made by the CLI or another replica, so it is read again.
			identity.EventEcosystemLinked: func(ctx context.Context, _ map[string]any) error {
				w.id.service.ForgetTrust()
				return errors.Join(w.publishSections(ctx), w.service.PublishBridgeNeeds(ctx))
			},
		},
		Commands: w.commands(),
	}
	// The upstream client's idle connections close at the very end of the shutdown, after the
	// gateway's calls and the scheduler's syncs (its only users) stopped.
	if c, ok := w.upstream.(interface{ Close() }); ok {
		m.Closers = []func(context.Context) error{func(context.Context) error { c.Close(); return nil }}
	}
	return m
}

// watchRestart is the wait before the watch job runs again after it returned while the lead
// lasted (it returns only when its context ends, so in practice never).
const watchRestart = time.Minute

// ecosystemEvery is how often the list of open servers is published anew.
const ecosystemEvery = 10 * time.Minute

// bridgeNeedsEvery is how often what the bridge card requires is published anew.
const bridgeNeedsEvery = 10 * time.Minute

// publishSections publishes the open servers to the agents registry; without a resource key there
// it does nothing and reads nothing of the catalog.
func (w catalogWiring) publishSections(ctx context.Context) error {
	on, err := w.id.service.PublishesSections(ctx)
	if err != nil || !on {
		return err
	}
	return w.service.PublishEcosystemSections(ctx)
}

// jobs are the synchronisation, with UPSTREAM_WATCH=on the watcher, and the publication of the
// open servers: leader-only like every job, so one replica holds the change
// streams and the end of the lead closes them. The publication also runs at start: it is what
// makes good a change whose event was lost (a replica of an older release marks it processed).
func (w catalogWiring) jobs() []scheduler.Job {
	jobs := []scheduler.Job{{Name: "catalog-sync", Every: w.interval, Run: w.syncAll}}
	if w.rt.Config.UpstreamWatch {
		jobs = append(jobs, scheduler.Job{Name: "catalog-watch", Every: watchRestart, Run: w.service.Watch})
	}
	// bridge-needs makes good a change of the needs whose event or republication was lost.
	return append(jobs,
		scheduler.Job{Name: "ecosystem-sections", Every: ecosystemEvery, Run: w.publishSections},
		scheduler.Job{Name: "bridge-needs", Every: bridgeNeedsEvery, Run: w.service.PublishBridgeNeeds})
}

// syncAll is the job of v1.0.1:apps/server/src/platform/scheduler.ts syncAll: every active server, at start and then every
// SYNC_INTERVAL_HOURS (after the run ends). A failure is logged here and does not stop the
// schedule; one caused by the shutdown is left to the scheduler, which does not log it (and a
// run in flight is cancelled through ctx, with its upstream calls).
func (w catalogWiring) syncAll(ctx context.Context) error {
	outcomes, err := w.service.SyncAllServers(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		w.rt.Logger.Error(msgCatalogSyncFail, logging.ErrAttr(err))
		return nil
	}
	failed := []failedSync{}
	for _, o := range outcomes {
		if !o.OK {
			failed = append(failed, failedSync{Server: o.Slug, Code: o.Code})
		}
	}
	w.rt.Logger.Info(msgCatalogSyncDone, "servers", len(outcomes), "failed", failed)
	return nil
}
