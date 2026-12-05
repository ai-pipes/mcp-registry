// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package migrations embeds the enterprise edition's migration set: files ee_NNNN_*.sql, applied
// by mcp-registry-ee after the core's set and recorded by name in platform.schema_migrations, which
// the core binary skips (migration sets). An applied file is never edited.
package migrations

import "embed"

// FS holds every migration file of the set at its root.
//
//go:embed *.sql
var FS embed.FS
