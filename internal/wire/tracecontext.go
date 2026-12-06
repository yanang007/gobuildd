package wire

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// TraceContext is the W3C Trace Context propagator (traceparent and
// tracestate headers) used on both ends of every gobuildd request. It is
// used directly, not through the global propagator, so what goes on the
// wire does not depend on global state.
var TraceContext = propagation.TraceContext{}

// TraceContextTransport returns a RoundTripper that sends the span context
// of each request's context as traceparent and tracestate via base (nil
// means http.DefaultTransport). A request whose context carries no valid
// span context is sent unchanged, so no trace header goes out when tracing
// is off.
func TraceContextTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &traceContextTransport{base: base}
}

type traceContextTransport struct {
	base http.RoundTripper
}

func (t *traceContextTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return t.base.RoundTrip(req)
	}
	// RoundTrippers must not modify the caller's request.
	req = req.Clone(ctx)
	TraceContext.Inject(ctx, propagation.HeaderCarrier(req.Header))
	return t.base.RoundTrip(req)
}

// TraceContextOf returns the remote span context r carries in traceparent
// and tracestate, or an invalid one when it carries none or a malformed one.
func TraceContextOf(r *http.Request) trace.SpanContext {
	ctx := TraceContext.Extract(context.Background(), propagation.HeaderCarrier(r.Header))
	return trace.SpanContextFromContext(ctx)
}
