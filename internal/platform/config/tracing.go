package config

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	defaultServiceName = "mcp-registry"
	defaultSampler     = "parentbased_always_on"
)

var samplers = []string{"always_on", "always_off", "traceidratio", defaultSampler, "parentbased_always_off", "parentbased_traceidratio"}

// Tracing is the OpenTelemetry trace export, read from the standard OTEL_* variables. The zero
// value is "tracing is off".
type Tracing struct {
	Endpoint     string // full URL of the traces endpoint; "" = tracing is off
	Headers      []TracingHeader
	ServiceName  string // default "mcp-registry"
	Attributes   []TracingAttribute
	Sampler      string  // default "parentbased_always_on"
	SamplerRatio float64 // default 1
}

// TracingHeader is one header of an export request.
type TracingHeader struct {
	Name  string
	Value Secret
}

// TracingAttribute is one resource attribute other than service.name.
type TracingAttribute struct{ Name, Value string }

// loadTracing turns tracing on when an endpoint is given and neither OTEL_SDK_DISABLED nor
// OTEL_TRACES_EXPORTER=none turns it off. Only then are the other OTEL_* variables judged: without
// tracing they must not break a start.
func loadTracing(set map[string]string, readFile func(string) (string, error), cfg *Config, c *issues) {
	endpointVar, path := "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", ""
	if set[endpointVar] == "" {
		endpointVar, path = "OTEL_EXPORTER_OTLP_ENDPOINT", "v1/traces"
	}
	exporter := set["OTEL_TRACES_EXPORTER"]
	if set[endpointVar] == "" || strings.EqualFold(set["OTEL_SDK_DISABLED"], "true") || exporter == "none" {
		return
	}
	if exporter != "" && exporter != "otlp" {
		c.add("OTEL_TRACES_EXPORTER", "must be otlp or none")
	}
	protocolVar := "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"
	if set[protocolVar] == "" {
		protocolVar = "OTEL_EXPORTER_OTLP_PROTOCOL"
	}
	if p := set[protocolVar]; p != "" && p != "http/protobuf" {
		c.add(protocolVar, "only http/protobuf is supported (usually port 4318)")
	}

	t := &cfg.Tracing
	t.Endpoint = tracingEndpoint(set, endpointVar, path, c)
	t.Headers = tracingHeaders(set, readFile, c)
	t.ServiceName, t.Attributes = tracingResource(set, c)
	t.Sampler = enumVar(set, "OTEL_TRACES_SAMPLER", defaultSampler, samplers, c)
	t.SamplerRatio = 1
	if strings.HasSuffix(t.Sampler, "traceidratio") {
		t.SamplerRatio = floatVar(set, "OTEL_TRACES_SAMPLER_ARG", 1, 0, 1, c)
	}
}

// tracingEndpoint reads the endpoint variable name; join is the path the general endpoint gets
// appended, "" for the traces endpoint, which is used as it is.
func tracingEndpoint(set map[string]string, name, join string, c *issues) string {
	v := urlVar(set, name, true, c)
	if v == "" {
		return ""
	}
	u, err := url.Parse(v) // urlVar has parsed it, so err is nil
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https"):
		c.add(name, "must be an http or https URL")
	case u.User != nil:
		c.add(name, "must not contain credentials; use "+headersVar(set))
	case join != "":
		return u.JoinPath(join).String()
	default:
		return v
	}
	return ""
}

// headersVar is the variable the headers of the export come from; the general one when none is set.
func headersVar(set map[string]string) string {
	const general, traces = "OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS"
	for _, name := range []string{traces, traces + "_FILE", general, general + "_FILE"} {
		if set[name] != "" {
			return name
		}
	}
	return general
}

// tracingHeaders reads OTEL_EXPORTER_OTLP_TRACES_HEADERS or, when neither it nor its _FILE twin is
// set, OTEL_EXPORTER_OTLP_HEADERS: the two lists are never merged. An issue names the entry by its
// position and never quotes it: any part of it may be the secret.
func tracingHeaders(set map[string]string, readFile func(string) (string, error), c *issues) []TracingHeader {
	name := strings.TrimSuffix(headersVar(set), "_FILE")
	raw, ok := fromFile(set, name, readFile, c)
	if _, hasFile := set[name+"_FILE"]; !hasFile {
		raw = set[name]
	} else if ok {
		name += "_FILE"
	}
	var out []TracingHeader
	for _, p := range pairs(raw, name, "name=value", c) {
		switch {
		case !isHeaderName(p.name):
			c.add(name, fmt.Sprintf("entry %d: not a valid HTTP header name", p.entry))
		case strings.ContainsFunc(p.value, func(r rune) bool { return (r < ' ' && r != '\t') || r == 0x7f }):
			c.add(name, fmt.Sprintf("entry %d: the value contains a control character", p.entry))
		default:
			out = append(out, TracingHeader{Name: p.name, Value: NewSecret(p.value)})
		}
	}
	return out
}

// tracingResource reads OTEL_RESOURCE_ATTRIBUTES and OTEL_SERVICE_NAME, which wins over a
// service.name among the attributes.
func tracingResource(set map[string]string, c *issues) (service string, attributes []TracingAttribute) {
	const name = "OTEL_RESOURCE_ATTRIBUTES"
	service = defaultServiceName
	for _, p := range pairs(set[name], name, "key=value", c) {
		switch {
		case p.name != "service.name":
			attributes = append(attributes, TracingAttribute{Name: p.name, Value: p.value})
		case p.value != "":
			service = p.value
		}
	}
	return stringVar(set, "OTEL_SERVICE_NAME", service), attributes
}

type pair struct {
	entry       int // from 1
	name, value string
}

// pairs parses the comma-separated key=value list of the OpenTelemetry specification: spaces around
// keys and values are dropped and values are percent-decoded (a "+" stays a "+").
func pairs(raw, name, shape string, c *issues) []pair {
	var out []pair
	for i, entry := range strings.Split(raw, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		key, value, found := strings.Cut(entry, "=")
		if !found {
			c.add(name, fmt.Sprintf("entry %d: must be %s; entries are separated by commas", i+1, shape))
			continue
		}
		decoded, err := url.PathUnescape(strings.TrimSpace(value))
		if err != nil {
			c.add(name, fmt.Sprintf("entry %d: the value is not valid percent-encoding", i+1))
			continue
		}
		out = append(out, pair{i + 1, strings.TrimSpace(key), decoded})
	}
	return out
}

// isHeaderName reports whether s is an RFC 9110 token.
func isHeaderName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			return false
		}
	}
	return s != ""
}
