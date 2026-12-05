package tracing_test

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	toolspan "github.com/yanang007/gobuildd/executor/tracing"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// recSpan records what the interceptor does to its span.
type recSpan struct {
	noop.Span
	name   string
	attrs  map[attribute.Key]attribute.Value
	status codes.Code
	desc   string
	ended  bool
}

func (s *recSpan) SetAttributes(kv ...attribute.KeyValue) {
	for _, a := range kv {
		s.attrs[a.Key] = a.Value
	}
}
func (s *recSpan) SetStatus(c codes.Code, d string) { s.status, s.desc = c, d }
func (s *recSpan) End(...trace.SpanEndOption)       { s.ended = true }
func (s *recSpan) IsRecording() bool                { return !s.ended }

// recTracer starts recSpans.
type recTracer struct {
	noop.Tracer
	spans []*recSpan
}

func (t *recTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	cfg := trace.NewSpanStartConfig(opts...)
	s := &recSpan{name: name, attrs: map[attribute.Key]attribute.Value{}}
	s.SetAttributes(cfg.Attributes()...)
	t.spans = append(t.spans, s)
	return trace.ContextWithSpan(ctx, s), s
}

// recProvider hands out one recTracer and records the tracer names asked
// for.
type recProvider struct {
	noop.TracerProvider
	tracer *recTracer
	names  []string
}

func (p *recProvider) Tracer(name string, _ ...trace.TracerOption) trace.Tracer {
	p.names = append(p.names, name)
	return p.tracer
}

var parent = trace.NewSpanContext(trace.SpanContextConfig{
	TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled, Remote: true,
})

var withParent = trace.ContextWithRemoteSpanContext(context.Background(), parent)

// run runs args through the interceptor with a next that returns res, and
// returns the provider, the interceptor's result and the span next saw.
func run(t *testing.T, opts toolspan.Options, ctx context.Context, args []string, res toolexec.Result) (*recProvider, toolexec.Result, trace.Span) {
	t.Helper()
	tp := &recProvider{tracer: &recTracer{}}
	inv := toolexec.NewInvocation(toolexec.Parse(args, "example.com/p"), nil, "", nil, io.Discard, io.Discard)
	var seen trace.Span
	next := func(ctx context.Context, _ *toolexec.Invocation) toolexec.Result {
		seen = trace.SpanFromContext(ctx)
		return res
	}
	got := toolspan.Interceptor(tp, opts)(ctx, inv, next)
	return tp, got, seen
}

var compileArgs = []string{"/go/pkg/tool/compile", "-o", "/w/_pkg_.a", "-buildid", "abcdefghijklmnopqrst/x", "a.go"}

func TestSpanCoversNextAndRecordsTheExitCode(t *testing.T) {
	tp, got, seen := run(t, toolspan.Options{}, withParent, compileArgs, toolexec.Result{ExitCode: 2})
	if got.ExitCode != 2 || len(tp.tracer.spans) != 1 {
		t.Fatalf("result %+v, %d spans; want exit 2 and one span", got, len(tp.tracer.spans))
	}
	if len(tp.names) != 1 || tp.names[0] != "github.com/yanang007/gobuildd/executor/tracing" {
		t.Errorf("tracer names %q, want the package path once", tp.names)
	}
	s := tp.tracer.spans[0]
	if seen != trace.Span(s) {
		t.Errorf("next did not get the tool span in ctx")
	}
	if s.name != "compile example.com/p" || !s.ended {
		t.Errorf("span %q ended=%v", s.name, s.ended)
	}
	want := map[attribute.Key]attribute.Value{
		"gobuildd.tool":      attribute.StringValue("compile"),
		"gobuildd.package":   attribute.StringValue("example.com/p"),
		"gobuildd.action_id": attribute.StringValue("abcdefghijklmnopqrst"),
		"gobuildd.output":    attribute.StringValue("/w/_pkg_.a"),
		"gobuildd.exit_code": attribute.IntValue(2),
	}
	if len(s.attrs) != len(want) {
		t.Errorf("attributes %v, want exactly %v", s.attrs, want)
	}
	for k, v := range want {
		if s.attrs[k] != v {
			t.Errorf("%s = %v, want %v", k, s.attrs[k].Emit(), v.Emit())
		}
	}
	if s.status != codes.Error || s.desc != "exit status 2" {
		t.Errorf("status %v %q, want error \"exit status 2\"", s.status, s.desc)
	}
}

func TestSuccessfulToolHasExitCodeZeroAndUnsetStatus(t *testing.T) {
	tp, _, _ := run(t, toolspan.Options{}, withParent, compileArgs, toolexec.Result{})
	s := tp.tracer.spans[0]
	if v, ok := s.attrs[toolspan.ExitCodeAttr]; !ok || v != attribute.IntValue(0) {
		t.Errorf("exit code %v (present %v), want 0", v.Emit(), ok)
	}
	if s.status != codes.Unset || s.desc != "" {
		t.Errorf("status %v %q, want unset", s.status, s.desc)
	}
}

func TestNoExitCodeWhenTheToolDidNotExitByItself(t *testing.T) {
	signal := "signal: " + os.Kill.String() + " (compile [example.com/p])"
	for name, c := range map[string]struct {
		res  toolexec.Result
		desc string
	}{
		"not started": {toolexec.Result{ExitCode: 127, Err: errors.New("exec: not found")}, "exec: not found"},
		"signal":      {toolexec.Result{ExitCode: 137, Signal: os.Kill}, signal},
		"signal+err":  {toolexec.Result{ExitCode: 137, Signal: os.Kill, Err: errors.New("tool stopped: context canceled")}, signal + "\ntool stopped: context canceled"},
		"stopped":     {toolexec.Result{ExitCode: 1, Err: errors.New("tool stopped: context canceled")}, "tool stopped: context canceled"},
	} {
		tp, got, _ := run(t, toolspan.Options{}, withParent, compileArgs, c.res)
		s := tp.tracer.spans[0]
		if v, ok := s.attrs[toolspan.ExitCodeAttr]; ok {
			t.Errorf("%s: exit code %v, want none", name, v.Emit())
		}
		if s.status != codes.Error || s.desc != c.desc || !s.ended {
			t.Errorf("%s: status %v %q ended=%v, want error %q", name, s.status, s.desc, s.ended, c.desc)
		}
		if got.ExitCode != c.res.ExitCode || got.Err != c.res.Err || got.Signal != c.res.Signal {
			t.Errorf("%s: result %+v, want the tool's %+v", name, got, c.res)
		}
	}
}

func TestNoSpanForProbeSkipOrMissingParent(t *testing.T) {
	cases := map[string]struct {
		ctx  context.Context
		args []string
		opts toolspan.Options
	}{
		"version probe": {withParent, []string{"compile", "-V=full"}, toolspan.Options{}},
		"skipped":       {withParent, compileArgs, toolspan.Options{Skip: func(ev toolexec.Event) bool { return toolspan.SkipKey(ev) == "tool.compile" }}},
		"no parent":     {context.Background(), compileArgs, toolspan.Options{}},
	}
	for name, c := range cases {
		tp, res, _ := run(t, c.opts, c.ctx, c.args, toolexec.Result{ExitCode: 3})
		if len(tp.tracer.spans) != 0 || res.ExitCode != 3 {
			t.Errorf("%s: %d spans, result %+v; want none and the tool's result", name, len(tp.tracer.spans), res)
		}
	}
}

func TestSpanNameAndSkipKey(t *testing.T) {
	cover := toolexec.Parse([]string{"cover"}, "example.com/p")
	link := toolexec.Parse([]string{"link"}, "")
	if toolspan.SpanName(cover) != "cover example.com/p" || toolspan.SkipKey(cover) != "tool.other" {
		t.Errorf("cover: %q %q", toolspan.SpanName(cover), toolspan.SkipKey(cover))
	}
	if toolspan.SpanName(link) != "link" || toolspan.SkipKey(link) != "tool.link" {
		t.Errorf("link: %q %q", toolspan.SpanName(link), toolspan.SkipKey(link))
	}
}
