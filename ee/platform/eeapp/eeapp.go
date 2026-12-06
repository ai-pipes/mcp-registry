// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package eeapp is the composition of the enterprise edition: the Edition cmd/mcp-registry-ee
// hands to the core's program. It may use the core's composition; nothing of the core imports it.
package eeapp

import (
	"github.com/ai-pipes/mcp-registry/ee/migrations"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
)

// Edition is the enterprise edition: named ee, with its migration set (ee_NNNN_*.sql, applied after
// the core's) and the modules it adds to the core. In this release it adds none yet.
func Edition() app.Edition {
	return app.Edition{
		Name:          "ee",
		Extensions:    extensions,
		MigrationSets: []migrate.Set{{Name: migrate.EESet, Files: migrations.FS}},
	}
}

// extensions are the edition's modules, read from the environment.
func extensions(map[string]string) ([]app.Extension, error) {
	return nil, nil
}
