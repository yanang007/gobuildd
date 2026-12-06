package server

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/wire"
)

// captureLog sends the standard logger to a buffer for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	out, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	return &buf
}

func TestLogfNamesNodeTagAndTrace(t *testing.T) {
	tid, _ := trace.TraceIDFromHex(testTraceID)
	sid, _ := trace.SpanIDFromHex(testParentID)
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled})
	for _, tc := range []struct {
		name, tag string
		traced    bool
		want      string
	}{
		{name: "neither", want: "gobuildd-server: boom\n"},
		{name: "node tag", tag: "ci-1", want: "gobuildd-server: boom (node_tag=ci-1)\n"},
		{name: "trace", traced: true, want: "gobuildd-server: boom (trace_id=" + testTraceID + ")\n"},
		{name: "both", tag: "ci-1", traced: true, want: "gobuildd-server: boom (node_tag=ci-1 trace_id=" + testTraceID + ")\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLog(t)
			r := httptest.NewRequest("POST", "/cache/batch-get", nil)
			if tc.tag != "" {
				r.Header.Set(wire.HeaderNodeTag, tc.tag)
			}
			if tc.traced {
				r = r.WithContext(trace.ContextWithSpanContext(r.Context(), sc))
			}
			logf(r, "%s", "boom")
			if got := buf.String(); got != tc.want {
				t.Errorf("logged %q; want %q", got, tc.want)
			}
			if strings.Count(buf.String(), "\n") != 1 {
				t.Errorf("want one line, got %q", buf.String())
			}
		})
	}
}

// A cache request's log line names the incoming trace whether the request
// gets a server span (none) or is skipped, as it is by default.
func TestLogfThroughInstrumentNamesTheTrace(t *testing.T) {
	for _, tc := range []struct {
		name string
		skip TraceSkip
	}{
		{"skipped by default", traceDefault(t)},
		{"traced", traceNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLog(t)
			h := testMux(func(w http.ResponseWriter, r *http.Request) {
				logf(r, "%s", "boom")
			})
			serve(tc.skip, h, tracedRequest("POST", "/cache/batch-get"))
			want := "gobuildd-server: boom (node_tag=" + testNodeTag + " trace_id=" + testTraceID + ")\n"
			if got := buf.String(); got != want {
				t.Errorf("logged %q; want %q", got, want)
			}
		})
	}
}
