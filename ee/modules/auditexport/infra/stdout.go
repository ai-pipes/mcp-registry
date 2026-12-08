// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
)

// StdoutSink writes each exported record as one info log record "audit", the record under the
// attribute audit, through the server's logger (and its redaction).
type StdoutSink struct{ logger *slog.Logger }

var _ app.Sender = StdoutSink{}

// NewStdoutSink is the stdout sink over logger.
func NewStdoutSink(logger *slog.Logger) StdoutSink { return StdoutSink{logger: logger} }

// Name is the sink's name.
func (StdoutSink) Name() string { return "stdout" }

// Send logs every record of the batch; it never fails.
func (s StdoutSink) Send(ctx context.Context, batch [][]byte) error {
	for _, r := range batch {
		s.logger.InfoContext(ctx, "audit", "audit", json.RawMessage(r))
	}
	return nil
}
