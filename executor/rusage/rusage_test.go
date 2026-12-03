package rusage_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/yanang007/gobuildd/executor/rusage"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// helperEnv makes the test binary exit 0 at once, as a tool to measure.
const helperEnv = "RUSAGE_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestAttributesAreSecondsAndBytes(t *testing.T) {
	got := rusage.Attributes(rusage.Usage{User: 1500 * time.Millisecond, System: 250 * time.Millisecond, PeakMemory: 64 << 20})
	want := []attribute.KeyValue{
		attribute.Float64("gobuildd.cpu.user", 1.5),
		attribute.Float64("gobuildd.cpu.system", 0.25),
		attribute.Int64("gobuildd.memory.peak", 67108864),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Attributes = %v, want %v", got, want)
	}
}

func TestAttributesOmitUnknownPeakMemory(t *testing.T) {
	got := rusage.Attributes(rusage.Usage{User: time.Second})
	want := []attribute.KeyValue{
		attribute.Float64("gobuildd.cpu.user", 1),
		attribute.Float64("gobuildd.cpu.system", 0),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Attributes = %v, want %v", got, want)
	}
}

// recSpan is a recording span that keeps its attributes.
type recSpan struct {
	noop.Span
	attrs map[attribute.Key]attribute.Value
}

func (s *recSpan) IsRecording() bool { return true }

func (s *recSpan) SetAttributes(kv ...attribute.KeyValue) {
	for _, a := range kv {
		s.attrs[a.Key] = a.Value
	}
}

// intercept runs tool through the interceptor and next, under a recording
// span, and returns that span.
func intercept(t *testing.T, tool string, next toolexec.Handler) *recSpan {
	t.Helper()
	s := &recSpan{attrs: map[attribute.Key]attribute.Value{}}
	ctx := trace.ContextWithSpan(context.Background(), s)
	inv := toolexec.NewInvocation(toolexec.Parse([]string{tool}, ""), append(os.Environ(), helperEnv+"=1"), "", nil, io.Discard, io.Discard)
	rusage.Interceptor()(ctx, inv, next)
	return s
}

func TestInterceptorRecordsTheToolsUsage(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := intercept(t, exe, toolexec.Exec)
	for _, k := range []attribute.Key{"gobuildd.cpu.user", "gobuildd.cpu.system"} {
		if v, ok := s.attrs[k]; !ok || v.Type() != attribute.FLOAT64 || v.AsFloat64() < 0 {
			t.Errorf("%s = %v (present %v), want a non-negative double", k, v.Emit(), ok)
		}
	}
	if v := s.attrs["gobuildd.memory.peak"]; v.Type() != attribute.INT64 || v.AsInt64() <= 0 {
		t.Errorf("gobuildd.memory.peak = %v, want a positive int", v.Emit())
	}
}

func TestInterceptorRecordsNothingWhenTheToolDidNotRun(t *testing.T) {
	ranElsewhere := func(context.Context, *toolexec.Invocation) toolexec.Result { return toolexec.Result{} }
	for name, c := range map[string]struct {
		tool string
		next toolexec.Handler
	}{
		"not started":   {filepath.Join(t.TempDir(), "no-such-tool"), toolexec.Exec},
		"ran elsewhere": {"compile", ranElsewhere},
	} {
		if s := intercept(t, c.tool, c.next); len(s.attrs) != 0 {
			t.Errorf("%s: attributes %v, want none", name, s.attrs)
		}
	}
}
