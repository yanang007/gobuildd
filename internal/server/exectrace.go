package server

import (
	"context"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/envconf"
)

// StartExecTracing configures the executor's OTLP/HTTP tracer from the server
// environment. The tracer is nil when disabled. Stop flushes pending spans.
func StartExecTracing() (tracer trace.Tracer, stop func()) {
	if strings.EqualFold(os.Getenv("OTEL_SDK_DISABLED"), "true") {
		return nil, func() {}
	}
	endpoint := envconf.OTLPTraceSetting(os.Getenv, "ENDPOINT")
	if endpoint == "" {
		return nil, func() {}
	}
	// The SDK falls back to localhost for malformed URLs. Export only to an
	// endpoint explicitly selected by the operator.
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		log.Print("gobuildd-server: invalid OTLP/HTTP trace endpoint; executor tracing disabled")
		return nil, func() {}
	}
	if protocol := envconf.OTLPTraceSetting(os.Getenv, "PROTOCOL"); protocol != "" && protocol != "http/protobuf" {
		log.Printf("gobuildd-server: unsupported OTLP traces protocol %q; executor tracing requires http/protobuf", protocol)
		return nil, func() {}
	}
	exporter, err := otlptracehttp.New(context.Background(), otlptracehttp.WithEndpointURL(endpoint))
	if err != nil {
		log.Printf("gobuildd-server: executor trace exporter: %v", err)
		return nil, func() {}
	}
	service := os.Getenv("OTEL_SERVICE_NAME")
	if service == "" {
		service = "gobuildd-server"
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
		sdktrace.WithBatcher(exporter),
	)
	return provider.Tracer("github.com/yanang007/gobuildd/executor"), func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := provider.Shutdown(ctx); err != nil {
			log.Printf("gobuildd-server: flushing executor traces: %v", err)
		}
	}
}
