package reqtrace_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/reqtrace"
)

const (
	testTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	testSpanID  = "00f067aa0ba902b7"
)

type ctxKey struct{}

func ok(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

// testMux registers one route with a method and one without, as the cache
// and executor handlers do.
func testMux() *http.ServeMux {
	mux := http.NewServeMux()
	reqtrace.Handle(mux, "PUT /blob/{digest}", http.HandlerFunc(ok))
	reqtrace.Handle(mux, "/status", http.HandlerFunc(ok))
	return mux
}

// serve starts a span named after the method alone, as otelhttp does,
// copies the request with a new context before it reaches next, as another
// middleware might, and returns the span once ended.
func serve(t *testing.T, next http.Handler, req *http.Request) sdktrace.ReadOnlySpan {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	ctx, span := tp.Tracer("test").Start(req.Context(), req.Method)
	copied := req.WithContext(context.WithValue(ctx, ctxKey{}, "copy"))
	next.ServeHTTP(httptest.NewRecorder(), copied)
	span.End()
	ended := rec.Ended()
	if len(ended) != 1 {
		t.Fatalf("%s %s ended %d spans; want 1", req.Method, req.URL.Path, len(ended))
	}
	return ended[0]
}

func attr(s sdktrace.ReadOnlySpan, key string) (attribute.Value, bool) {
	for _, kv := range s.Attributes() {
		if string(kv.Key) == key {
			return kv.Value, true
		}
	}
	return attribute.Value{}, false
}

func TestHandleNamesTheSpanAfterMethodAndRoute(t *testing.T) {
	for _, tc := range []struct{ method, target, name, route string }{
		{"PUT", "/blob/abc", "PUT /blob/{digest}", "/blob/{digest}"},
		{"GET", "/status", "GET /status", "/status"},
		{"POST", "/status", "POST /status", "/status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := serve(t, testMux(), httptest.NewRequest(tc.method, tc.target, nil))
			if s.Name() != tc.name {
				t.Errorf("name = %q; want %q", s.Name(), tc.name)
			}
			if v, _ := attr(s, reqtrace.RouteAttr); v.AsString() != tc.route {
				t.Errorf("%s = %q; want %q", reqtrace.RouteAttr, v.AsString(), tc.route)
			}
			if v, found := attr(s, reqtrace.NodeTagAttr); found {
				t.Errorf("%s = %q without a node tag header; want none", reqtrace.NodeTagAttr, v.AsString())
			}
		})
	}
}

func TestHandleSetsTheNodeTag(t *testing.T) {
	for _, tc := range []struct{ name, header, want string }{
		{"valid", "ci-runner-1", "ci-runner-1"},
		{"invalid", "bad tag!", wire.NodeTagInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/status", nil)
			req.Header.Set(wire.HeaderNodeTag, tc.header)
			s := serve(t, testMux(), req)
			if v, _ := attr(s, reqtrace.NodeTagAttr); v.AsString() != tc.want {
				t.Errorf("%s = %q; want %q", reqtrace.NodeTagAttr, v.AsString(), tc.want)
			}
		})
	}
}

func TestUnmatchedRequestKeepsItsName(t *testing.T) {
	for _, tc := range []struct{ method, target string }{
		{"GET", "/nope"},
		{"GET", "/blob/abc"}, // the route exists for PUT only
	} {
		s := serve(t, testMux(), httptest.NewRequest(tc.method, tc.target, nil))
		if s.Name() != tc.method {
			t.Errorf("%s %s: name = %q; want %q", tc.method, tc.target, s.Name(), tc.method)
		}
		if v, found := attr(s, reqtrace.RouteAttr); found {
			t.Errorf("%s %s: %s = %q; want none", tc.method, tc.target, reqtrace.RouteAttr, v.AsString())
		}
	}
}

func TestHandleWithoutASpanStillServes(t *testing.T) {
	w := httptest.NewRecorder()
	testMux().ServeHTTP(w, httptest.NewRequest("GET", "/status", nil))
	if w.Code != http.StatusOK {
		t.Errorf("status = %d; want 200", w.Code)
	}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	tid, err := trace.TraceIDFromHex(testTraceID)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := trace.SpanIDFromHex(testSpanID)
	if err != nil {
		t.Fatal(err)
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled})
	return trace.ContextWithSpanContext(context.Background(), sc)
}

func TestTraceID(t *testing.T) {
	if got := reqtrace.TraceID(testContext(t)); got != testTraceID {
		t.Errorf("TraceID = %q; want %q", got, testTraceID)
	}
	if got := reqtrace.TraceID(context.Background()); got != "" {
		t.Errorf("TraceID without a span = %q; want empty", got)
	}
}

func TestLogSuffix(t *testing.T) {
	traced := testContext(t)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		tag  string
		want string
	}{
		{"neither", context.Background(), "", ""},
		{"node tag", context.Background(), "ci-1", " (node_tag=ci-1)"},
		{"trace", traced, "", " (trace_id=" + testTraceID + ")"},
		{"both", traced, "ci-1", " (node_tag=ci-1 trace_id=" + testTraceID + ")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reqtrace.LogSuffix(tc.ctx, tc.tag); got != tc.want {
				t.Errorf("LogSuffix = %q; want %q", got, tc.want)
			}
		})
	}
}
