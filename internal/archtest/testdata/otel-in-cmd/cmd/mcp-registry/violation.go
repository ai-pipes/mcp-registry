// Fixture: otel-outside-tracing, for the binaries (which may import any other vendor)
package main

import _ "go.opentelemetry.io/otel/trace"

func main() {}
