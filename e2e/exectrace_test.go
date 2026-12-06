package e2e_test

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/yanang007/gobuildd/executor/execserver"
	toolusage "github.com/yanang007/gobuildd/executor/rusage"
)

// traceIDOf returns the trace ID of the W3C traceparent tp, failing the
// test if tp does not parse.
func traceIDOf(t *testing.T, tp string) string {
	t.Helper()
	ctx := propagation.TraceContext{}.Extract(context.Background(), propagation.MapCarrier{"traceparent": tp})
	sc := trace.SpanContextFromContext(ctx)
	if !sc.TraceID().IsValid() {
		t.Fatalf("traceparent %q has no valid trace ID", tp)
	}
	return sc.TraceID().String()
}

// TestDispatchedCompileIsOneTrace checks that a dispatched compile is one
// trace from the client into the executor: the client's compile span is the
// parent of the server's POST /exec/execute span, whose children are the
// admission span and the remote compile span. The remote compile span has
// the client span's name and attributes, plus CPU time and peak memory, on
// every OS.
func TestDispatchedCompileIsOneTrace(t *testing.T) {
	recv := newOTLPReceiver(t)
	url, _ := runServe(t, freshGOCACHE(t),
		"OTEL_TRACES_EXPORTER=", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=",
		"OTEL_SERVICE_NAME=", "OTEL_RESOURCE_ATTRIBUTES=",
		"OTEL_EXPORTER_OTLP_ENDPOINT="+recv.URL,
		// Export within the test: the e2e harness kills the server, so the
		// flush on shutdown cannot be relied on here.
		"OTEL_BSP_SCHEDULE_DELAY=100",
		// The default skips cache requests only; executor requests are traced.
		"GOBUILDD_SERVER_TRACE_SKIP=",
		"GOBUILDD_EXEC=1",
		"GOBUILDD_EXEC_DEFAULT_GOROOTS=0",
		"GOBUILDD_EXEC_GOROOTS="+goroot(t),
		"GOBUILDD_EXEC_DIR="+t.TempDir(),
	)

	fixture, err := filepath.Abs(fixtureDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "trace.jsonl")
	traceEnv := []string{"GOBUILDD_TRACE_BASE_DIR=" + t.TempDir(), "GOBUILDD_TRACE_FILE=" + file}
	tp, _ := gobuilddTrace(t, traceEnv, "begin", "-n", "build")
	traceID := traceIDOf(t, tp)

	env := append(dispatchEnv(url, `greet$`),
		"GOBUILDD_TRACE=1", "GOBUILDD_TRACE_SKIP=", "TRACEPARENT="+tp, "TRACESTATE=")
	env = append(env, traceEnv...)
	build := []string{"build", "-trimpath", "-o", filepath.Join(t.TempDir(), "out"), "."}
	if code, stderr := goWith(t, fixture, t.TempDir(), build, env...); code != 0 {
		t.Fatalf("dispatched traced build: exit %d\n%s", code, stderr)
	}
	gobuilddTrace(t, append(traceEnv, "TRACEPARENT="+tp), "end", "--export")

	var tool exportedSpan
	for _, s := range readExported(t, file) {
		if s.Attrs["gobuildd.tool"] == "compile" && strings.HasSuffix(s.Attrs["gobuildd.package"], "greet") {
			tool = s
		}
	}
	if tool.SpanID == "" {
		t.Fatal("the client recorded no compile span for the dispatched package")
	}
	if tool.TraceID != traceID {
		t.Fatalf("client compile span in trace %s; want %s", tool.TraceID, traceID)
	}

	const wait = 15 * time.Second
	// Pick the POST /exec/execute span that has an admission child, not the
	// first one under the client span. An execute that finds an input missing
	// answers missing_inputs before admission (execserver Runner.Run), and the
	// dispatcher then uploads and retries once (dispatch Dispatcher.run), so an
	// earlier request span can exist with no admission child. The dispatcher
	// uploads before its first execute, so this needs an input to go missing
	// in between, but nothing here rules that out. greet is the only
	// dispatched package, so the trace has exactly one admission span.
	adm := recv.waitFor(t, wait, func(s receivedSpan) bool {
		return s.Name == "admission" && s.TraceID == traceID
	})
	req := recv.waitFor(t, wait, func(s receivedSpan) bool {
		return s.Name == "POST /exec/execute" && s.SpanID == adm.ParentSpanID
	})
	if req.ParentSpanID != tool.SpanID {
		t.Errorf("request span parent %s; want the client compile span %s", req.ParentSpanID, tool.SpanID)
	}
	if req.TraceID != traceID || req.Kind != tracepb.Span_SPAN_KIND_SERVER || req.Service != "gobuildd-server" {
		t.Errorf("request span %+v; want a gobuildd-server server span in trace %s", req, traceID)
	}

	if got := adm.Attrs[execserver.ExecResultAttr]; got != execserver.ExecResultAdmitted {
		t.Errorf("admission span %s = %q; want %q", execserver.ExecResultAttr, got, execserver.ExecResultAdmitted)
	}

	run := recv.waitFor(t, wait, func(s receivedSpan) bool {
		return s.Name == tool.Name && s.ParentSpanID == req.SpanID
	})
	if run.TraceID != traceID {
		t.Errorf("remote compile span in trace %s; want %s", run.TraceID, traceID)
	}
	// The full key set: the client tool span's keys, less gobuildd.dispatch,
	// which the client's dispatch interceptor sets on its own span only, plus
	// the executor's resource usage: CPU time and peak memory, on every OS
	// (the same rule as the unit test).
	const clientOnly = "gobuildd.dispatch"
	if tool.Attrs[clientOnly] == "" {
		t.Errorf("client compile span lacks %s; attributes %v", clientOnly, tool.Attrs)
	}
	extras := []string{toolusage.CPUUserAttr, toolusage.CPUSystemAttr, toolusage.MemoryPeakAttr}
	want := map[string]bool{}
	for k := range tool.Attrs {
		want[k] = k != clientOnly
	}
	for _, k := range extras {
		want[k] = true
	}
	maps.DeleteFunc(want, func(_ string, keep bool) bool { return !keep })
	if got, w := slices.Sorted(maps.Keys(run.Attrs)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, w) {
		t.Errorf("remote compile span attribute keys %q; want %q", got, w)
	}
	// Every shared value matches but gobuildd.output: the executor compiles
	// into its own action directory, so its output path is relative to that
	// directory, not the client's. The resource usage keys are only checked
	// for presence below: they measure each host's own process, and the
	// client span has none when the remote run is kept (its rusage
	// interceptor runs after dispatch, so no local process starts).
	for k, v := range tool.Attrs {
		if k == clientOnly || k == "gobuildd.output" || slices.Contains(extras, k) {
			continue
		}
		if run.Attrs[k] != v {
			t.Errorf("remote compile span %s = %q; want the client's %q", k, run.Attrs[k], v)
		}
	}
	if got := run.Attrs["gobuildd.exit_code"]; got != "0" {
		t.Errorf("remote compile span gobuildd.exit_code = %q; want 0", got)
	}
	for _, k := range extras {
		if run.Attrs[k] == "" {
			t.Errorf("remote compile span lacks %s; attributes %v", k, run.Attrs)
		}
	}
	if peak, err := strconv.ParseInt(run.Attrs[toolusage.MemoryPeakAttr], 10, 64); err != nil || peak <= 0 {
		t.Errorf("remote compile span %s = %q; want a positive int", toolusage.MemoryPeakAttr, run.Attrs[toolusage.MemoryPeakAttr])
	}
}
