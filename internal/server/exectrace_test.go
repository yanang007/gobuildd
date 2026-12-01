package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	collectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/internal/server"
)

func TestExecutorExportRequiresExplicitEndpointAndEnabledSDK(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "")
	for _, tc := range []struct {
		name, base, traces, disabled string
		want                         bool
	}{
		{"default", "", "", "", false},
		{"traces", "", "http://localhost:4318/custom", "", true},
		{"base", "http://localhost:4318", "", "", true},
		{"disabled", "http://localhost:4318", "", "TRUE", false},
		{"malformed", "", "%", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", tc.base)
			t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", tc.traces)
			t.Setenv("OTEL_SDK_DISABLED", tc.disabled)
			tracer, stop := server.StartExecTracing()
			defer stop()
			if (tracer != nil) != tc.want {
				t.Errorf("tracer enabled = %v, want %v", tracer != nil, tc.want)
			}
		})
	}
}

func TestExecutorExportProtocol(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_SDK_DISABLED", "")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")
	for _, tc := range []struct {
		tracesProtocol string
		want           bool
	}{
		{"", false}, {"http/json", false}, {"http/protobuf", true},
	} {
		t.Setenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", tc.tracesProtocol)
		tracer, stop := server.StartExecTracing()
		stop()
		if (tracer != nil) != tc.want {
			t.Errorf("traces protocol %q enabled = %v, want %v", tc.tracesProtocol, tracer != nil, tc.want)
		}
	}
}

const sampledParent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func startUnprovisionedExecutor(t *testing.T, tracer trace.Tracer) string {
	t.Helper()
	runner := execserver.NewRunner(nil, execserver.NewToolchains(), execserver.RunnerOptions{})
	srv := httptest.NewServer(execserver.NewHandler(runner, nil, "", execserver.WithTracer(tracer)))
	t.Cleanup(srv.Close)
	return srv.URL
}

func executeMissingToolchain(t *testing.T, addr, parent string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr+"/exec/execute",
		strings.NewReader(`{"toolchain":"missing","platform":{"gobuildd.tool":"compile","gobuildd.package":"example.com/pkg"}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("traceparent", parent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var result executor.ExecuteResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || resp.StatusCode != http.StatusOK || result.Status != executor.StatusNoToolchain || !result.Fallback {
		t.Fatalf("Execute: %s %+v, err %v", resp.Status, result, err)
	}
}

func TestShutdownExportsEarlyFailureOnlyForSampledRemoteParent(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "http/protobuf")
	batches := make(chan *collectorpb.ExportTraceServiceRequest, 4)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" {
			t.Errorf("base endpoint resolved to %s", r.URL.Path)
		}
		var batch collectorpb.ExportTraceServiceRequest
		body, err := io.ReadAll(r.Body)
		if err == nil {
			err = proto.Unmarshal(body, &batch)
		}
		if err != nil {
			t.Error(err)
			return
		}
		batches <- &batch
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_SERVICE_NAME", "exec-host")
	t.Setenv("OTEL_SDK_DISABLED", "")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_on")
	t.Setenv("OTEL_BSP_SCHEDULE_DELAY", "60000")
	tracer, stop := server.StartExecTracing()
	addr := startUnprovisionedExecutor(t, tracer)
	for _, parent := range []string{"", "malformed", strings.TrimSuffix(sampledParent, "01") + "00", sampledParent} {
		executeMissingToolchain(t, addr, parent)
	}
	stop()
	if len(batches) != 1 {
		t.Fatalf("shutdown exported %d batches, want 1", len(batches))
	}
	batch := <-batches
	if len(batch.ResourceSpans) != 1 || len(batch.ResourceSpans[0].ScopeSpans) != 1 {
		t.Fatalf("unexpected batch %v", batch)
	}
	rs := batch.ResourceSpans[0]
	var service string
	for _, a := range rs.Resource.Attributes {
		if a.Key == "service.name" {
			service = a.Value.GetStringValue()
		}
	}
	if service != "exec-host" {
		t.Errorf("service.name = %q", service)
	}
	spans := rs.ScopeSpans[0].Spans
	if len(spans) != 1 {
		t.Fatalf("expected one sampled child after 4 Execute requests, got %d", len(spans))
	}
	var result string
	for _, a := range spans[0].Attributes {
		if a.Key == "gobuildd.exec.result" {
			result = a.Value.GetStringValue()
		}
		if strings.HasSuffix(a.Key, "_ns") {
			t.Errorf("early failure recorded a phase: %v", a)
		}
	}
	if spans[0].Name != "remote compile example.com/pkg" || result != "no_toolchain" {
		t.Errorf("early failure: %v", spans[0])
	}
}

func TestUnresponsiveCollectorLeavesExecuteAvailableAndShutdownBounded(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "http/protobuf")
	entered, release := make(chan struct{}, 4), make(chan struct{})
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		http.Error(w, "collector unavailable", http.StatusBadRequest)
	}))
	defer collector.Close()
	defer close(release)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_TIMEOUT", "30000")
	t.Setenv("OTEL_BSP_MAX_EXPORT_BATCH_SIZE", "1")
	t.Setenv("OTEL_SDK_DISABLED", "")
	tracer, stop := server.StartExecTracing()
	addr := startUnprovisionedExecutor(t, tracer)
	executeMissingToolchain(t, addr, sampledParent)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no exporter request")
	}
	// The exporter is still waiting for the first batch. Execute must continue.
	executeMissingToolchain(t, addr, sampledParent)
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown waited for the blocked collector")
	}
}
