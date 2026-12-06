package wire_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/wire"
)

// roundTrip sends one GET with ctx through rt and returns the headers the
// server saw and the caller's request.
func roundTrip(t *testing.T, ctx context.Context, rt http.RoundTripper) (http.Header, *http.Request) {
	t.Helper()
	got := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Clone()
	}))
	defer srv.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: rt}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return <-got, req
}

func testSpanContext(t *testing.T) trace.SpanContext {
	t.Helper()
	ts, err := trace.ParseTraceState("vendor=v1")
	if err != nil {
		t.Fatal(err)
	}
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{0x0a, 0x0b, 15: 0x01},
		SpanID:     trace.SpanID{0x0c, 7: 0x02},
		TraceFlags: trace.FlagsSampled,
		TraceState: ts,
	})
}

func TestTraceContextTransportSendsTheSpanContext(t *testing.T) {
	sc := testSpanContext(t)
	ctx := trace.ContextWithSpanContext(context.Background(), sc)
	h, req := roundTrip(t, ctx, wire.TraceContextTransport(wire.NodeTagTransport("ci", nil)))
	want := "00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-01"
	if got := h.Get("traceparent"); got != want {
		t.Errorf("traceparent = %q, want %q", got, want)
	}
	if got := h.Get("tracestate"); got != "vendor=v1" {
		t.Errorf("tracestate = %q, want %q", got, "vendor=v1")
	}
	if got := h.Get(wire.HeaderNodeTag); got != "ci" {
		t.Errorf("node tag = %q: the base transport was not used", got)
	}
	if req.Header.Get("traceparent") != "" {
		t.Error("the caller's request was modified")
	}
}

func TestTraceContextTransportSendsNothingWithoutASpan(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"no span":      context.Background(),
		"invalid span": trace.ContextWithSpanContext(context.Background(), trace.SpanContext{}),
	} {
		h, _ := roundTrip(t, ctx, wire.TraceContextTransport(nil))
		for _, k := range []string{"traceparent", "tracestate"} {
			if v, ok := h[http.CanonicalHeaderKey(k)]; ok {
				t.Errorf("%s: %s sent as %q", name, k, v)
			}
		}
	}
}

func TestTraceContextOfReadsTheSentContext(t *testing.T) {
	sc := testSpanContext(t)
	got := make(chan trace.SpanContext, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- wire.TraceContextOf(r)
	}))
	defer srv.Close()
	ctx := trace.ContextWithSpanContext(context.Background(), sc)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := (&http.Client{Transport: wire.TraceContextTransport(nil)}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	r := <-got
	if !r.IsRemote() || r.TraceID() != sc.TraceID() || r.SpanID() != sc.SpanID() || r.TraceState().String() != "vendor=v1" {
		t.Fatalf("server read %v, want remote %v", r, sc)
	}
	if bare := wire.TraceContextOf(httptest.NewRequest(http.MethodGet, "/", nil)); bare.IsValid() {
		t.Fatalf("request without headers read as %v", bare)
	}
}
