package e2e_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/cache/remote"
	"github.com/yanang007/gobuildd/internal/server"
)

// A second cache receives the context forwarded by the first cache's handler,
// so the observed headers exercise both injection and extraction.
func cacheTraceReceiver(t *testing.T) (string, <-chan http.Header) {
	t.Helper()
	cacheHandler := func(rest ...backend.Backend) http.Handler {
		local, err := disk.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return server.New(chain.New(local, rest...))
	}
	headers := make(chan http.Header, 8)
	last := cacheHandler()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers <- r.Header.Clone()
		last.ServeHTTP(w, r)
	}))
	t.Cleanup(receiver.Close)
	first := httptest.NewServer(cacheHandler(remote.New(receiver.URL, receiver.Client())))
	t.Cleanup(first.Close)
	return first.URL, headers
}

func cacheTraceProg(t *testing.T, url, requests string, env ...string) ([]exportedSpan, stats) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(gobuilddBin, "prog")
	cmd.Env = append(os.Environ(), "GOBUILDD_URL="+url, "GOBUILDD_DIR="+t.TempDir(), "GOBUILDD_SHARE=",
		"GOBUILDD_SKIP_COMMANDS=none", "GOBUILDD_QUIET=", "GOBUILDD_TRACE=1", "TRACEPARENT="+ciTraceparent,
		"GOBUILDD_SKIP_KINDS=none", "GOBUILDD_UPLOAD_BATCH_DELAY=1h",
		"TRACESTATE=vendor=cache", "GOBUILDD_TRACE_SESSION_DIR="+dir, "GOBUILDD_TRACE_SKIP=")
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(requests + "\n" + `{"ID":100,"Command":"close"}`)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("prog: %v\n%s", err, stderr.String())
	}
	return spoolSpans(t, dir), parseStats(t, stderr.String())
}

const cacheTraceGet = `{"ID":3,"Command":"get","ActionID":"AgAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}`

func TestCacheGetPropagatesRecordedSpan(t *testing.T) {
	url, received := cacheTraceReceiver(t)
	spans, stats := cacheTraceProg(t, url, cacheTraceGet)
	if stats["miss"] != 1 || len(received) != 1 {
		t.Fatalf("stats %v, received %d requests", stats, len(received))
	}
	checkCacheTrace(t, <-received, cacheSpan(t, spans, "cache get").SpanID)
}

func cacheSpan(t *testing.T, spans []exportedSpan, name string) exportedSpan {
	t.Helper()
	for _, span := range spans {
		if span.Name == name {
			return span
		}
	}
	t.Fatalf("missing %s span in %v", name, spans)
	return exportedSpan{}
}

func checkCacheTrace(t *testing.T, h http.Header, id string) {
	t.Helper()
	parent := "00-" + ciTraceparent[3:35] + "-" + id + "-01"
	if h.Get("traceparent") != parent || h.Get("tracestate") != "vendor=cache" {
		t.Errorf("received %q %q, want %q and vendor=cache", h.Get("traceparent"), h.Get("tracestate"), parent)
	}
}

// Two different actions produced the empty output.
const cacheTracePuts = `{"ID":1,"Command":"put","ActionID":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","OutputID":"47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="}
{"ID":2,"Command":"put","ActionID":"AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","OutputID":"47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="}`

func TestCacheBatchPropagatesUploadSpan(t *testing.T) {
	url, received := cacheTraceReceiver(t)
	spans, stats := cacheTraceProg(t, url, cacheTracePuts)
	if stats["upload_ok"] != 2 || len(received) != 1 {
		t.Fatalf("stats %v, received %d requests", stats, len(received))
	}
	checkCacheTrace(t, <-received, cacheSpan(t, spans, "cache upload").SpanID)
}

func TestCachePropagatesPastSkippedSpans(t *testing.T) {
	for _, tc := range []struct {
		name, requests, skip, parent string
	}{
		{"skipped miss", cacheTraceGet, "cache.get.miss", "gocacheprog"},
		{"hit might be skipped", cacheTraceGet, "cache.get.hit", "gocacheprog"},
		{"skipped upload", cacheTracePuts, "cache.upload", "gocacheprog"},
		{"skipped upload and session", cacheTracePuts, "cache.session,cache.upload", ""},
		{"skipped session", cacheTraceGet, "cache.session", "cache get"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, received := cacheTraceReceiver(t)
			spans, _ := cacheTraceProg(t, url, tc.requests, "GOBUILDD_TRACE_SKIP="+tc.skip)
			if len(received) != 1 {
				t.Fatalf("received %d requests", len(received))
			}
			want := ciTraceparent[36:52]
			if tc.parent != "" {
				p := cacheSpan(t, spans, tc.parent)
				want = p.SpanID
				if p.ParentSpanID != ciTraceparent[36:52] {
					t.Errorf("%s parent %s, want upstream %s", p.Name, p.ParentSpanID, ciTraceparent[36:52])
				}
			}
			checkCacheTrace(t, <-received, want)
		})
	}
}

func TestCachePropagatesUpstreamWhileClientTracingIsOff(t *testing.T) {
	url, received := cacheTraceReceiver(t)
	spans, stats := cacheTraceProg(t, url, cacheTraceGet+"\n"+cacheTracePuts,
		"GOBUILDD_TRACE=")
	if len(spans) != 0 || stats["upload_ok"] != 2 || len(received) != 2 {
		t.Fatalf("spans %v, stats %v, received %d requests", spans, stats, len(received))
	}
	for range 2 {
		checkCacheTrace(t, <-received, ciTraceparent[36:52])
	}
}

func TestCacheTrafficSurvivesInvalidOrAbsentTraceparent(t *testing.T) {
	for _, tp := range []string{"malformed", ""} {
		t.Run("traceparent="+tp, func(t *testing.T) {
			url, received := cacheTraceReceiver(t)
			spans, stats := cacheTraceProg(t, url, cacheTraceGet+"\n"+cacheTracePuts, "TRACEPARENT="+tp)
			if len(spans) != 0 || stats["miss"] != 1 || stats["upload_ok"] != 2 || len(received) != 2 {
				t.Fatalf("spans %v, stats %v, received %d requests", spans, stats, len(received))
			}
			for range 2 {
				if h := <-received; h.Get("traceparent") != "" || h.Get("tracestate") != "" {
					t.Errorf("unexpected traceparent %q, tracestate %q", h.Get("traceparent"), h.Get("tracestate"))
				}
			}
		})
	}
}
