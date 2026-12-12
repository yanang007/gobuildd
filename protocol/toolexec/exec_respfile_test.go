package toolexec_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// argsOutEnv names the file the args0 and args7 helper modes record their
// argv in.
const argsOutEnv = "TOOLEXEC_TEST_ARGS_OUT"

// argsRecord is what runArgsHelper records: the argv the fake tool got and
// that argv with "@file" arguments expanded, as a real tool would read it.
type argsRecord struct {
	Raw      []string
	Expanded []string
	Err      string
}

// runArgsHelper is the fake tool's main for the args modes: it records its
// argv in the file named by argsOutEnv and exits with code.
func runArgsHelper(code int) int {
	raw := os.Args[1:]
	rec := argsRecord{Raw: raw}
	// The fake tool is the test binary, so it reads the format of the Go
	// that built it, as Exec decides from its build info.
	f, err := toolexec.ForGoVersion(runtime.Version())
	if err != nil {
		fmt.Fprintln(os.Stderr, "args helper:", err)
		return 2
	}
	exp, err := toolexec.ExpandArgs(f, raw)
	if err != nil {
		rec.Err = err.Error()
	}
	rec.Expanded = exp
	data, err := json.Marshal(rec)
	if err == nil {
		err = os.WriteFile(os.Getenv(argsOutEnv), data, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "args helper:", err)
		return 2
	}
	return code
}

// exeSuffix is the suffix cmd/go gives tool executables on this OS.
var exeSuffix = func() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}()

// fakeTool copies the test binary to a new directory as name, so Exec
// decides from that name, and returns its path.
func fakeTool(t *testing.T, name string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// isolateTemp points os.TempDir at a new directory for the rest of the
// test, so response files Exec writes can be looked for there.
func isolateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, dir)
	}
	if got := os.TempDir(); got != dir {
		t.Fatalf("os.TempDir() = %q after setting it to %q", got, dir)
	}
	return dir
}

// argsInvocation is an invocation of the fake tool at tool with args, in
// helper mode mode, recording its argv in the returned file.
func argsInvocation(t *testing.T, tool, mode string, args []string) (*toolexec.Invocation, string, *bytes.Buffer) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "args.json")
	ev := toolexec.Parse(append([]string{tool}, args...), "")
	env := append(os.Environ(), helperEnv+"="+mode, argsOutEnv+"="+out)
	var stderr bytes.Buffer
	return toolexec.NewInvocation(ev, env, "", nil, io.Discard, &stderr), out, &stderr
}

// readArgs returns what the fake tool recorded in out.
func readArgs(t *testing.T, out string, stderr *bytes.Buffer) argsRecord {
	t.Helper()
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("fake tool recorded nothing: %v\nstderr:\n%s", err, stderr)
	}
	var rec argsRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Err != "" {
		t.Fatalf("fake tool could not expand its argv %q: %s", rec.Raw, rec.Err)
	}
	return rec
}

// responseFile returns the file the tool got its argv in, or "" when it got
// its argv inline.
func responseFile(rec argsRecord) string {
	if len(rec.Raw) == 1 && strings.HasPrefix(rec.Raw[0], "@") {
		return rec.Raw[0][1:]
	}
	return ""
}

// assertNoResponseFiles fails the test if dir holds a response file.
func assertNoResponseFiles(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "gobuildd-args") {
			t.Errorf("response file %s left behind", filepath.Join(dir, e.Name()))
		}
	}
}

// argLen is the length NeedsResponseFile compares: the sum of len(arg).
func argLen(args []string) int {
	n := 0
	for _, a := range args {
		n += len(a)
	}
	return n
}

// longArgs returns compile arguments over ExecArgLengthLimit, with
// arguments a response file must escape.
func longArgs() []string {
	args := []string{"-o", "x.a", "", "with space", "tab\there", "line\nbreak", `back\slash`, `trailing\`, `quote"d`, "ünïcode"}
	for i := 0; argLen(args) <= toolexec.ExecArgLengthLimit+1024; i++ {
		args = append(args, fmt.Sprintf("example.com/very/long/import/path/file_%05d.go", i))
	}
	return args
}

// runLong runs the fake compile in mode with longArgs and checks that it got
// them through a response file that is gone once Exec returns.
func runLong(t *testing.T, name, mode string, wantCode int) {
	t.Helper()
	tmp := isolateTemp(t)
	tool := fakeTool(t, name)
	args := longArgs()
	inv, out, stderr := argsInvocation(t, tool, mode, args)
	res := toolexec.Exec(context.Background(), inv)
	if res.ExitCode != wantCode {
		t.Fatalf("Exec = %+v, want exit code %d\nstderr:\n%s", res, wantCode, stderr)
	}
	rec := readArgs(t, out, stderr)
	file := responseFile(rec)
	if file == "" {
		t.Fatalf("%s got %d bytes of arguments inline, want one @file", name, argLen(rec.Raw))
	}
	if filepath.Dir(file) != tmp {
		t.Errorf("response file %s is not in os.TempDir() %s", file, tmp)
	}
	if !reflect.DeepEqual(rec.Expanded, args) {
		t.Errorf("expanded response file differs from the original argv")
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("response file %s still there after Exec: %v", file, err)
	}
	assertNoResponseFiles(t, tmp)
}

func TestExecPassesLongCompileArgsInResponseFile(t *testing.T) {
	runLong(t, "compile"+exeSuffix, "args0", 0)
}

func TestExecRemovesResponseFileWhenToolFails(t *testing.T) {
	runLong(t, "compile"+exeSuffix, "args7", 7)
}

// compile.EXE is a path the executor's toolchain registry may hold on
// Windows; Event.Tool reads it as compile, so Exec must decide as for
// compile.exe. The name runs as a program on every OS.
func TestExecUppercaseExeSuffixUsesResponseFile(t *testing.T) {
	runLong(t, "compile.EXE", "args0", 0)
}

func TestExecRemovesResponseFileWhenStartFails(t *testing.T) {
	tmp := isolateTemp(t)
	tool := filepath.Join(t.TempDir(), "missing", "compile"+exeSuffix)
	inv, _, _ := argsInvocation(t, tool, "args0", longArgs())
	res := toolexec.Exec(context.Background(), inv)
	if res.Err == nil || res.ExitCode == 0 {
		t.Errorf("Exec = %+v, want a start failure", res)
	}
	assertNoResponseFiles(t, tmp)
}

// argvHook is a ProcessHook that records the argv BeforeStart sees.
type argvHook struct{ args []string }

func (h *argvHook) BeforeStart(cmd *exec.Cmd) error {
	h.args = append([]string(nil), cmd.Args...)
	return nil
}

func (h *argvHook) AfterStart(*os.Process) {}

func (h *argvHook) AfterWait(*os.ProcessState, error) {}

// Hooks run before Exec decides, so they see the full argv while the tool
// gets "@file".
func TestExecHooksSeeFullArgv(t *testing.T) {
	tmp := isolateTemp(t)
	tool := fakeTool(t, "compile"+exeSuffix)
	args := longArgs()
	inv, out, stderr := argsInvocation(t, tool, "args0", args)
	h := &argvHook{}
	inv.AddProcessHook(h)
	if res := toolexec.Exec(context.Background(), inv); res.ExitCode != 0 {
		t.Fatalf("Exec = %+v\nstderr:\n%s", res, stderr)
	}
	if want := append([]string{tool}, args...); !reflect.DeepEqual(h.args, want) {
		t.Errorf("BeforeStart saw %d args, want the full %d", len(h.args), len(want))
	}
	if responseFile(readArgs(t, out, stderr)) == "" {
		t.Errorf("tool got its argv inline, want one @file")
	}
	assertNoResponseFiles(t, tmp)
}

// runInline runs the fake tool name with args and checks that it got them
// inline, unchanged.
func runInline(t *testing.T, tool string, args []string) {
	t.Helper()
	tmp := isolateTemp(t)
	inv, out, stderr := argsInvocation(t, tool, "args0", args)
	if res := toolexec.Exec(context.Background(), inv); res.ExitCode != 0 {
		t.Fatalf("Exec = %+v\nstderr:\n%s", res, stderr)
	}
	rec := readArgs(t, out, stderr)
	if !reflect.DeepEqual(rec.Raw, args) {
		t.Errorf("%s got %d args (%d bytes), want the %d args (%d bytes) inline", filepath.Base(tool), len(rec.Raw), argLen(rec.Raw), len(args), argLen(args))
	}
	assertNoResponseFiles(t, tmp)
}

func TestExecPassesShortArgsInline(t *testing.T) {
	runInline(t, fakeTool(t, "compile"+exeSuffix), []string{"-o", "x.a", "-p", "example.com/p", "a.go"})
}

// The limit counts argv[0] too, and only a total over it needs a file.
func TestExecResponseFileThreshold(t *testing.T) {
	tool := fakeTool(t, "compile"+exeSuffix)
	n := toolexec.ExecArgLengthLimit - len(tool)
	if n <= 0 {
		t.Skipf("tool path %s is longer than the limit", tool)
	}
	t.Run("at", func(t *testing.T) {
		runInline(t, tool, []string{strings.Repeat("a", n)})
	})
	t.Run("over", func(t *testing.T) {
		tmp := isolateTemp(t)
		args := []string{strings.Repeat("a", n+1)}
		inv, out, stderr := argsInvocation(t, tool, "args0", args)
		if res := toolexec.Exec(context.Background(), inv); res.ExitCode != 0 {
			t.Fatalf("Exec = %+v\nstderr:\n%s", res, stderr)
		}
		rec := readArgs(t, out, stderr)
		if responseFile(rec) == "" || !reflect.DeepEqual(rec.Expanded, args) {
			t.Errorf("one byte over the limit: got %d raw args, want one @file expanding to the argv", len(rec.Raw))
		}
		assertNoResponseFiles(t, tmp)
	})
}

// vet is not among the tools cmd/go passes response files to. The argv
// stays under the Windows command line limit so the inline start works.
func TestExecNeverUsesResponseFileForOtherTools(t *testing.T) {
	runInline(t, fakeTool(t, "vet"+exeSuffix), []string{strings.Repeat("v", toolexec.ExecArgLengthLimit)})
}

// pack gets response files only from Go 1.27 on: Exec follows the format
// of the tool's own Go version, here the one that built the test binary.
func TestExecPackFollowsToolGoVersion(t *testing.T) {
	f, err := toolexec.ForGoVersion(runtime.Version())
	if err != nil {
		t.Fatal(err)
	}
	if !f.UsesResponseFile("pack") {
		runInline(t, fakeTool(t, "pack"+exeSuffix), []string{strings.Repeat("p", toolexec.ExecArgLengthLimit)})
		return
	}
	runLong(t, "pack"+exeSuffix, "args0", 0)
}

// A command line cmd/go passed in a response file, once expanded as the
// gobuildd main entry does, parses as its inline form; unexpanded, the
// ErrResponseFile backstop catches it.
func TestIncomingResponseFileParsesLikeInline(t *testing.T) {
	for _, f := range []toolexec.Format{toolexec.LineFormat, toolexec.GCCFormat} {
		t.Run(f.Name(), func(t *testing.T) { incomingParsesLikeInline(t, f) })
	}
}

func incomingParsesLikeInline(t *testing.T, f toolexec.Format) {
	inline := []string{"-o", "$WORK/b001/_pkg_.a", "-trimpath", "$WORK/b001=>", "-p", "example.com/p", "-complete", "-pack", "with space.go", `C:\dir "q"\a.go`}
	newArgs, cleanup, err := toolexec.WriteResponseFile(f, append([]string{"compile"}, inline...))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	incoming := newArgs[1:]

	expanded, err := toolexec.ExpandArgs(f, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(expanded, inline) {
		t.Fatalf("ExpandArgs(%q) = %q, want %q", incoming, expanded, inline)
	}
	want, err := toolexec.ParseCompile(inline)
	if err != nil {
		t.Fatal(err)
	}
	got, err := toolexec.ParseCompile(expanded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expanded response file parses as %+v, inline as %+v", got, want)
	}
	if _, err := toolexec.ParseCompile(incoming); !errors.Is(err, toolexec.ErrResponseFile) {
		t.Errorf("ParseCompile(%q) error = %v, want ErrResponseFile", incoming, err)
	}
}
