package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// clearOTelEnv unsets every OTEL_* variable the server tracing setup reads,
// so a developer's own environment cannot leak into a test.
func clearOTelEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"OTEL_TRACES_EXPORTER",
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS",
		"OTEL_EXPORTER_OTLP_TIMEOUT", "OTEL_EXPORTER_OTLP_TRACES_TIMEOUT",
		"OTEL_EXPORTER_OTLP_COMPRESSION", "OTEL_EXPORTER_OTLP_TRACES_COMPRESSION",
		"OTEL_SERVICE_NAME", "OTEL_RESOURCE_ATTRIBUTES",
	} {
		t.Setenv(k, "")
	}
}

func TestTracingUnconfiguredIsNoop(t *testing.T) {
	clearOTelEnv(t)
	tp, shutdown, err := newTracerProvider(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tp.(noop.TracerProvider); !ok {
		t.Errorf("provider is %T; want a no-op provider with no OTLP endpoint", tp)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("no-op shutdown: %v", err)
	}
}

func TestTracingExporterNoneIsNoop(t *testing.T) {
	clearOTelEnv(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	tp, shutdown, err := newTracerProvider(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer shutdown(context.Background())
	if _, ok := tp.(noop.TracerProvider); !ok {
		t.Errorf("provider is %T; want a no-op provider with OTEL_TRACES_EXPORTER=none", tp)
	}
}

func TestTracingUnsupportedExporterFails(t *testing.T) {
	clearOTelEnv(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_TRACES_EXPORTER", "console")
	if _, _, err := newTracerProvider(context.Background()); err == nil {
		t.Error("OTEL_TRACES_EXPORTER=console was accepted; want an error naming the supported values")
	}
}

func TestTracingServiceName(t *testing.T) {
	for _, tc := range []struct {
		name, service, attrs, want string
	}{
		{name: "default", want: "gobuildd-server"},
		{name: "OTEL_SERVICE_NAME", service: "cache-a", want: "cache-a"},
		{name: "OTEL_RESOURCE_ATTRIBUTES", attrs: "service.name=cache-b,deployment.environment=ci", want: "cache-b"},
		{name: "OTEL_SERVICE_NAME wins", service: "cache-a", attrs: "service.name=cache-b", want: "cache-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearOTelEnv(t)
			t.Setenv("OTEL_SERVICE_NAME", tc.service)
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", tc.attrs)
			res, err := serverResource(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			got, _ := res.Set().Value(attribute.Key("service.name"))
			if got.AsString() != tc.want {
				t.Errorf("service.name = %q; want %q", got.AsString(), tc.want)
			}
		})
	}
}

// TestTracingExportsOnShutdown checks that a configured provider exports
// OTLP/HTTP protobuf to the standard path and that shutdown flushes the
// batch processor's queue.
func TestTracingExportsOnShutdown(t *testing.T) {
	clearOTelEnv(t)
	var (
		mu    sync.Mutex
		posts []string // path and content type of each request
	)
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		posts = append(posts, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer recv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", recv.URL)

	tp, shutdown, err := newTracerProvider(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tp.(*sdktrace.TracerProvider); !ok {
		t.Fatalf("provider is %T; want the SDK provider with an OTLP endpoint", tp)
	}
	_, span := tp.Tracer("test").Start(context.Background(), "probe")
	span.End()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := "POST /v1/traces application/x-protobuf"; len(posts) != 1 || posts[0] != want {
		t.Errorf("receiver got %q; want exactly one %q", posts, want)
	}
}
