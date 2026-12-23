package client_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/internal/client"
	"github.com/yanang007/gobuildd/internal/tracing"
)

// fakeToolEnv makes the test binary act as a tool: it echoes stdin to
// stdout, writes its arguments to stderr, kills itself with
// FAKE_TOOL_KILL=1, writes its start and end time (Unix nanoseconds) to the
// file FAKE_TOOL_TIMES names, and exits with FAKE_TOOL_EXIT.
const fakeToolEnv = "CLIENT_TEST_FAKE_TOOL"

func TestMain(m *testing.M) {
	if os.Getenv(fakeToolEnv) == "1" {
		start := time.Now()
		io.Copy(os.Stdout, os.Stdin)
		fmt.Fprintf(os.Stderr, "args=%q", os.Args[1:])
		if os.Getenv("FAKE_TOOL_KILL") == "1" {
			if p, err := os.FindProcess(os.Getpid()); err == nil {
				p.Kill()
			}
			time.Sleep(time.Minute)
		}
		if path := os.Getenv("FAKE_TOOL_TIMES"); path != "" {
			os.WriteFile(path, []byte(fmt.Sprintf("%d %d", start.UnixNano(), time.Now().UnixNano())), 0o644)
		}
		code, _ := strconv.Atoi(os.Getenv("FAKE_TOOL_EXIT"))
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// exeName is name as an executable file name on this OS.
func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// fakeTool copies the test binary to a file named after tool, so toolexec
// parses its runs as runs of that tool.
func fakeTool(t *testing.T, tool string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), exeName(tool))
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// baseEnv is the test's environment without any tracing, dispatch or
// toolexec setting of the caller.
func baseEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(strings.ToUpper(kv), "=")
		if strings.HasPrefix(k, "GOBUILDD_") || strings.HasPrefix(k, "OTEL_") || strings.HasPrefix(k, "TOOLEXEC_") || k == "TRACEPARENT" || k == "TRACESTATE" {
			continue
		}
		env = append(env, kv)
	}
	return env
}

type toolexecRun struct {
	code           int
	stdout, stderr string
}

// toolexec runs tool with args through client.Toolexec, the fake tool
// exiting with exit, in env added to baseEnv.
func toolexec(t *testing.T, tool string, args []string, exit int, env ...string) toolexecRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	env = append(append(baseEnv(), fakeToolEnv+"=1", "FAKE_TOOL_EXIT="+strconv.Itoa(exit),
		"TOOLEXEC_IMPORTPATH=example.com/p"), env...)
	code := client.Toolexec(append([]string{tool}, args...), client.ToolexecOptions{
		Stdin: strings.NewReader("from stdin"), Stdout: &stdout, Stderr: &stderr, Env: env,
	})
	return toolexecRun{code, stdout.String(), stderr.String()}
}

var compileArgs = []string{"-o", "/work/b001/_pkg_.a", "-p", "example.com/p", "-buildid", "abcdefghijklmnopqrst/contentcontentcont", "a.go"}

func spanAttrs(s tracing.Span) map[string]tracing.Value {
	m := map[string]tracing.Value{}
	for _, a := range s.Attrs {
		m[a.Key] = a.Value
	}
	return m
}

func tracedEnv(dir string, extra ...string) []string {
	return append([]string{"GOBUILDD_TRACE=1", "TRACEPARENT=" + ciTraceparent, "GOBUILDD_TRACE_SESSION_DIR=" + dir, "OTEL_SERVICE_NAME=ci"}, extra...)
}

func TestToolexecPassesToolIOAndExitCodeThroughTracedOrNot(t *testing.T) {
	tool := fakeTool(t, "compile")
	for _, env := range [][]string{nil, tracedEnv(t.TempDir(), "GOBUILDD_TRACE_RUSAGE=1")} {
		got := toolexec(t, tool, compileArgs, 3, env...)
		want := toolexecRun{3, "from stdin", fmt.Sprintf("args=%q", compileArgs)}
		if got != want {
			t.Errorf("env %q: got %+v, want %+v", env, got, want)
		}
	}
}

func TestToolexecLocalDispatchSkipsSpoolLookup(t *testing.T) {
	opts := client.ToolexecOptions{
		Env: append(baseEnv(), fakeToolEnv+"=1", "FAKE_TOOL_EXIT=3",
			"TOOLEXEC_IMPORTPATH=example.com/p", "GOBUILDD_DISPATCH_PACKAGES=^remote/"),
		Stdout: io.Discard, Stderr: io.Discard,
		DispatchSpool: func() string {
			t.Error("looked up the dispatch spool for a local invocation")
			return ""
		},
	}
	if code := client.Toolexec(nil, opts); code != 2 {
		t.Errorf("missing tool: exit %d, want 2", code)
	}
	args := append([]string{fakeTool(t, "compile")}, compileArgs...)
	if code := client.Toolexec(args, opts); code != 3 {
		t.Errorf("excluded package: exit %d, want the local compiler's 3", code)
	}
}

func TestToolexecKilledWithoutTracing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports Kill as a normal exit")
	}
	got := toolexec(t, fakeTool(t, "compile"), compileArgs, 0, "FAKE_TOOL_KILL=1")
	want := "gobuildd toolexec: signal: " + os.Kill.String() + " (compile [example.com/p])\n"
	if got.code != 1 || !strings.HasSuffix(got.stderr, want) {
		t.Errorf("exit %d, stderr %q, want exit 1 and diagnostic %q", got.code, got.stderr, want)
	}
}

func TestToolexecCompileSpanMatchesTheToolSpanFormat(t *testing.T) {
	dir := t.TempDir()
	toolexec(t, fakeTool(t, "compile"), compileArgs, 0, tracedEnv(dir)...)
	spans := spooled(t, dir)
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1: %+v", len(spans), spans)
	}
	s := spans[0]
	if s.Name != "compile example.com/p" || s.TraceID.String() != ciTraceparent[3:35] || s.ParentSpanID.String() != ciTraceparent[36:52] {
		t.Errorf("span %q trace %s parent %s, want \"compile example.com/p\" under %s", s.Name, s.TraceID, s.ParentSpanID, ciTraceparent)
	}
	// The span kind and status are those of the pre-interceptor tool span:
	// internal, and unset for a tool that exited 0.
	if s.Service != "ci" || s.Kind != tracing.KindInternal || s.Status != (tracing.Status{}) {
		t.Errorf("span service %q kind %v status %+v", s.Service, s.Kind, s.Status)
	}
	want := map[string]tracing.Value{
		"gobuildd.tool":      tracing.String("compile"),
		"gobuildd.package":   tracing.String("example.com/p"),
		"gobuildd.action_id": tracing.String("abcdefghijklmnopqrst"),
		"gobuildd.output":    tracing.String("/work/b001/_pkg_.a"),
		"gobuildd.exit_code": tracing.Int(0),
	}
	if got := spanAttrs(s); len(got) != len(want) {
		t.Errorf("attributes %+v, want exactly %v", got, want)
	} else {
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %v (type %v), want %v (type %v)", k, got[k], got[k].Type, v, v.Type)
			}
		}
	}
}

func TestToolexecSpanBracketsTheToolRun(t *testing.T) {
	dir := t.TempDir()
	times := filepath.Join(t.TempDir(), "times")
	before := time.Now()
	toolexec(t, fakeTool(t, "compile"), compileArgs, 0, tracedEnv(dir, "FAKE_TOOL_TIMES="+times)...)
	after := time.Now()
	data, err := os.ReadFile(times)
	if err != nil {
		t.Fatal(err)
	}
	var toolStart, toolEnd int64
	if _, err := fmt.Sscan(string(data), &toolStart, &toolEnd); err != nil {
		t.Fatalf("tool times %q: %v", data, err)
	}
	spans := spooled(t, dir)
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}
	s := spans[0]
	if s.Start.Before(before) || s.Start.UnixNano() > toolStart || s.End.UnixNano() < toolEnd || s.End.After(after) {
		t.Errorf("span [%v, %v], tool [%v, %v], run [%v, %v]: want run ⊇ span ⊇ tool",
			s.Start, s.End, time.Unix(0, toolStart), time.Unix(0, toolEnd), before, after)
	}
}

// startError is the error starting path gives.
func startError(t *testing.T, path string) string {
	t.Helper()
	err := exec.Command(path).Start()
	if err == nil {
		t.Fatalf("%s started", path)
	}
	return err.Error()
}

func TestToolexecSpanRecordsHowTheToolEnded(t *testing.T) {
	compile := fakeTool(t, "compile")
	missing := filepath.Join(t.TempDir(), exeName("compile"))
	notExec := filepath.Join(t.TempDir(), exeName("compile"))
	if err := os.WriteFile(notExec, []byte("not a program\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	type want struct {
		code    int    // the wrapper's exit code, as before #140
		hasExit bool   // whether the span has gobuildd.exit_code
		exit    int64  // its value
		desc    string // the description of the error status
	}
	killed := want{1, false, 0, "signal: " + os.Kill.String() + " (compile [example.com/p])"}
	if runtime.GOOS == "windows" {
		// Windows has no signals: Kill ends the process with exit code 1.
		killed = want{1, true, 1, "exit status 1"}
	}
	cases := []struct {
		name     string
		tool     string
		toolExit int
		env      []string
		want
	}{
		// The status text is the one the pre-interceptor tool span had.
		{"exited non-zero", compile, 2, nil, want{2, true, 2, tracing.ExitStatus(2, nil).Message}},
		{"not found", missing, 0, nil, want{1, false, 0, startError(t, missing)}},
		{"not executable", notExec, 0, nil, want{1, false, 0, startError(t, notExec)}},
		{"killed", compile, 0, []string{"FAKE_TOOL_KILL=1"}, killed},
	}
	for _, c := range cases {
		dir := t.TempDir()
		got := toolexec(t, c.tool, compileArgs, c.toolExit, tracedEnv(dir, c.env...)...)
		if got.code != c.code {
			t.Errorf("%s: wrapper exit %d, want %d", c.name, got.code, c.code)
		}
		if !c.hasExit && !strings.Contains(got.stderr, "gobuildd toolexec: ") {
			t.Errorf("%s: stderr %q, want the wrapper's message", c.name, got.stderr)
		}
		spans := spooled(t, dir)
		if len(spans) != 1 {
			t.Errorf("%s: got %d spans, want 1", c.name, len(spans))
			continue
		}
		s := spans[0]
		if v, ok := spanAttrs(s)["gobuildd.exit_code"]; ok != c.hasExit || (ok && v != tracing.Int(c.exit)) {
			t.Errorf("%s: gobuildd.exit_code = %v (present %v), want %d (present %v)", c.name, v, ok, c.exit, c.hasExit)
		}
		if s.Status.Code != tracing.StatusError || s.Status.Message != c.desc {
			t.Errorf("%s: status %+v, want error %q", c.name, s.Status, c.desc)
		}
	}
}

func TestToolexecResourceUsageOnlyWithTraceRusage(t *testing.T) {
	tool := fakeTool(t, "compile")
	keys := []string{"gobuildd.cpu.user", "gobuildd.cpu.system", "gobuildd.memory.peak"}

	for _, off := range [][]string{nil, {"GOBUILDD_TRACE_RUSAGE=0"}, {"GOBUILDD_TRACE_RUSAGE=false"}} {
		dir := t.TempDir()
		toolexec(t, tool, compileArgs, 0, tracedEnv(dir, off...)...)
		plain := spanAttrs(spooled(t, dir)[0])
		for _, k := range keys {
			if v, ok := plain[k]; ok {
				t.Errorf("%q: %s = %v, want absent", off, k, v)
			}
		}
	}

	dir := t.TempDir()
	toolexec(t, tool, compileArgs, 0, tracedEnv(dir, "GOBUILDD_TRACE_RUSAGE=1")...)
	got := spanAttrs(spooled(t, dir)[0])
	for _, k := range keys[:2] {
		if v, ok := got[k]; !ok || v.Type != tracing.DoubleType || v.AsDouble() < 0 {
			t.Errorf("%s = %v (type %v), want a non-negative double", k, v, v.Type)
		}
	}
	if v := got["gobuildd.memory.peak"]; v.Type != tracing.IntType || v.AsInt() <= 0 {
		t.Errorf("gobuildd.memory.peak = %v (type %v), want a positive int", v, v.Type)
	}
}

func TestToolexecOtherToolSpanIsNamedAfterIt(t *testing.T) {
	dir := t.TempDir()
	toolexec(t, fakeTool(t, "cover"), []string{"-mode=set", "a.go"}, 0, tracedEnv(dir, "GOBUILDD_TRACE_SKIP=tool.compile")...)
	spans := spooled(t, dir)
	if len(spans) != 1 || spans[0].Name != "cover example.com/p" || spanAttrs(spans[0])["gobuildd.tool"] != tracing.String("cover") {
		t.Fatalf("spans %+v, want one span \"cover example.com/p\" with gobuildd.tool=cover", spans)
	}
}

func TestToolexecRecordsNoSpanForProbeSkipOrMissingTraceparent(t *testing.T) {
	compile, cover := fakeTool(t, "compile"), fakeTool(t, "cover")
	cases := map[string]struct {
		tool string
		args []string
		env  func(dir string) []string
	}{
		"version probe": {compile, []string{"-V=full"}, func(dir string) []string { return tracedEnv(dir) }},
		"skipped type": {compile, compileArgs, func(dir string) []string {
			return tracedEnv(dir, "GOBUILDD_TRACE_SKIP=tool.vet,tool.compile")
		}},
		"skipped other tool": {cover, []string{"-mode=set", "a.go"}, func(dir string) []string {
			return tracedEnv(dir, "GOBUILDD_TRACE_SKIP=tool.other")
		}},
		"no traceparent": {compile, compileArgs, func(dir string) []string {
			return []string{"GOBUILDD_TRACE=1", "GOBUILDD_TRACE_SESSION_DIR=" + dir}
		}},
		"tracing off": {compile, compileArgs, func(dir string) []string {
			return []string{"TRACEPARENT=" + ciTraceparent, "GOBUILDD_TRACE_SESSION_DIR=" + dir}
		}},
	}
	for name, c := range cases {
		dir := t.TempDir()
		got := toolexec(t, c.tool, c.args, 0, c.env(dir)...)
		if entries, _ := os.ReadDir(dir); len(entries) != 0 || got.code != 0 || got.stdout != "from stdin" {
			t.Errorf("%s: wrote %d files, run %+v; want nothing and the tool's own run", name, len(entries), got)
		}
	}
}

func TestToolexecMalformedTraceparentWarnsInTheSessionOnly(t *testing.T) {
	dir := t.TempDir()
	got := toolexec(t, fakeTool(t, "compile"), compileArgs, 0, "GOBUILDD_TRACE=1", "TRACEPARENT=bogus", "GOBUILDD_TRACE_SESSION_DIR="+dir)
	if want := (toolexecRun{0, "from stdin", fmt.Sprintf("args=%q", compileArgs)}); got != want {
		t.Fatalf("tool run changed: got %+v, want %+v", got, want)
	}
	log, err := os.ReadFile(filepath.Join(dir, "warnings.log"))
	if err != nil || !strings.Contains(string(log), "TRACEPARENT") {
		t.Errorf("warnings.log = %q, %v; want a TRACEPARENT warning", log, err)
	}
	if spans := spooled(t, dir); len(spans) != 0 {
		t.Errorf("got %d spans, want none", len(spans))
	}
}
