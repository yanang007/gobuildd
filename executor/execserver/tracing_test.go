package execserver_test

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/executor/remote"
)

const testTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"

// recordingObserver keeps every ActionEvent it is given.
type recordingObserver struct {
	mu     sync.Mutex
	events []execserver.ActionEvent
}

func (o *recordingObserver) Action(_ *http.Request, ev execserver.ActionEvent) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, ev)
}

func (o *recordingObserver) InputBytes(*http.Request, string, int64) {}

// withSpan stands in for the server's request-span middleware: it puts sc
// in each request's context, as the middleware puts the request span there.
func withSpan(sc trace.SpanContext, next http.Handler) http.Handler {
	if !sc.IsValid() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(trace.ContextWithSpanContext(r.Context(), sc)))
	})
}

func testSpanContext(t *testing.T) trace.SpanContext {
	t.Helper()
	tid, err := trace.TraceIDFromHex(testTraceID)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	if err != nil {
		t.Fatal(err)
	}
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled})
}

// executeNoToolchain runs one action the executor has no toolchain for,
// with sc as the request span, and returns the log and observed events.
func executeNoToolchain(t *testing.T, sc trace.SpanContext) (string, []execserver.ActionEvent) {
	t.Helper()
	cas, err := executor.OpenCAS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := execserver.NewBlobs(nil, cas)
	runner := execserver.NewRunner(blobs, execserver.NewToolchains(), execserver.RunnerOptions{Root: t.TempDir()})
	var logs bytes.Buffer
	obs := &recordingObserver{}
	h := execserver.NewHandler(runner, blobs, "",
		execserver.WithLogger(log.New(&logs, "", 0)), execserver.WithObserver(obs))
	srv := httptest.NewServer(withSpan(sc, h))
	t.Cleanup(srv.Close)

	res, err := remote.New(srv.URL, "", nil).Execute(context.Background(), executor.Action{
		Command:   []string{"-o", "out/_pkg_.a", "p.go"},
		Outputs:   []string{"out/_pkg_.a"},
		Toolchain: "compile version go1.99.1",
		Platform:  map[string]string{executor.PropTool: executor.ToolCompile},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusNoToolchain {
		t.Fatalf("status %q; want no_toolchain", res.Status)
	}
	obs.mu.Lock()
	defer obs.mu.Unlock()
	return logs.String(), obs.events
}

func TestExecuteLogAndEventCarryTheTraceID(t *testing.T) {
	logs, events := executeNoToolchain(t, testSpanContext(t))
	if !strings.Contains(logs, "trace_id="+testTraceID) {
		t.Errorf("warning lacks trace_id=%s:\n%s", testTraceID, logs)
	}
	if len(events) != 1 {
		t.Fatalf("observed %d actions; want 1", len(events))
	}
	if events[0].TraceID != testTraceID {
		t.Errorf("ActionEvent.TraceID = %q; want %q", events[0].TraceID, testTraceID)
	}
}

func TestExecuteWithoutTraceHasNoTraceID(t *testing.T) {
	logs, events := executeNoToolchain(t, trace.SpanContext{})
	if strings.Contains(logs, "trace_id=") {
		t.Errorf("warning names a trace without one:\n%s", logs)
	}
	if len(events) != 1 || events[0].TraceID != "" {
		t.Errorf("events = %+v; want one with an empty TraceID", events)
	}
}
