package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
	toolspan "github.com/yanang007/gobuildd/executor/tracing"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// idSpan is a span with a span context of its own, so the transport sends
// it as traceparent.
type idSpan struct {
	noop.Span
	sc trace.SpanContext
}

func (s *idSpan) SpanContext() trace.SpanContext { return s.sc }
func (s *idSpan) IsRecording() bool              { return true }

// idTracer starts idSpans, children of the span context in ctx.
type idTracer struct {
	noop.Tracer
	spans []*idSpan
}

func (t *idTracer) Start(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
	p := trace.SpanContextFromContext(ctx)
	s := &idSpan{sc: trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    p.TraceID(),
		SpanID:     trace.SpanID{0x5a, 7: byte(len(t.spans) + 1)},
		TraceFlags: p.TraceFlags(),
		TraceState: p.TraceState(),
	})}
	t.spans = append(t.spans, s)
	return trace.ContextWithSpan(ctx, s), s
}

// idProvider hands out one idTracer.
type idProvider struct {
	noop.TracerProvider
	tracer idTracer
}

func (p *idProvider) Tracer(string, ...trace.TracerOption) trace.Tracer { return &p.tracer }

var archive = []byte("archive")

// traceExecutor is an executor server that wants every blob, compiles
// every action into archive and records each request's route and headers.
type traceExecutor struct {
	mu   sync.Mutex
	reqs []execRequest
}

type execRequest struct {
	route  string
	header http.Header
}

func (e *traceExecutor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.reqs = append(e.reqs, execRequest{r.Method + " " + r.URL.Path, r.Header.Clone()})
	e.mu.Unlock()
	blob := strings.HasPrefix(r.URL.Path, "/exec/blob/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/exec/missing":
		var req executor.MissingRequest
		json.NewDecoder(r.Body).Decode(&req)
		json.NewEncoder(w).Encode(executor.MissingResponse{Missing: req.Digests})
	case r.Method == http.MethodPut && blob:
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPost && r.URL.Path == "/exec/execute":
		json.NewEncoder(w).Encode(executor.ExecuteResponse{Outputs: []executor.WireOutput{{WireFile: executor.WireFile{
			Path:   "out/_pkg_.a",
			Digest: executor.EncodeDigest(executor.ComputeDigest(archive)),
			Size:   int64(len(archive)),
		}}}})
	case r.Method == http.MethodGet && blob:
		w.Write(archive)
	default:
		http.NotFound(w, r)
	}
}

func (e *traceExecutor) requests() []execRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]execRequest(nil), e.reqs...)
}

// toolParent is the TRACEPARENT span of the tool runs.
func toolParent(t *testing.T) trace.SpanContext {
	t.Helper()
	ts, err := trace.ParseTraceState("vendor=v1")
	if err != nil {
		t.Fatal(err)
	}
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{0x0a, 15: 0x01}, SpanID: trace.SpanID{0x0b, 7: 0x02},
		TraceFlags: trace.FlagsSampled, TraceState: ts, Remote: true,
	})
}

// dispatchCompile runs a selected compile through the dispatch interceptor
// against a traceExecutor over the real executor client and trace context
// transport. With tp set, the executor/tracing interceptor runs first, as in
// gobuildd toolexec's chain, under toolParent; without, ctx has no span, as
// with tracing off. It fails the test unless the remote run is kept.
func dispatchCompile(t *testing.T, tp trace.TracerProvider) []execRequest {
	t.Helper()
	args, _, _ := layout(t)
	e := &traceExecutor{}
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	hc := &http.Client{Transport: wire.TraceContextTransport(nil)}
	d := New(Options{
		Executor: remote.New(srv.URL, "", hc),
		Select:   all,
		Report: func(o Outcome) {
			if !o.Handled {
				t.Errorf("outcome %+v, want the remote run kept", o)
			}
		},
	})
	d.version = func(string, []string) (string, error) { return "compile version go1.25.12", nil }

	disp := d.Interceptor()
	next := func(context.Context, *toolexec.Invocation) toolexec.Result {
		t.Error("the compile ran locally")
		return toolexec.Result{ExitCode: 9}
	}
	handler := func(ctx context.Context, inv *toolexec.Invocation) toolexec.Result {
		return disp(ctx, inv, next)
	}
	var stdout, stderr bytes.Buffer
	inv := toolexec.NewInvocation(toolexec.Parse(append([]string{"compile"}, args...), "example.com/p"), platformEnv, "", nil, &stdout, &stderr)
	ctx := context.Background()
	var res toolexec.Result
	if tp != nil {
		ctx = trace.ContextWithRemoteSpanContext(ctx, toolParent(t))
		res = toolspan.Interceptor(tp, toolspan.Options{})(ctx, inv, handler)
	} else {
		res = handler(ctx, inv)
	}
	if res.ExitCode != 0 || res.Err != nil {
		t.Fatalf("result %+v, want exit 0", res)
	}

	reqs := e.requests()
	seen := map[string]bool{}
	for _, r := range reqs {
		method, path, _ := strings.Cut(r.route, " ")
		if strings.HasPrefix(path, "/exec/blob/") {
			path = "/exec/blob/"
		}
		seen[method+" "+path] = true
	}
	for _, want := range []string{"POST /exec/missing", "PUT /exec/blob/", "POST /exec/execute", "GET /exec/blob/"} {
		if !seen[want] {
			t.Errorf("no %s request; got %v", want, seen)
		}
	}
	return reqs
}

func TestExecutorRequestsCarryTheToolSpan(t *testing.T) {
	tp := &idProvider{}
	reqs := dispatchCompile(t, tp)
	if len(tp.tracer.spans) != 1 {
		t.Fatalf("started %d spans, want one tool span", len(tp.tracer.spans))
	}
	tool := tp.tracer.spans[0].sc
	if tool.TraceID() != toolParent(t).TraceID() {
		t.Fatalf("tool span %v is not in the TRACEPARENT trace", tool)
	}
	want := "00-" + tool.TraceID().String() + "-" + tool.SpanID().String() + "-01"
	for _, r := range reqs {
		if got := r.header.Get("traceparent"); got != want {
			t.Errorf("%s: traceparent = %q, want the tool span %q", r.route, got, want)
		}
		if got := r.header.Get("tracestate"); got != "vendor=v1" {
			t.Errorf("%s: tracestate = %q, want %q", r.route, got, "vendor=v1")
		}
	}
}

func TestExecutorRequestsCarryNoTraceContextWithTracingOff(t *testing.T) {
	for _, r := range dispatchCompile(t, nil) {
		for _, k := range []string{"traceparent", "tracestate"} {
			if v, ok := r.header[http.CanonicalHeaderKey(k)]; ok {
				t.Errorf("%s: %s sent as %q with tracing off", r.route, k, v)
			}
		}
	}
}
