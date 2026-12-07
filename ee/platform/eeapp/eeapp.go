// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package eeapp is the composition of the enterprise edition: the Edition cmd/mcp-registry-ee
// hands to the core's program. It may use the core's composition; nothing of the core imports it.
package eeapp

import (
	"os"

	"github.com/ai-pipes/mcp-registry/ee/migrations"
	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
)

// Edition is the enterprise edition: named ee, with its migration set (ee_NNNN_*.sql, applied after
// the core's) and the modules it adds to the core: the licence (LICENSE_KEY or LICENSE_KEY_FILE).
func Edition() app.Edition {
	return app.Edition{
		Name:          "ee",
		Extensions:    extensions,
		MigrationSets: []migrate.Set{{Name: migrate.EESet, Files: migrations.FS}},
	}
}

func readTextFile(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the operator names the file (LICENSE_KEY_FILE); that is the feature
	return string(b), err
}

// extensions are the edition's modules, read from the environment: the licence with the key of
// LICENSE_KEY or LICENSE_KEY_FILE (by the rule of SECRETS_KEY_FILE) and the built-in public keys. A
// refused variable is a configuration error; a key that does not verify is not (the server starts
// as the core and logs one warn record).
func extensions(env map[string]string) ([]app.Extension, error) {
	key, err := config.SecretVar(env, "LICENSE_KEY", readTextFile)
	if err != nil {
		return nil, err
	}
	lic := license.Load(license.Config{Key: key}, license.Keys())
	return []app.Extension{lic.Extension()}, nil
}
