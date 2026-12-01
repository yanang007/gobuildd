package e2e_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	collectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestCollectorReceivesToolAndBothExecuteAttempts(t *testing.T) {
	clients := make(chan exportedSpan, 4)
	attempts := make(chan *tracepb.Span, 4)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Content-Type") {
		case "application/json":
			spans, err := decodeExported(r.Body)
			if err != nil {
				t.Error(err)
				http.Error(w, "bad OTLP JSON", http.StatusBadRequest)
				return
			}
			for _, s := range spans {
				clients <- s
			}
		case "application/x-protobuf":
			if r.URL.Path != "/server-traces" {
				t.Errorf("server sent traces to %s", r.URL.Path)
			}
			batch := readTraceBatch(t, r)
			for _, rs := range batch.ResourceSpans {
				var service string
				for _, attr := range rs.Resource.Attributes {
					if attr.Key == "service.name" {
						service = attr.Value.GetStringValue()
					}
				}
				if service != "gobuildd-server" {
					t.Errorf("server service.name = %q", service)
				}
				for _, scope := range rs.ScopeSpans {
					for _, s := range scope.Spans {
						attempts <- s
					}
				}
			}
			w.Header().Set("Content-Type", "application/x-protobuf")
		default:
			t.Errorf("unexpected OTLP content type %s", r.Header.Get("Content-Type"))
		}
	}))
	defer collector.Close()
	addr, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXEC=1", "GOBUILDD_EXEC_GOROOTS="+goroot(t),
		"GOBUILDD_EXEC_DIR="+t.TempDir(), "OTEL_BSP_SCHEDULE_DELAY=20", "OTEL_SERVICE_NAME=", "OTEL_SDK_DISABLED=false",
		"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL=http/protobuf",
		"OTEL_EXPORTER_OTLP_ENDPOINT="+collector.URL+"/wrong", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT="+collector.URL+"/server-traces")
	proxy := retryExecutor(t, addr, nil)
	defer proxy.Close()
	session := runTracedCompile(t, proxy.URL, "OTEL_EXPORTER_OTLP_ENDPOINT=", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=")
	gobuilddTrace(t, []string{"TRACEPARENT=" + ciTraceparent, "GOBUILDD_TRACE_SESSION_DIR=" + session,
		"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL=http/json", "OTEL_EXPORTER_OTLP_ENDPOINT=" + collector.URL}, "export")
	var tool exportedSpan
	select {
	case tool = <-clients:
	case <-time.After(5 * time.Second):
		t.Fatal("collector received no client tool span")
	}
	if tool.Name != "compile example.com/p" || tool.TraceID != ciTraceparent[3:35] || tool.Attrs["gobuildd.dispatch"] != "remote" {
		t.Fatalf("unexpected client span %+v", tool)
	}
	results := map[string]string{}
	timeout := time.After(5 * time.Second)
	for range 2 {
		select {
		case s := <-attempts:
			if s.Name != "remote compile example.com/p" || s.Kind != tracepb.Span_SPAN_KIND_SERVER ||
				fmt.Sprintf("%x", s.ParentSpanId) != tool.SpanID ||
				fmt.Sprintf("%x", s.TraceId) != tool.TraceID || s.TraceState != "vendor=dispatch" {
				t.Errorf("Execute parent or identity mismatch: %v", s)
			}
			var result string
			durations := map[string]int64{}
			for _, a := range s.Attributes {
				if a.Key == "gobuildd.exec.result" {
					result = a.Value.GetStringValue()
				} else if strings.HasSuffix(a.Key, "_ns") {
					durations[a.Key] = a.Value.GetIntValue()
				}
			}
			for _, key := range []string{"gobuildd.exec.queue_ns", "gobuildd.exec.stage_ns", "gobuildd.exec.run_ns"} {
				duration, present := durations[key]
				if present != (result == "ok") || duration < 0 {
					t.Errorf("%s attempt: %s = %d, present = %t", result, key, duration, present)
				}
			}
			results[result] = fmt.Sprintf("%x", s.SpanId)
		case <-timeout:
			t.Fatalf("collector received %d of 2 Execute attempts; client span %s", len(results), tool.SpanID)
		}
	}
	if results["missing_inputs"] == "" || results["ok"] == "" || results["missing_inputs"] == results["ok"] {
		t.Errorf("Execute attempts %v", results)
	}
}

func readTraceBatch(t *testing.T, r *http.Request) *collectorpb.ExportTraceServiceRequest {
	t.Helper()
	var batch collectorpb.ExportTraceServiceRequest
	data, err := io.ReadAll(r.Body)
	if err == nil {
		err = proto.Unmarshal(data, &batch)
	}
	if err != nil {
		t.Errorf("decode OTLP protobuf: %v", err)
	}
	return &batch
}
