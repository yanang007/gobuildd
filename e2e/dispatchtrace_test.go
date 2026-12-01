package e2e_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func tracedCompile(t *testing.T, address string, env ...string) []exportedSpan {
	t.Helper()
	return spoolSpans(t, runTracedCompile(t, address, env...))
}

func runTracedCompile(t *testing.T, address string, env ...string) string {
	t.Helper()
	dir, session := t.TempDir(), t.TempDir()
	src := filepath.Join(dir, "p.go")
	if err := os.WriteFile(src, []byte("package p\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	compile := filepath.Join(goToolDir(t), "compile")
	if runtime.GOOS == "windows" {
		compile += ".exe"
	}
	cmd := exec.Command(gobuilddBin, "toolexec", compile, "-o", filepath.Join(dir, "p.a"),
		"-trimpath", dir+"=>example.com/p", "-pack", "-p", "example.com/p", src)
	cmd.Env = append(os.Environ(), "TOOLEXEC_IMPORTPATH=example.com/p", "GOBUILDD_DISPATCH_PACKAGES=.*",
		"GOBUILDD_EXEC_URL="+address, "GOBUILDD_TOKEN=", "GOBUILDD_EXEC_DEBUG_RECORD=",
		"GOBUILDD_TRACE=1", "TRACEPARENT="+ciTraceparent, "TRACESTATE=vendor=dispatch",
		"GOBUILDD_TRACE_SKIP=", "GOBUILDD_TRACE_SESSION_DIR="+session)
	cmd.Env = append(cmd.Env, env...)
	if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
		t.Fatalf("toolexec: %v\n%s", err, out)
	}
	if info, err := os.Stat(filepath.Join(dir, "p.a")); err != nil || info.Size() == 0 {
		t.Fatalf("missing compile output: %v", err)
	}
	return session
}

func TestDispatchPropagatesUpstreamWhenToolSpanIsAbsent(t *testing.T) {
	for _, tc := range []struct {
		name, env, parent, state string
	}{
		{"skipped", "GOBUILDD_TRACE_SKIP=tool.compile", ciTraceparent, "vendor=dispatch"},
		{"tracing off", "GOBUILDD_TRACE=", ciTraceparent, "vendor=dispatch"},
		{"malformed", "TRACEPARENT=bad", "", ""},
		{"no parent", "TRACEPARENT=", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := make(chan http.Header, 1)
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				headers <- r.Header.Clone()
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			}))
			defer receiver.Close()
			spans := tracedCompile(t, receiver.URL, tc.env)
			if len(spans) != 0 || len(headers) != 1 {
				t.Fatalf("got %d spans and %d requests", len(spans), len(headers))
			}
			h := <-headers
			if h.Get("traceparent") != tc.parent || h.Get("tracestate") != tc.state {
				t.Errorf("received %q %q, want %q %q", h.Get("traceparent"), h.Get("tracestate"), tc.parent, tc.state)
			}
		})
	}
}

func TestDispatchRequestsPropagateTheRecordedToolSpan(t *testing.T) {
	type request struct{ route, parent, state string }
	received := make(chan request, 16)
	receiver := retryExecutor(t, startExecutor(t, freshGOCACHE(t)), func(r *http.Request) {
		route := r.Method + " " + r.URL.Path
		if strings.HasPrefix(r.URL.Path, "/exec/blob/") {
			route = r.Method + " /exec/blob"
		}
		received <- request{route, r.Header.Get("traceparent"), r.Header.Get("tracestate")}
	})
	defer receiver.Close()
	const upstreamParent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00"
	spans := tracedCompile(t, receiver.URL, "TRACEPARENT="+upstreamParent)
	if len(spans) != 1 {
		t.Fatalf("want one tool span, got %+v", spans)
	}
	s := spans[0]
	if s.ParentSpanID != upstreamParent[36:52] || s.TraceID != upstreamParent[3:35] ||
		s.Attrs["gobuildd.dispatch"] != "remote" || s.Attrs["gobuildd.exit_code"] != "0" {
		t.Fatalf("unexpected tool span %+v", s)
	}
	wantParent := "00-" + s.TraceID + "-" + s.SpanID + "-00"
	var routes []string
	for len(received) > 0 {
		req := <-received
		routes = append(routes, req.route)
		if req.parent != wantParent || req.state != "vendor=dispatch" {
			t.Errorf("%s carried %q %q, want %q and vendor=dispatch", req.route, req.parent, req.state, wantParent)
		}
	}
	wantRoutes := "POST /exec/missing,POST /exec/execute,POST /exec/missing,PUT /exec/blob,POST /exec/execute,GET /exec/blob"
	if got := strings.Join(routes, ","); got != wantRoutes {
		t.Errorf("routes %q, want %q", got, wantRoutes)
	}
}

// retryExecutor simulates eviction between the first missing-input query and Execute.
func retryExecutor(t *testing.T, address string, observe func(*http.Request)) *httptest.Server {
	t.Helper()
	upstream, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	var firstMissing atomic.Bool
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if observe != nil {
			observe(r)
		}
		if r.URL.Path == "/exec/missing" && !firstMissing.Swap(true) {
			fmt.Fprint(w, `{"missing":[]}`)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
}
