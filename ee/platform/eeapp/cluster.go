// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"

	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// haFeature is the licence feature of the chart's cluster mode.
const haFeature = "ha"

// msgClusterNotLicensed is the one consequence of CLUSTER_MODE=on without the feature: a gateway
// is never less available because a licence is missing or has ended.
const msgClusterNotLicensed = "cluster: the licence does not include ha; the replicas keep working"

// clusterModeOf reads CLUSTER_MODE, which the chart sets with cluster.enabled.
func clusterModeOf(env map[string]string) (bool, error) {
	switch env["CLUSTER_MODE"] {
	case "", "off":
		return false, nil
	case "on":
		return true, nil
	default:
		return false, config.Issue{Name: "CLUSTER_MODE", Message: "must be on or off"}
	}
}

// clusterExtension is the module of CLUSTER_MODE=on. It judges the licence at the first lead of a
// process, so the replicas of one rollout write the record once, and it has no hook that readiness,
// the lease or the shutdown could depend on.
func clusterExtension(lic *license.License) app.Extension {
	return func(rt app.Runtime, _ app.Core) app.Module {
		logger, clock := rt.Logger, rt.Clock
		return app.Module{FirstStart: func(ctx context.Context) {
			if !lic.Allows(haFeature, clock.Now()) {
				logger.WarnContext(ctx, msgClusterNotLicensed)
			}
		}}
	}
}
