// Package tracing is the OpenTelemetry side of kernel.Tracer: the SDK's provider and an exporter
// that sends the spans as OTLP over HTTP. It is the only package that imports OpenTelemetry
// (otel-outside-tracing: go-arch-lint and depguard).
//
// The exporter is our own client under otlptrace: the ready one (otlptracehttp) links gRPC, which
// the server's binaries must not (internal/archtest TestServerBinariesDoNotLinkGRPC), and reads the
// proxy variables. A collector that is down or slow costs spans, never a request.
package tracing
