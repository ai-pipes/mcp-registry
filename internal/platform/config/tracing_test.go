package config_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel/secrettest"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestTracing(t *testing.T) {
	const (
		general = "OTEL_EXPORTER_OTLP_ENDPOINT"
		traces  = "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"
		headers = "OTEL_EXPORTER_OTLP_HEADERS"
		own     = "OTEL_EXPORTER_OTLP_TRACES_HEADERS"
		on      = "http://c:4318"
		onURL   = "http://c:4318/v1/traces"
	)
	read := files(map[string]string{"/h": "authorization=Basic%20abc\n"})
	enabled := func(change func(*config.Tracing)) config.Tracing {
		tr := config.Tracing{Endpoint: onURL, ServiceName: "mcp-registry", Sampler: "parentbased_always_on", SamplerRatio: 1}
		if change != nil {
			change(&tr)
		}
		return tr
	}
	auth := []config.TracingHeader{{Name: "authorization", Value: config.NewSecret("Basic abc")}, {Name: "x-org", Value: config.NewSecret("1")}}

	cases := []struct {
		name string
		e    env
		want config.Tracing
		// issue and message of the only refusal; "" = the configuration is accepted
		issue, message string
	}{
		{name: "nothing", e: env{}},
		{name: "off ignores the rest", e: env{
			"OTEL_TRACES_SAMPLER": "bogus", "OTEL_TRACES_EXPORTER": "zipkin", "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc",
			headers: "novalue", headers + "_FILE": "/missing", own: "novalue", own + "_FILE": "/missing", "OTEL_RESOURCE_ATTRIBUTES": "x",
		}},
		{name: "general endpoint", e: env{general: on}, want: enabled(nil)},
		{
			name: "general endpoint with a path", e: env{general: "http://c:4318/base/"},
			want: enabled(func(tr *config.Tracing) { tr.Endpoint = "http://c:4318/base/v1/traces" }),
		},
		{
			name: "traces endpoint wins, unchanged", e: env{general: on, traces: "https://x/custom"},
			want: enabled(func(tr *config.Tracing) { tr.Endpoint = "https://x/custom" }),
		},
		{name: "SDK disabled", e: env{general: on, "OTEL_SDK_DISABLED": "true", "OTEL_TRACES_SAMPLER": "bogus"}},
		{name: "exporter none", e: env{traces: on, "OTEL_TRACES_EXPORTER": "none", "OTEL_TRACES_SAMPLER": "bogus"}},
		{name: "exporter otlp", e: env{
			general: on, "OTEL_TRACES_EXPORTER": "otlp", "OTEL_SDK_DISABLED": "false",
			"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
		}, want: enabled(nil)},
		{
			name: "unknown exporter", e: env{general: on, "OTEL_TRACES_EXPORTER": "zipkin"},
			issue: "OTEL_TRACES_EXPORTER", message: "must be otlp or none",
		},
		{
			name: "grpc", e: env{general: on, "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"},
			issue: "OTEL_EXPORTER_OTLP_PROTOCOL", message: "only http/protobuf is supported (usually port 4318)",
		},
		{
			name: "grpc for traces", e: env{general: on, "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "grpc"},
			issue: "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", message: "only http/protobuf is supported (usually port 4318)",
		},
		{
			name: "the traces protocol wins", e: env{general: on, "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "http/protobuf"},
			want: enabled(nil),
		},
		{name: "credentials in the endpoint", e: env{general: "https://user:hunter2@host"}, //nolint:gosec // G101: a fake credential the refusal must not echo
			issue: general, message: "must not contain credentials; use OTEL_EXPORTER_OTLP_HEADERS"},
		// The advice names the variable that counts: the traces headers replace the general ones.
		{name: "credentials beside headers for traces", e: env{general: "https://user:hunter2@host", own: "a=1"}, //nolint:gosec // G101: a fake credential the refusal must not echo
			issue: general, message: "must not contain credentials; use OTEL_EXPORTER_OTLP_TRACES_HEADERS"},
		{name: "credentials beside a file of headers for traces", e: env{traces: "https://user:hunter2@host/x", own + "_FILE": "/h"}, //nolint:gosec // G101: a fake credential the refusal must not echo
			issue: traces, message: "must not contain credentials; use OTEL_EXPORTER_OTLP_TRACES_HEADERS_FILE"},
		{name: "credentials beside a file of headers", e: env{general: "https://user:hunter2@host", headers + "_FILE": "/h"}, //nolint:gosec // G101: a fake credential the refusal must not echo
			issue: general, message: "must not contain credentials; use OTEL_EXPORTER_OTLP_HEADERS_FILE"},
		{name: "scheme", e: env{traces: "ftp://host/x"}, issue: traces, message: "must be an http or https URL"},
		{
			name: "not a URL", e: env{general: "c:4318"}, issue: general,
			message: "must be an absolute URL with a scheme, a host and a port of at most 65535, such as https://example.com",
		},
		{
			name: "headers", e: env{general: on, headers: " authorization=Basic%20abc , x-org=1,"},
			want: enabled(func(tr *config.Tracing) { tr.Headers = auth }),
		},
		{
			name: "a plus and an equals sign stay", e: env{general: on, headers: "x-key=a+b=="},
			want: enabled(func(tr *config.Tracing) {
				tr.Headers = []config.TracingHeader{{Name: "x-key", Value: config.NewSecret("a+b==")}}
			}),
		},
		{
			name: "header without a value", e: env{general: on, headers: "a=1,novalue"}, issue: headers,
			message: "entry 2: must be name=value; entries are separated by commas",
		},
		{
			name: "header name", e: env{general: on, headers: "bad name=hunter2"}, issue: headers,
			message: "entry 1: not a valid HTTP header name",
		},
		{
			name: "empty header name", e: env{general: on, headers: "=hunter2"}, issue: headers,
			message: "entry 1: not a valid HTTP header name",
		},
		{
			name: "header encoding", e: env{general: on, headers: "a=hunter2%zz"}, issue: headers,
			message: "entry 1: the value is not valid percent-encoding",
		},
		{
			name: "header CR LF", e: env{general: on, headers: "a=hunter2%0D%0Ax:1"}, issue: headers,
			message: "entry 1: the value contains a control character",
		},
		{
			name: "header NUL", e: env{general: on, headers: "a=hunter2%00"}, issue: headers,
			message: "entry 1: the value contains a control character",
		},
		{
			name: "headers from a file", e: env{general: on, headers + "_FILE": "/h"},
			want: enabled(func(tr *config.Tracing) { tr.Headers = auth[:1] }),
		},
		{
			name: "headers and file", e: env{general: on, headers: "a=hunter2", headers + "_FILE": "/h"}, issue: headers + "_FILE",
			message: headers + " and " + headers + "_FILE are mutually exclusive; set only one (the file /h)",
		},
		{
			name: "traces headers", e: env{general: on, own: "authorization=Basic%20abc,x-org=1"},
			want: enabled(func(tr *config.Tracing) { tr.Headers = auth }),
		},
		{
			name: "traces headers replace the general ones",
			e:    env{general: on, headers: "x-general=1,broken", headers + "_FILE": "/missing", own: "authorization=Basic%20abc"},
			want: enabled(func(tr *config.Tracing) { tr.Headers = auth[:1] }),
		},
		{
			name: "traces headers from a file", e: env{general: on, headers: "x-general=1", own + "_FILE": "/h"},
			want: enabled(func(tr *config.Tracing) { tr.Headers = auth[:1] }),
		},
		{
			name: "traces headers and file", e: env{general: on, own: "a=hunter2", own + "_FILE": "/h"}, issue: own + "_FILE",
			message: own + " and " + own + "_FILE are mutually exclusive; set only one (the file /h)",
		},
		{
			name: "malformed traces headers", e: env{general: on, headers: "a=1", own: "a=1,hunter2"}, issue: own,
			message: "entry 2: must be name=value; entries are separated by commas",
		},
		{
			name: "service name", e: env{
				general: on, "OTEL_SERVICE_NAME": "b",
				"OTEL_RESOURCE_ATTRIBUTES": "deployment.environment.name=prod,service.name=a",
			},
			want: enabled(func(tr *config.Tracing) {
				tr.ServiceName = "b"
				tr.Attributes = []config.TracingAttribute{{Name: "deployment.environment.name", Value: "prod"}}
			}),
		},
		{
			name: "service name from the attributes", e: env{general: on, "OTEL_RESOURCE_ATTRIBUTES": "service.name=a%2Cb, k = v "},
			want: enabled(func(tr *config.Tracing) {
				tr.ServiceName = "a,b"
				tr.Attributes = []config.TracingAttribute{{Name: "k", Value: "v"}}
			}),
		},
		{
			name: "resource attributes", e: env{general: on, "OTEL_RESOURCE_ATTRIBUTES": "k=v,x"},
			issue: "OTEL_RESOURCE_ATTRIBUTES", message: "entry 2: must be key=value; entries are separated by commas",
		},
		{
			name: "ratio", e: env{general: on, "OTEL_TRACES_SAMPLER": "parentbased_traceidratio", "OTEL_TRACES_SAMPLER_ARG": "0.1"},
			want: enabled(func(tr *config.Tracing) { tr.Sampler, tr.SamplerRatio = "parentbased_traceidratio", 0.1 }),
		},
		{
			name: "ratio too high", e: env{general: on, "OTEL_TRACES_SAMPLER": "traceidratio", "OTEL_TRACES_SAMPLER_ARG": "2"},
			issue: "OTEL_TRACES_SAMPLER_ARG", message: "must be a number from 0 to 1",
		},
		{
			name: "ratio not a number", e: env{general: on, "OTEL_TRACES_SAMPLER": "parentbased_traceidratio", "OTEL_TRACES_SAMPLER_ARG": "x"},
			issue: "OTEL_TRACES_SAMPLER_ARG", message: "must be a number from 0 to 1",
		},
		{
			name: "the argument of another sampler is ignored", e: env{general: on, "OTEL_TRACES_SAMPLER": "always_off", "OTEL_TRACES_SAMPLER_ARG": "x"},
			want: enabled(func(tr *config.Tracing) { tr.Sampler = "always_off" }),
		},
		{
			name: "unknown sampler", e: env{general: on, "OTEL_TRACES_SAMPLER": "bogus"}, issue: "OTEL_TRACES_SAMPLER",
			message: "must be one of: always_on, always_off, traceidratio, parentbased_always_on, parentbased_always_off, parentbased_traceidratio",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := baseEnv(t)
			for k, v := range c.e {
				e[k] = v
			}
			cfg, err := config.Load(e, read)
			if c.issue == "" {
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(cfg.Tracing, c.want) {
					t.Fatalf("got %+v, want %+v", cfg.Tracing, c.want)
				}
				for i, h := range cfg.Tracing.Headers {
					if h.Value.Reveal() != c.want.Headers[i].Value.Reveal() {
						t.Fatalf("header %s has another value", h.Name)
					}
				}
				return
			}
			want := []config.Issue{{Name: c.issue, Message: c.message}}
			if got := issueOf(err); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Fatal("the error shows a value")
			}
		})
	}
}

func TestTracingSecretsNeverPrint(t *testing.T) {
	const value = "ZZ-otlp-header-value-01"
	for _, variable := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS"} {
		cfg, err := config.Load(baseEnv(t).with("OTEL_EXPORTER_OTLP_ENDPOINT", "http://c:4318",
			variable, "authorization="+value), noFiles)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Tracing.Headers) != 1 || cfg.Tracing.Headers[0].Value.Reveal() != value {
			t.Fatal("the header was not read")
		}
		forbidden := secrettest.Strings(t, value)
		secrettest.AssertUnprintable(t, "Tracing", cfg.Tracing, forbidden)
		for _, verb := range secrettest.Verbs {
			for _, f := range forbidden {
				if strings.Contains(fmt.Sprintf(verb, cfg), f) || strings.Contains(fmt.Sprintf(verb, &cfg), f) {
					t.Fatalf("Config shows the header value under %s", verb)
				}
			}
		}
		_, err = config.Load(baseEnv(t).with("OTEL_EXPORTER_OTLP_ENDPOINT", "http://c:4318",
			variable, "authorization="+value+",broken"), noFiles)
		if err == nil || strings.Contains(err.Error(), value) {
			t.Fatal("want a refusal without the value")
		}
	}
}
