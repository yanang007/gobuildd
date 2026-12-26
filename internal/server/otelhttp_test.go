package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	legacydisk "github.com/yanang007/gobuildd/internal/legacycache/disk"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/reqtrace"
)

const (
	testTraceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	testTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	testParentID    = "00f067aa0ba902b7"
	testTracestate  = "vendor=value"
	testNodeTag     = "ci-runner-1"
)

// traceNone traces every request, as GOBUILDD_SERVER_TRACE_SKIP=none does.
var traceNone TraceSkip

// traceDefault is the default GOBUILDD_SERVER_TRACE_SKIP.
func traceDefault(t *testing.T) TraceSkip {
	t.Helper()
	var s TraceSkip
	if err := s.UnmarshalText([]byte("cache")); err != nil {
		t.Fatal(err)
	}
	return s
}

type copyKey struct{}

// copyRequest copies each request with a new context before next, as the
// metrics middleware does (metrics.go, collectors.instrument).
func copyRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), copyKey{}, true)))
	})
}

// realHandler is the handler Main builds with the executor on: the real
// executor handler under /exec/ and the real cache handler under /.
func realHandler(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	cache, err := disk.New(filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	cas, err := executor.OpenCASLimit(filepath.Join(dir, "cas"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	actions := filepath.Join(dir, "actions")
	if err := os.MkdirAll(actions, 0o777); err != nil {
		t.Fatal(err)
	}
	capacity := execserver.Resources{"cpu": 1}
	blobs, err := execserver.NewBlobs(&legacydisk.Cache{Backend: cache}, cas)
	if err != nil {
		t.Fatal(err)
	}
	runner := execserver.NewRunner(blobs, execserver.NewToolchains(), execserver.RunnerOptions{
		Root: actions, MaxOutputInline: 1 << 20,
		Admission: execserver.NewAdmission(capacity), Demand: execserver.NewDemand(nil, capacity),
	})
	top := http.NewServeMux()
	top.Handle("/exec/", execserver.NewHandler(runner, blobs, ""))
	top.Handle("/", New(chain.New(cache)))
	return top
}

// testMux registers h with reqtrace.Handle on the cache routes and the
// execute route, nested under /exec/ and / as in Main.
func testMux(h http.HandlerFunc) http.Handler {
	cache := http.NewServeMux()
	reqtrace.Handle(cache, wire.RouteGet, h)
	reqtrace.Handle(cache, wire.RoutePut, h)
	exec := http.NewServeMux()
	reqtrace.Handle(exec, executor.RouteExecute, h)
	top := http.NewServeMux()
	top.Handle("/exec/", exec)
	top.Handle("/", cache)
	return top
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

// tracedRequest is a request carrying the client's trace context and node
// tag.
func tracedRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("traceparent", testTraceparent)
	req.Header.Set("tracestate", testTracestate)
	req.Header.Set(wire.HeaderNodeTag, testNodeTag)
	return req
}

// serve sends req through the request copy and instrument over next, and
// returns the response and the spans ended.
func serve(skip TraceSkip, next http.Handler, req *http.Request) (*httptest.ResponseRecorder, []sdktrace.ReadOnlySpan) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	w := httptest.NewRecorder()
	copyRequest(instrument(tp, skip.Skip(), next)).ServeHTTP(w, req)
	return w, rec.Ended()
}

// serveOne is serve for a request that must end exactly one span.
func serveOne(t *testing.T, skip TraceSkip, next http.Handler, req *http.Request) sdktrace.ReadOnlySpan {
	t.Helper()
	_, ended := serve(skip, next, req)
	if len(ended) != 1 {
		t.Fatalf("%s %s ended %d spans; want 1", req.Method, req.URL.Path, len(ended))
	}
	return ended[0]
}

func spanAttr(s sdktrace.ReadOnlySpan, key string) (attribute.Value, bool) {
	for _, kv := range s.Attributes() {
		if string(kv.Key) == key {
			return kv.Value, true
		}
	}
	return attribute.Value{}, false
}

func TestRequestSpansOfTheRealHandlers(t *testing.T) {
	h := realHandler(t)
	for _, tc := range []struct{ method, target, route string }{
		{"POST", "/cache/batch-get", "/cache/batch-get"},
		{"PUT", "/cache/batch", "/cache/batch"},
		{"POST", "/exec/missing", "/exec/missing"},
		{"PUT", "/exec/blob/abc", "/exec/blob/{digest}"},
		{"GET", "/exec/blob/abc", "/exec/blob/{digest}"},
		{"POST", "/exec/execute", "/exec/execute"},
		{"GET", "/exec/status", "/exec/status"},
	} {
		name := tc.method + " " + tc.route
		t.Run(name, func(t *testing.T) {
			s := serveOne(t, traceNone, h, tracedRequest(tc.method, tc.target))
			if s.Name() != name {
				t.Errorf("name = %q; want %q", s.Name(), name)
			}
			if s.SpanKind() != trace.SpanKindServer {
				t.Errorf("kind = %v; want server", s.SpanKind())
			}
			if v, _ := spanAttr(s, reqtrace.RouteAttr); v.AsString() != tc.route {
				t.Errorf("%s = %q; want %q", reqtrace.RouteAttr, v.AsString(), tc.route)
			}
			if v, _ := spanAttr(s, reqtrace.NodeTagAttr); v.AsString() != testNodeTag {
				t.Errorf("%s = %q; want %q", reqtrace.NodeTagAttr, v.AsString(), testNodeTag)
			}
			if got := s.SpanContext().TraceID().String(); got != testTraceID {
				t.Errorf("trace ID = %s; want the client's %s", got, testTraceID)
			}
			if p := s.Parent(); p.SpanID().String() != testParentID || !p.IsRemote() {
				t.Errorf("parent = %s (remote %v); want remote %s", p.SpanID(), p.IsRemote(), testParentID)
			}
		})
	}
}

func TestRequestSpanCarriesTheTracestate(t *testing.T) {
	s := serveOne(t, traceNone, realHandler(t), tracedRequest("GET", "/exec/status"))
	if got := s.SpanContext().TraceState().String(); got != testTracestate {
		t.Errorf("tracestate = %q; want %q", got, testTracestate)
	}
}

func TestRequestSpanWithoutTraceparentIsARoot(t *testing.T) {
	s := serveOne(t, traceNone, realHandler(t), httptest.NewRequest("GET", "/exec/status", nil))
	if s.Parent().IsValid() {
		t.Errorf("parent = %s; want a root span", s.Parent().SpanID())
	}
	if _, ok := spanAttr(s, reqtrace.NodeTagAttr); ok {
		t.Errorf("%s set without a node tag header", reqtrace.NodeTagAttr)
	}
}

func TestUnmatchedRequestIsNamedByMethod(t *testing.T) {
	s := serveOne(t, traceNone, realHandler(t), tracedRequest("GET", "/nope"))
	if s.Name() != "GET" {
		t.Errorf("name = %q; want %q", s.Name(), "GET")
	}
	if v, ok := spanAttr(s, reqtrace.RouteAttr); ok {
		t.Errorf("%s = %q; want none", reqtrace.RouteAttr, v.AsString())
	}
	if v, _ := spanAttr(s, "http.response.status_code"); v.AsInt64() != http.StatusNotFound {
		t.Errorf("http.response.status_code = %d; want 404", v.AsInt64())
	}
}

func TestDefaultSkipsCacheButTracesExec(t *testing.T) {
	h := realHandler(t)
	if _, ended := serve(traceDefault(t), h, tracedRequest("POST", "/cache/batch-get")); len(ended) != 0 {
		t.Errorf("cache request ended %d spans; want none", len(ended))
	}
	s := serveOne(t, traceDefault(t), h, tracedRequest("GET", "/exec/status"))
	if s.Name() != "GET /exec/status" {
		t.Errorf("exec span name = %q; want %q", s.Name(), "GET /exec/status")
	}
}

func TestSkippedRequestKeepsTheIncomingTrace(t *testing.T) {
	var traceID string
	var recording bool
	h := testMux(func(w http.ResponseWriter, r *http.Request) {
		traceID = reqtrace.TraceID(r.Context())
		recording = trace.SpanFromContext(r.Context()).IsRecording()
	})
	if _, ended := serve(traceDefault(t), h, tracedRequest("POST", "/cache/batch-get")); len(ended) != 0 {
		t.Errorf("skipped request ended %d spans; want none", len(ended))
	}
	if traceID != testTraceID {
		t.Errorf("TraceID in a skipped request = %q; want %q", traceID, testTraceID)
	}
	if recording {
		t.Error("skipped request has a recording span")
	}
}

func TestBatchGetFlushesThroughTheWrapper(t *testing.T) {
	var flushErr error
	h := testMux(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("item"))
		flushErr = http.NewResponseController(w).Flush()
	})
	w, ended := serve(traceNone, h, tracedRequest("POST", "/cache/batch-get"))
	if flushErr != nil {
		t.Errorf("Flush = %v; want nil", flushErr)
	}
	if !w.Flushed {
		t.Error("response was not flushed")
	}
	if len(ended) != 1 || ended[0].Name() != "POST /cache/batch-get" {
		t.Errorf("ended %d spans; want one named %q", len(ended), "POST /cache/batch-get")
	}
}

func TestRequestSpanStatus(t *testing.T) {
	for _, tc := range []struct {
		code int
		want codes.Code
	}{
		{http.StatusOK, codes.Unset},
		{http.StatusBadRequest, codes.Unset}, // a client error is not the server's
		{http.StatusInternalServerError, codes.Error},
	} {
		s := serveOne(t, traceNone, testMux(status(tc.code)), tracedRequest("POST", "/exec/execute"))
		if v, _ := spanAttr(s, "http.response.status_code"); v.AsInt64() != int64(tc.code) {
			t.Errorf("%d: http.response.status_code = %d", tc.code, v.AsInt64())
		}
		if s.Status().Code != tc.want {
			t.Errorf("%d: span status = %v; want %v", tc.code, s.Status().Code, tc.want)
		}
	}
}

func TestRequestSpanIsInTheHandlerContext(t *testing.T) {
	var seen trace.SpanContext
	h := testMux(func(w http.ResponseWriter, r *http.Request) {
		seen = trace.SpanContextFromContext(r.Context())
	})
	s := serveOne(t, traceNone, h, tracedRequest("POST", "/exec/execute"))
	if !seen.Equal(s.SpanContext()) {
		t.Errorf("handler saw span %s; want the request span %s", seen.SpanID(), s.SpanContext().SpanID())
	}
}

func TestPanicMarksTheSpanAnErrorAndRepanics(t *testing.T) {
	for _, want := range []any{"boom", http.ErrAbortHandler} {
		rec := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
		h := testMux(func(http.ResponseWriter, *http.Request) { panic(want) })
		func() {
			defer func() {
				if v := recover(); v != want {
					t.Errorf("recovered %v; want %v re-panicked", v, want)
				}
			}()
			instrument(tp, traceNone.Skip(), h).ServeHTTP(httptest.NewRecorder(), tracedRequest("POST", "/cache/batch-get"))
		}()
		ended := rec.Ended()
		if len(ended) != 1 {
			t.Fatalf("%v: ended %d spans; want 1", want, len(ended))
		}
		if ended[0].Name() != "POST /cache/batch-get" || ended[0].Status().Code != codes.Error {
			t.Errorf("%v: span %q status %v; want %q with an error status", want, ended[0].Name(), ended[0].Status().Code, "POST /cache/batch-get")
		}
	}
}
