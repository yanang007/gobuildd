// Package reqtrace is what gobuildd's HTTP handlers share about the server
// span of a request: naming it after the route that serves it, and naming
// the request's trace in log lines. It uses only the OpenTelemetry API.
//
// The span itself is started by the server's request middleware (otelhttp),
// which names it after the request method alone. A route registered with
// Handle renames the span in the request context "{METHOD} {route}", such
// as "PUT /exec/blob/{digest}", and sets RouteAttr and, when the request
// carries one, NodeTagAttr. A request no route matched keeps the
// method-only name. The span travels in the request context, so this
// survives any request copy between the middleware and the mux.
package reqtrace

import (
	"context"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/wire"
)

// RouteAttr is the span attribute naming the path of the matched route,
// such as "/exec/blob/{digest}".
const RouteAttr = "http.route"

// NodeTagAttr is the span attribute carrying the client's node tag.
const NodeTagAttr = "gobuildd.node_tag"

// Handle registers h on mux for pattern, a net/http ServeMux pattern such as
// "PUT /exec/blob/{digest}". Each request it serves renames the span in the
// request context "{METHOD} {route}", where route is pattern without its
// method, and sets RouteAttr to route and NodeTagAttr to the request's node
// tag when it has one.
func Handle(mux *http.ServeMux, pattern string, h http.Handler) {
	route := routeOf(pattern)
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		span := trace.SpanFromContext(r.Context())
		span.SetName(r.Method + " " + route)
		attrs := []attribute.KeyValue{attribute.String(RouteAttr, route)}
		if tag := wire.NodeTagOf(r); tag != "" {
			attrs = append(attrs, attribute.String(NodeTagAttr, tag))
		}
		span.SetAttributes(attrs...)
		h.ServeHTTP(w, r)
	}))
}

// routeOf returns the path part of a ServeMux pattern: "PUT
// /exec/blob/{digest}" gives "/exec/blob/{digest}".
func routeOf(pattern string) string {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		return path
	}
	return pattern
}

// TraceID returns the trace ID of the span in ctx in hex, or "" when there
// is none.
func TraceID(ctx context.Context) string {
	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		return sc.TraceID().String()
	}
	return ""
}

// LogSuffix is what a log line about a request ends with: the client's node
// tag and the trace of the request span in ctx, each when present, as
// " (node_tag=x trace_id=y)", or "" when neither is.
func LogSuffix(ctx context.Context, nodeTag string) string {
	var fields []string
	if nodeTag != "" {
		fields = append(fields, "node_tag="+nodeTag)
	}
	if id := TraceID(ctx); id != "" {
		fields = append(fields, "trace_id="+id)
	}
	if len(fields) == 0 {
		return ""
	}
	return " (" + strings.Join(fields, " ") + ")"
}
