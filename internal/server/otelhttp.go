package server

import (
	"fmt"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/wire"
)

// instrument wraps next so each request skip does not match gets an
// otelhttp server span from tp, parented by the trace context the request
// carries in traceparent and tracestate (a root span when it carries none).
// The span is in the handler's request context, so handlers can parent
// their own spans on it. otelhttp names it after the method alone and sets
// the standard HTTP attributes; a route registered with reqtrace.Handle
// renames it "{METHOD} {route}" and adds http.route and gobuildd.node_tag.
// otelhttp marks the span an error for a 5xx response; a handler panic,
// http.ErrAbortHandler included, also marks it an error, since the client
// saw a broken response, and is re-raised.
//
// A request skip matches gets no span, but its context still carries the
// remote span context of its traceparent, so log lines name the trace and
// any later child span joins it. Cache spans stay at request level; there
// are no per-item child spans.
func instrument(tp trace.TracerProvider, skip func(*http.Request) bool, next http.Handler) http.Handler {
	traced := otelhttp.NewHandler(recoverSpan(next), tracerScope,
		otelhttp.WithTracerProvider(tp),
		otelhttp.WithPropagators(wire.TraceContext),
		otelhttp.WithMeterProvider(noop.NewMeterProvider()),
		otelhttp.WithFilter(func(r *http.Request) bool { return !skip(r) }),
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A mux outside, such as the one StartMetrics adds for /healthz and
		// /metrics, has set r.Pattern to its coarse "/". otelhttp renames its
		// span after its own request's Pattern once the handler returns, so
		// it gets a copy without one, and the name reqtrace.Handle set stands.
		r = r.WithContext(r.Context())
		r.Pattern = ""
		if skip(r) {
			r = r.WithContext(wire.TraceContext.Extract(r.Context(), propagation.HeaderCarrier(r.Header)))
		}
		traced.ServeHTTP(w, r)
	})
}

// recoverSpan wraps next so a panic marks the span in the request context
// an error before it is re-raised with the same value.
//
// next gets a shallow copy of the request. A ServeMux sets the Pattern of
// the request it is given, and otelhttp renames its span after its own
// request's Pattern once the handler returns; with the copy, the coarse
// "/exec/" or "/" of the mux below never reaches otelhttp, and the name
// reqtrace.Handle set stands. instrument clears the Pattern a mux above
// set for the same reason.
func recoverSpan(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				trace.SpanFromContext(r.Context()).SetStatus(codes.Error, fmt.Sprint(v))
				panic(v)
			}
		}()
		next.ServeHTTP(w, r.WithContext(r.Context()))
	})
}
