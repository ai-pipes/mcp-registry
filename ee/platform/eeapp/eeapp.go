// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package eeapp is the composition of the enterprise edition: the Edition cmd/mcp-registry-ee
// hands to the core's program. It may use the core's composition; nothing of the core imports it.
package eeapp

import (
	"crypto/ed25519"
	"os"

	"github.com/ai-pipes/mcp-registry/ee/migrations"
	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
)

// Edition is the enterprise edition: named ee, with its migration set (ee_NNNN_*.sql, applied after
// the core's) and the modules it adds to the core: the licence (LICENSE_KEY or LICENSE_KEY_FILE)
// SCIM provisioning (its token commands always, the rest with SCIM=on), audit export (with the
// licence feature audit_export) and code mode (with CODE_MODE=on and the licence feature code_mode).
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

// extensions are the edition's modules, read from the environment with the built-in public keys.
func extensions(env map[string]string) ([]app.Extension, error) {
	return extensionsWith(env, license.Keys())
}

// extensionsWith are the edition's modules: the licence with the key of LICENSE_KEY or
// LICENSE_KEY_FILE (by the rule of SECRETS_KEY_FILE) verified against keys, then the scim module
// over the same licence value (one parse for all; with SCIM off it carries only the token
// commands), then the audit export module (with audit_export licensed), then the code mode module
// (with CODE_MODE=on and code_mode licensed; it also sends the key to the code runners). A refused
// variable (the key's, SCIM, SCIM_GROUP_NAME, AUDIT_CHAIN_KEY, AUDIT_RETENTION, CODE_MODE,
// CODE_RUNNER_URL, CODE_RUNNER_TOKEN) is a configuration error; a key that does not verify is not
// (the server starts as the core and logs one warn record).
func extensionsWith(env map[string]string, keys map[string]ed25519.PublicKey) ([]app.Extension, error) {
	key, err := config.SecretVar(env, "LICENSE_KEY", readTextFile)
	if err != nil {
		return nil, err
	}
	scim, err := scimSettingsOf(env)
	if err != nil {
		return nil, err
	}
	audit, err := auditExportSettingsOf(env)
	if err != nil {
		return nil, err
	}
	codeMode, err := codeModeSettingsOf(env)
	if err != nil {
		return nil, err
	}
	lic := license.Load(license.Config{Key: key}, keys)
	return []app.Extension{
		lic.Extension(), scimExtension(scim, lic), auditExportExtension(audit, lic), codeModeExtension(codeMode, lic, key),
	}, nil
}
