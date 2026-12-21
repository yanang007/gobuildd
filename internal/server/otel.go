package server

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// defaultServiceName is the service.name of server spans unless
// OTEL_SERVICE_NAME or OTEL_RESOURCE_ATTRIBUTES names another.
const defaultServiceName = "gobuildd-server"

// tracerScope is the instrumentation scope of the server's request spans.
const tracerScope = "github.com/yanang007/gobuildd/internal/server"

// newTracerProvider returns the server's tracer provider, configured only by
// the standard OTEL_* variables, and a func that flushes and stops it.
//
// With an OTLP endpoint (OTEL_EXPORTER_OTLP_ENDPOINT or
// OTEL_EXPORTER_OTLP_TRACES_ENDPOINT) spans are exported over OTLP/HTTP
// through a batch span processor, so export never blocks a request. The
// exporter reads the rest of its OTEL_EXPORTER_OTLP_* settings itself.
// Without one, or with OTEL_TRACES_EXPORTER=none, the provider is a no-op.
//
// Only the server links the SDK; the client must not (ADR 0007).
func newTracerProvider(ctx context.Context) (trace.TracerProvider, func(context.Context) error, error) {
	enabled, err := tracingEnabled(os.Getenv("OTEL_TRACES_EXPORTER"))
	if err != nil {
		return nil, nil, err
	}
	if !enabled || strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) == "" &&
		strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")) == "" {
		return noop.NewTracerProvider(), noShutdown, nil
	}
	res, err := serverResource(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("tracing resource: %w", err)
	}
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("OTLP trace exporter: %w", err)
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
	return tp, tp.Shutdown, nil
}

func tracingEnabled(value string) (bool, error) {
	switch strings.TrimSpace(value) {
	case "", "otlp":
		return true, nil
	case "none":
		return false, nil
	default:
		return false, fmt.Errorf("invalid OTEL_TRACES_EXPORTER: use otlp or none")
	}
}

func noShutdown(context.Context) error { return nil }

// tracingFlushTimeout bounds how long shutdown waits to export the spans
// still queued, so an unreachable collector cannot hold the server up.
const tracingFlushTimeout = 5 * time.Second

// flushTracing exports the queued spans and stops the provider through
// shutdown, giving up after tracingFlushTimeout. A failure is logged: the
// server is stopping either way.
func flushTracing(shutdown func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), tracingFlushTimeout)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		log.Printf("gobuildd-server: tracing shutdown: %v", err)
	}
}

// serverResource describes the server process: service.name defaults to
// gobuildd-server, and OTEL_RESOURCE_ATTRIBUTES and OTEL_SERVICE_NAME (which
// wins over a service.name in the former) override it.
func serverResource(ctx context.Context) (*resource.Resource, error) {
	base := resource.NewSchemaless(attribute.String("service.name", defaultServiceName))
	env, err := resource.New(ctx, resource.WithTelemetrySDK(), resource.WithFromEnv())
	if err != nil {
		return nil, err
	}
	// On a conflicting key the second resource wins.
	return resource.Merge(base, env)
}
