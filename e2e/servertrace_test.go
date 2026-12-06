package e2e_test

import (
	"compress/gzip"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// receivedSpan is the part of a span the test OTLP receiver got that the
// tests check.
type receivedSpan struct {
	Service, Name, TraceID, SpanID, ParentSpanID string
	Kind                                         tracepb.Span_SpanKind
	// Attrs holds each attribute's value as text (see attrString).
	Attrs map[string]string
}

// attrString is an OTLP attribute value as text: a string as is, an int or
// a double in decimal and a bool as true or false.
func attrString(v *commonpb.AnyValue) string {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10)
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64)
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue)
	}
	return ""
}

// otlpReceiver is a test OTLP/HTTP trace receiver: it decodes every
// protobuf ExportTraceServiceRequest posted to /v1/traces.
type otlpReceiver struct {
	URL   string
	mu    sync.Mutex
	spans []receivedSpan
}

func newOTLPReceiver(t *testing.T) *otlpReceiver {
	t.Helper()
	recv := &otlpReceiver{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/traces" {
			http.NotFound(w, r)
			return
		}
		var body io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer zr.Close()
			body = zr
		}
		data, err := io.ReadAll(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var req coltracepb.ExportTraceServiceRequest
		if err := proto.Unmarshal(data, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		recv.add(&req)
		out, _ := proto.Marshal(&coltracepb.ExportTraceServiceResponse{})
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.Write(out)
	}))
	t.Cleanup(srv.Close)
	recv.URL = srv.URL
	return recv
}

func (o *otlpReceiver) add(req *coltracepb.ExportTraceServiceRequest) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, rs := range req.GetResourceSpans() {
		var service string
		for _, kv := range rs.GetResource().GetAttributes() {
			if kv.GetKey() == "service.name" {
				service = kv.GetValue().GetStringValue()
			}
		}
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				attrs := map[string]string{}
				for _, kv := range s.GetAttributes() {
					attrs[kv.GetKey()] = attrString(kv.GetValue())
				}
				o.spans = append(o.spans, receivedSpan{
					Attrs:        attrs,
					Service:      service,
					Name:         s.GetName(),
					TraceID:      hex.EncodeToString(s.GetTraceId()),
					SpanID:       hex.EncodeToString(s.GetSpanId()),
					ParentSpanID: hex.EncodeToString(s.GetParentSpanId()),
					Kind:         s.GetKind(),
				})
			}
		}
	}
}

// waitFor polls until match accepts one of the received spans, and returns
// it, or fails the test after timeout.
func (o *otlpReceiver) waitFor(t *testing.T, timeout time.Duration, match func(receivedSpan) bool) receivedSpan {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		o.mu.Lock()
		for _, s := range o.spans {
			if match(s) {
				o.mu.Unlock()
				return s
			}
		}
		got := append([]receivedSpan(nil), o.spans...)
		o.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("no matching span received within %v; got %+v", timeout, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestServerCacheSpanIsParentedByTheClientSpan(t *testing.T) {
	recv := newOTLPReceiver(t)
	url, _ := runServe(t, freshGOCACHE(t),
		"OTEL_TRACES_EXPORTER=", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=",
		"OTEL_SERVICE_NAME=", "OTEL_RESOURCE_ATTRIBUTES=",
		"OTEL_EXPORTER_OTLP_ENDPOINT="+recv.URL,
		// Export within the test: the e2e harness kills the server, so the
		// flush on shutdown cannot be relied on here.
		"OTEL_BSP_SCHEDULE_DELAY=100",
		// Cache requests are skipped by default; trace them here.
		"GOBUILDD_SERVER_TRACE_SKIP=none",
	)

	dir := t.TempDir()
	tracedBuild(t, "GOBUILDD_URL="+url, "GOBUILDD_TRACE=1", "TRACEPARENT="+ciTraceparent,
		"GOBUILDD_TRACE_SESSION_DIR="+dir)

	traceID := ciTraceparent[3:35]
	clientGets := map[string]bool{}
	for _, s := range spoolSpans(t, dir) {
		if s.Name == "cache get" && s.TraceID == traceID {
			clientGets[s.SpanID] = true
		}
	}
	if len(clientGets) == 0 {
		t.Fatal("the client recorded no cache get span in the CI trace")
	}

	s := recv.waitFor(t, 15*time.Second, func(s receivedSpan) bool {
		return s.Name == "POST /cache/batch-get" && s.Kind == tracepb.Span_SPAN_KIND_SERVER && clientGets[s.ParentSpanID]
	})
	if s.TraceID != traceID {
		t.Errorf("server span trace %s; want the client's %s", s.TraceID, traceID)
	}
	if s.Service != "gobuildd-server" {
		t.Errorf("server span service.name = %q; want gobuildd-server", s.Service)
	}
}

// TestServerDefaultSkipsCacheSpans checks that, by default, the server
// exports spans for executor requests but none for cache requests.
func TestServerDefaultSkipsCacheSpans(t *testing.T) {
	recv := newOTLPReceiver(t)
	url, _ := runServe(t, freshGOCACHE(t),
		"OTEL_TRACES_EXPORTER=", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=",
		"OTEL_SERVICE_NAME=", "OTEL_RESOURCE_ATTRIBUTES=",
		"OTEL_EXPORTER_OTLP_ENDPOINT="+recv.URL,
		"OTEL_BSP_SCHEDULE_DELAY=100",
		// GOBUILDD_SERVER_TRACE_SKIP is left at its default.
		"GOBUILDD_EXEC=1", "GOBUILDD_EXEC_DEFAULT_GOROOTS=0", "GOBUILDD_EXEC_DIR="+t.TempDir(),
	)

	tracedBuild(t, "GOBUILDD_URL="+url, "GOBUILDD_TRACE=1", "TRACEPARENT="+ciTraceparent,
		"GOBUILDD_TRACE_SESSION_DIR="+t.TempDir())

	// An executor request after the build: once its span arrives, any cache
	// span from the build would have been exported too.
	req, err := http.NewRequest(http.MethodGet, url+"/exec/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("traceparent", ciTraceparent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /exec/status = %d; want 200", resp.StatusCode)
	}

	recv.waitFor(t, 15*time.Second, func(s receivedSpan) bool {
		return s.Service == "gobuildd-server" && s.Name == "GET /exec/status"
	})
	recv.mu.Lock()
	defer recv.mu.Unlock()
	for _, s := range recv.spans {
		if s.Service == "gobuildd-server" && strings.Contains(s.Name, "/cache/") {
			t.Errorf("server exported cache span %q by default; want none", s.Name)
		}
	}
}
