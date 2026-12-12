// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package auditexport is the enterprise edition's audit export module: a tamper-evident chain over
// the core's audit log, signed exports and retention rules per action prefix. This root package is
// the module's public surface; the edition's composition (ee/platform) wires it, and nothing else
// imports its layers.
package auditexport
