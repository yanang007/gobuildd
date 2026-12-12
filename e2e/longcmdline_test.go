package e2e_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// longFiles is the number of source files of the long package.
const longFiles = 450

// longPackage writes a main package example.com/long whose compile command
// line is over 30720 bytes, the length (sys.ExecArgLengthLimit) above which
// cmd/go passes it to a tool named compile in a response file, and returns
// its directory. total.go calls a function of every other file, so a
// compile that misses one fails.
func longPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/long\n\ngo 1.21\n")
	write("main.go", "package main\n\nfunc main() { println(total()) }\n")
	argLen := 0
	var sum strings.Builder
	for i := range longFiles {
		// The last "_" element is not a bare number: go reads a name
		// ending in _386 as a GOARCH constraint and leaves that file out.
		name := fmt.Sprintf("generated_source_file_with_a_deliberately_long_name_for_the_command_line_f%03d.go", i)
		write(name, fmt.Sprintf("package main\n\nfunc f%03d() int { return %d }\n", i, i))
		argLen += len("./"+name) + 1
		fmt.Fprintf(&sum, " + f%03d()", i)
	}
	write("total.go", "package main\n\nfunc total() int { return 0"+sum.String()+" }\n")
	// The file names alone exceed Windows' 32 KiB command line limit.
	if argLen <= 32768 {
		t.Fatalf("the file list is only %d bytes", argLen)
	}
	return dir
}

func TestTraceExecGoBuildsAPackageWhoseCompileCommandLineNeedsAResponseFile(t *testing.T) {
	pkg := longPackage(t)
	execURL := startExecutor(t, t.TempDir())

	// The user cache dir, where trace exec puts the compile alias.
	cache := t.TempDir()
	aliasBase := cache
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		aliasBase = filepath.Join(cache, "Library", "Caches")
	}
	traceFile := filepath.Join(t.TempDir(), "trace.jsonl")
	out := filepath.Join(t.TempDir(), "long")
	if runtime.GOOS == "windows" {
		out += ".exe"
	}

	cmd := exec.Command(gobuilddBin, "trace", "exec", "--go", "-n", "build", "--", "go", "build", "-o", out, ".")
	cmd.Dir = pkg
	cmd.Env = append(withoutEnv("GOCACHEPROG", "GOFLAGS", "GOBUILDD_TRACE", "GOBUILDD_SHARE", "GOBUILDD_DIR",
		"GOBUILDD_TRACE_RUSAGE", "GOBUILDD_TRACE_FILE", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"TRACEPARENT", "TRACESTATE", "GOBUILDD_TRACE_KEY", "GOBUILDD_TRACE_SESSION_DIR", "GOBUILDD_URL", "GOBUILDD_TOKEN",
		"GOBUILDD_TRACE_SKIP", "GOBUILDD_DISPATCH_PACKAGES", "GOBUILDD_EXEC_URL", "GOBUILDD_EXEC_DEBUG_RECORD",
		"XDG_CACHE_HOME", "LOCALAPPDATA", "GO_BUILDER_NAME"),
		"XDG_CACHE_HOME="+cache,
		"LOCALAPPDATA="+cache,
		"GOCACHE="+filepath.Join(t.TempDir(), "fresh"),
		"GOBUILDD_TRACE_BASE_DIR="+t.TempDir(),
		"GOBUILDD_TRACE_FILE="+traceFile,
		"GOWORK=off",
		// Dispatch needs -trimpath; the preset appends its -toolexec.
		"GOFLAGS=-trimpath",
		`GOBUILDD_DISPATCH_PACKAGES=^example\.com/long$`,
		"GOBUILDD_EXEC_URL="+execURL,
	)
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		cmd.Env = append(cmd.Env, "HOME="+cache)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("trace exec --go -- go build: %v\n%s", err, stderr.String())
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("no binary built: %v", err)
	}

	// go ran the tools through the alias, not the fallback.
	if strings.Contains(stderr.String(), "long command lines may fail") {
		t.Errorf("trace exec fell back to gobuildd itself:\n%s", stderr.String())
	}
	aliases, _ := filepath.Glob(filepath.Join(aliasBase, "gobuildd", "toolexec", "*", "compile*"))
	if len(aliases) != 1 {
		t.Errorf("aliases %v, want one compile alias under %s", aliases, aliasBase)
	}

	var compile *exportedSpan
	spans := readExported(t, traceFile)
	for i, s := range spans {
		if d := s.Attrs["gobuildd.dispatch"]; d == "fallback:response_file" {
			t.Errorf("span %q fell back with reason response_file", s.Name)
		}
		if s.Attrs["gobuildd.tool"] == "compile" && s.Attrs["gobuildd.package"] == "example.com/long" {
			compile = &spans[i]
		}
	}
	if compile == nil {
		t.Fatalf("no compile span of example.com/long among %d spans", len(spans))
	}
	// -buildid and -o are inside the response file: the span has the action
	// ID and the output only if gobuildd expanded it.
	if compile.Attrs["gobuildd.action_id"] == "" || compile.Attrs["gobuildd.output"] == "" {
		t.Errorf("compile span attributes %v, want the action ID and output of the expanded argv", compile.Attrs)
	}
	// A remote compile got every file: total.go calls into all of them.
	if d := compile.Attrs["gobuildd.dispatch"]; d != "remote" {
		t.Errorf("gobuildd.dispatch=%q, want remote", d)
	}
}

// TestTraceExecGoPassesBackslashesSpacesAndQuotesThroughResponseFiles builds
// the long package, whose compile command line goes in a response file,
// with an -X value holding backslashes, spaces and double quotes, padded so
// that the link command line goes in one too. The binary must print the
// value unchanged. The test leaves GOBUILDD_GO_VERSION unset: trace exec
// must set it for the toolexec to read and write the format of the Go that
// runs it.
func TestTraceExecGoPassesBackslashesSpacesAndQuotesThroughResponseFiles(t *testing.T) {
	pkg := longPackage(t)
	mainGo := "package main\n\nimport \"fmt\"\n\nvar v string\n\nfunc main() {\n\tprintln(total())\n\tfmt.Print(v)\n}\n"
	if err := os.WriteFile(filepath.Join(pkg, "main.go"), []byte(mainGo), 0o666); err != nil {
		t.Fatal(err)
	}
	// Over 30720 bytes (sys.ExecArgLengthLimit) so that link reads it from
	// a response file, yet the whole go build command line stays under
	// Windows' 32 KiB limit. It ends in a backslash, which Windows quoting
	// must double before a closing quote.
	value := `a\b c"d ` + strings.Repeat("x", 31000) + ` "e\\ f\`
	// quoted.Split keeps the single-quoted field whole; it has no escapes.
	ldflags := "-ldflags=-X 'main.v=" + value + "'"

	cache := t.TempDir()
	traceFile := filepath.Join(t.TempDir(), "trace.jsonl")
	out := filepath.Join(t.TempDir(), "long")
	if runtime.GOOS == "windows" {
		out += ".exe"
	}

	cmd := exec.Command(gobuilddBin, "trace", "exec", "--go", "-n", "build", "--", "go", "build", "-o", out, ldflags, ".")
	cmd.Dir = pkg
	cmd.Env = append(withoutEnv("GOCACHEPROG", "GOFLAGS", "GOBUILDD_TRACE", "GOBUILDD_SHARE", "GOBUILDD_DIR",
		"GOBUILDD_TRACE_RUSAGE", "GOBUILDD_TRACE_FILE", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"TRACEPARENT", "TRACESTATE", "GOBUILDD_TRACE_KEY", "GOBUILDD_TRACE_SESSION_DIR", "GOBUILDD_URL", "GOBUILDD_TOKEN",
		"GOBUILDD_TRACE_SKIP", "GOBUILDD_DISPATCH_PACKAGES", "GOBUILDD_EXEC_URL", "GOBUILDD_EXEC_DEBUG_RECORD",
		"XDG_CACHE_HOME", "LOCALAPPDATA", "GO_BUILDER_NAME", ptoolexec.GoVersionEnv),
		"XDG_CACHE_HOME="+cache,
		"LOCALAPPDATA="+cache,
		"GOCACHE="+filepath.Join(t.TempDir(), "fresh"),
		"GOBUILDD_TRACE_BASE_DIR="+t.TempDir(),
		"GOBUILDD_TRACE_FILE="+traceFile,
		"GOWORK=off",
	)
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		cmd.Env = append(cmd.Env, "HOME="+cache)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("trace exec --go -- go build: %v\n%s", err, stderr.String())
	}
	for _, bad := range []string{"long command lines may fail", "GOVERSION"} {
		if strings.Contains(stderr.String(), bad) {
			t.Errorf("stderr mentions %q:\n%s", bad, stderr.String())
		}
	}

	got, err := exec.Command(out).Output()
	if err != nil {
		t.Fatalf("running the built binary: %v", err)
	}
	if string(got) != value {
		t.Errorf("main.v is %d bytes, want %d; got prefix %.40q, suffix %q", len(got), len(value), got, got[max(0, len(got)-40):])
	}
}
