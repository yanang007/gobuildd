package toolexec_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/toolexec"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// fakeToolEnv makes the test binary act as a tool: it echoes stdin to
// stdout, writes its arguments to stderr, and exits with the code in
// FAKE_TOOL_EXIT.
const fakeToolEnv = "TOOLEXEC_TEST_FAKE_TOOL"

func TestMain(m *testing.M) {
	if os.Getenv(fakeToolEnv) == "1" {
		io.Copy(os.Stdout, os.Stdin)
		fmt.Fprintf(os.Stderr, "args=%q env=%s", os.Args[1:], os.Getenv("FAKE_TOOL_MARK"))
		code, _ := strconv.Atoi(os.Getenv("FAKE_TOOL_EXIT"))
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// toolRun is the outcome of running a tool through toolexec.Run.
type toolRun struct {
	code           int
	stdout, stderr string
}

func runTool(t *testing.T, tool string, args []string, exit int, ics ...ptoolexec.Interceptor) toolRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	opts := toolexec.Options{
		Stdin:        strings.NewReader("from stdin"),
		Stdout:       &stdout,
		Stderr:       &stderr,
		Env:          append(os.Environ(), fakeToolEnv+"=1", "FAKE_TOOL_MARK=seen", "FAKE_TOOL_EXIT="+strconv.Itoa(exit)),
		Interceptors: ics,
	}
	code := toolexec.Run(context.Background(), append([]string{tool}, args...), opts)
	return toolRun{code, stdout.String(), stderr.String()}
}

func testExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// passThrough is an interceptor that only calls next.
func passThrough(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
	return next(ctx, inv)
}

func TestRunPassesToolIOAndExitCodeThrough(t *testing.T) {
	for _, ics := range [][]ptoolexec.Interceptor{nil, {passThrough, passThrough}} {
		got := runTool(t, testExe(t), []string{"-o", "x.a", "a.go"}, 3, ics...)
		want := toolRun{3, "from stdin", `args=["-o" "x.a" "a.go"] env=seen`}
		if got != want {
			t.Errorf("%d interceptors: got %+v, want %+v", len(ics), got, want)
		}
	}
}

func TestRunCallsInterceptorsOutermostFirst(t *testing.T) {
	var calls []string
	ic := func(name string) ptoolexec.Interceptor {
		return func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
			calls = append(calls, name+" in")
			res := next(ctx, inv)
			calls = append(calls, fmt.Sprintf("%s out %d", name, res.ExitCode))
			return res
		}
	}
	got := runTool(t, testExe(t), nil, 2, ic("a"), ic("b"))
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	if want := "a in,b in,b out 2,a out 2"; strings.Join(calls, ",") != want {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

func TestInterceptorResultReplacesTheToolRun(t *testing.T) {
	short := func(context.Context, *ptoolexec.Invocation, ptoolexec.Handler) ptoolexec.Result {
		return ptoolexec.Result{ExitCode: 7}
	}
	if got := runTool(t, testExe(t), nil, 0, short); got != (toolRun{code: 7}) {
		t.Errorf("got %+v, want exit 7 and no tool output", got)
	}
}

func TestRunReadsImportPathFromEnv(t *testing.T) {
	var got string
	ic := func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		got = inv.Event().ImportPath
		return next(ctx, inv)
	}
	t.Setenv("TOOLEXEC_IMPORTPATH", "example.com/p [example.com/p.test]")
	runTool(t, testExe(t), nil, 0, ic)
	if got != "example.com/p [example.com/p.test]" {
		t.Fatalf("import path = %q", got)
	}
}

func TestMissingToolIsReportedOnStderr(t *testing.T) {
	var res ptoolexec.Result
	ic := func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		res = next(ctx, inv)
		return res
	}
	got := runTool(t, filepath.Join(t.TempDir(), "compile"), nil, 0, ic)
	if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "gobuildd toolexec") {
		t.Fatalf("got %+v, want exit 1 and a message on stderr", got)
	}
	if res.Err == nil || res.ExitCode != 127 {
		t.Errorf("interceptor saw %+v, want exit code 127 with the start error", res)
	}
}

func TestRunResponseFileVersion(t *testing.T) {
	// Both formats can spell this argument the same way on disk.
	path := filepath.Join(t.TempDir(), "args")
	if err := os.WriteFile(path, []byte("\"a b\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOVERSION", "go1.26")
	for _, tc := range []struct {
		name string
		env  []string
		want []string
	}{
		{"line", []string{"GOVERSION=go1.26"}, []string{`"a b"`}},
		{"gcc", []string{"GOVERSION=go1.27rc1"}, []string{"a b"}},
		{"absent", []string{}, nil},
		{"empty", []string{"GOVERSION="}, nil},
		{"invalid", []string{"GOVERSION=unknown"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			var got []string
			capture := func(_ context.Context, inv *ptoolexec.Invocation, _ ptoolexec.Handler) ptoolexec.Result {
				got = inv.Event().Args
				return ptoolexec.Result{}
			}
			opts := toolexec.Options{
				Stderr: &stderr, Env: tc.env,
				Interceptors: []ptoolexec.Interceptor{capture},
			}
			args := []string{"compile", "@" + path}
			code := toolexec.Run(context.Background(), args, opts)
			if tc.want == nil {
				if code != 2 || got != nil || !strings.Contains(stderr.String(), "GOVERSION") {
					t.Errorf("exit %d, stderr %q, args %q, want GOVERSION error before invocation", code, stderr.String(), got)
				}
			} else if code != 0 || !slices.Equal(got, tc.want) {
				t.Errorf("exit %d, stderr %q, args %q, want %q", code, stderr.String(), got, tc.want)
			}
		})
	}
}

func TestRunInlineIgnoresGoVersion(t *testing.T) {
	t.Setenv("GOVERSION", "unknown")
	want := toolRun{0, "from stdin", `args=["a.go"] env=seen`}
	if got := runTool(t, testExe(t), []string{"a.go"}, 0); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestRunUnreadableResponseFile(t *testing.T) {
	var stderr bytes.Buffer
	args := []string{"@" + filepath.Join(t.TempDir(), "missing")}
	code := toolexec.Run(context.Background(), args, toolexec.Options{Stderr: &stderr, Env: []string{"GOVERSION=go1.26"}})
	if code != 2 || !strings.Contains(stderr.String(), "gobuildd toolexec: read response file") {
		t.Errorf("exit %d, stderr %q, want exit 2 and a read error", code, stderr.String())
	}
}

func TestMissingToolIsAUsageError(t *testing.T) {
	var stderr bytes.Buffer
	if code := toolexec.Run(context.Background(), nil, toolexec.Options{Stderr: &stderr}); code != 2 || !strings.Contains(stderr.String(), "missing tool") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
}

// TestInterceptorsShareOneCompileParse checks that Run parses the
// invocation once and that every Event the interceptors read shares the
// cached compile view. Compile caches the parse error, so a second parse
// would show up as a different error value.
func TestInterceptorsShareOneCompileParse(t *testing.T) {
	var errs []error
	read := func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		for range 2 {
			ev := inv.Event()
			_, err := ev.Compile()
			errs = append(errs, err)
		}
		return next(ctx, inv)
	}
	short := func(context.Context, *ptoolexec.Invocation, ptoolexec.Handler) ptoolexec.Result {
		return ptoolexec.Result{}
	}
	args := []string{"compile", "-newflag", "-o", "x.a", "-p", "p", "a.go"}
	opts := toolexec.Options{Stdout: io.Discard, Stderr: io.Discard, Env: []string{"TOOLEXEC_IMPORTPATH=p"},
		Interceptors: []ptoolexec.Interceptor{read, read, short}}
	if code := toolexec.Run(context.Background(), args, opts); code != 0 {
		t.Fatalf("exit %d, want 0 from the short-circuit", code)
	}
	if len(errs) != 4 {
		t.Fatalf("compile view read %d times, want 4", len(errs))
	}
	for i, err := range errs {
		if err == nil {
			t.Fatalf("read %d: Compile() error = nil, want the unknown-flag error", i)
		}
		if err != errs[0] {
			t.Errorf("read %d got error %p (%v), read 0 got %p: the arguments were parsed more than once", i, err, err, errs[0])
		}
	}
}

// TestRunParsesTheArgumentsOnlyForInterceptors checks ADR 0006: without
// interceptors nothing reads the Event, so Run does not parse the
// arguments.
func TestRunParsesTheArgumentsOnlyForInterceptors(t *testing.T) {
	parses := 0
	defer toolexec.SetParse(func(args []string, importPath string) toolexec.Event {
		parses++
		return ptoolexec.Parse(args, importPath)
	})()
	want := toolRun{0, "from stdin", `args=["a.go"] env=seen`}
	if got := runTool(t, testExe(t), []string{"a.go"}, 0); got != want || parses != 0 {
		t.Errorf("no interceptors: got %+v after %d parses, want %+v and none", got, parses, want)
	}
	if got := runTool(t, testExe(t), []string{"a.go"}, 0, passThrough); got != want || parses != 1 {
		t.Errorf("one interceptor: got %+v after %d parses, want %+v and one", got, parses, want)
	}
}

// TestEventChangesReachNeitherTheToolNorLaterInterceptors checks that an
// interceptor that changes its copy of the Event changes nothing else.
func TestEventChangesReachNeitherTheToolNorLaterInterceptors(t *testing.T) {
	mutate := func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		ev := inv.Event()
		ev.Args[0] = "mutated"
		ev.Outputs = append(ev.Outputs[:0], "mutated")
		return next(ctx, inv)
	}
	var later ptoolexec.Event
	read := func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		later = inv.Event()
		return next(ctx, inv)
	}
	got := runTool(t, testExe(t), []string{"-o", "x.a", "a.go"}, 0, mutate, read)
	if want := (toolRun{0, "from stdin", `args=["-o" "x.a" "a.go"] env=seen`}); got != want {
		t.Errorf("tool run %+v, want %+v", got, want)
	}
	if later.Args[0] != "-o" || (len(later.Outputs) > 0 && later.Outputs[0] == "mutated") {
		t.Errorf("later interceptor saw args %q outputs %q", later.Args, later.Outputs)
	}
}
