package client_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor/serial"
	"github.com/yanang007/gobuildd/internal/tracing"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

func serialWork(t *testing.T) string {
	t.Helper()
	work, err := os.MkdirTemp(t.TempDir(), "go-build")
	if err != nil {
		t.Fatal(err)
	}
	return work
}

func checkCompileStart(t *testing.T, span tracing.Span, waitMS int64) {
	t.Helper()
	if len(span.Events) != 1 || span.Events[0].Name != "compile started" {
		t.Errorf("want a compile started event, got %+v", span.Events)
		return
	}
	if start := span.Events[0].Time; start.Sub(span.Start).Milliseconds() < waitMS || start.After(span.End) {
		t.Errorf("compile started at %v, want after %d ms of waiting within %v to %v", start, waitMS, span.Start, span.End)
	}
}

func TestSerialPackageSelection(t *testing.T) {
	tool := fakeTool(t, "compile")
	args := []string{"-o", filepath.Join(serialWork(t), "b1001", "_pkg_.a"), "a.go"}
	for _, tc := range []struct {
		rules, pkg string
		selected   bool
	}{
		{"^example/p$,^example/", "example/p [example/p.test]", true},
		{"!^example/p$,^example/", "example/p [example/p.test]", false},
		{"^example/p$", "example/p_test [example/p.test]", false},
		{"none", "example/p", false},
	} {
		dir := t.TempDir()
		got := toolexec(t, tool, args, 3, tracedEnv(dir, "GOBUILDD_SERIAL_PACKAGES="+tc.rules, "TOOLEXEC_IMPORTPATH="+tc.pkg)...)
		if want := (toolexecRun{3, "from stdin", fmt.Sprintf("args=%q", args)}); got != want {
			t.Fatalf("tool result %+v, want %+v", got, want)
		}
		span := spooled(t, dir)[0]
		wait, ok := spanAttrs(span)["gobuildd.serial.wait_ms"]
		if ok != tc.selected || ok && (wait.Type != tracing.IntType || wait.AsInt() < 0) {
			t.Errorf("%s, %s: wait %v, present %v, want selected %v", tc.rules, tc.pkg, wait, ok, tc.selected)
		}
		if tc.selected {
			checkCompileStart(t, span, wait.AsInt())
		} else if len(span.Events) != 0 {
			t.Errorf("unexpected events for excluded package %s: %+v", tc.pkg, span.Events)
		}
	}
}

func TestSerialCompileFailsToStart(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(t.TempDir(), exeName("compile"))
	args := []string{"-o", filepath.Join(serialWork(t), "b001", "_pkg_.a"), "a.go"}
	got := toolexec(t, missing, args, 0, tracedEnv(dir, "GOBUILDD_SERIAL_PACKAGES=.*")...)
	span := spooled(t, dir)[0]
	if _, waited := spanAttrs(span)["gobuildd.serial.wait_ms"]; got.code == 0 || !waited || len(span.Events) != 0 {
		t.Errorf("want failed start with wait and no events, got exit %d, waited %v, events %+v", got.code, waited, span.Events)
	}
}

func TestSerialTimeoutOnFirstMatchingGroup(t *testing.T) {
	work := serialWork(t)
	tool := fakeTool(t, "compile")
	inv := ptoolexec.NewInvocation(ptoolexec.Parse([]string{"compile", "-o", filepath.Join(work, "b001", "_pkg_.a")}, "example/holder"), nil, "", nil, nil, nil)
	hold := serial.Interceptor(serial.Config{
		Group: func(string) (int, bool) { return 0, true },
	})
	hold(t.Context(), inv, func(context.Context, *ptoolexec.Invocation) ptoolexec.Result {
		dir := t.TempDir()
		args := []string{"-o", filepath.Join(work, "b002", "_pkg_.a"), "a.go"}
		env := []string{"GOBUILDD_SERIAL_PACKAGES=^example/(holder|p)$,^example/", "GOBUILDD_SERIAL_TIMEOUT=30ms", "TOOLEXEC_IMPORTPATH=example/p [example/p.test]"}
		got := toolexec(t, tool, args, 0, tracedEnv(dir, env...)...)
		span := spooled(t, dir)[0]
		wait := spanAttrs(span)["gobuildd.serial.wait_ms"]
		if got.code != 0 || wait.AsInt() < 30 {
			t.Errorf("unlocked compile result %+v, wait %v", got, wait)
		}
		checkCompileStart(t, span, wait.AsInt())
		// Serialization also works without either tracing or dispatch.
		dir = t.TempDir()
		toolexec(t, tool, args, 0, append(env, "GOBUILDD_TRACE_SESSION_DIR="+dir, "GOBUILDD_TRACE_EXPORT_BATCH=0")...)
		log, err := os.ReadFile(filepath.Join(dir, "warnings.log"))
		if err != nil || !strings.Contains(string(log), "timeout") {
			t.Errorf("timeout warning %q, %v", log, err)
		}
		return ptoolexec.Result{}
	})
}

func TestSerialUsesAssemblyHeaderWorkDir(t *testing.T) {
	dir := t.TempDir()
	args := []string{"-asmhdr", filepath.Join(serialWork(t), "b001", "go_asm.h"), "a.go"}
	toolexec(t, fakeTool(t, "compile"), args, 0, tracedEnv(dir, "GOBUILDD_SERIAL_PACKAGES=.*")...)
	if _, ok := spanAttrs(spooled(t, dir)[0])["gobuildd.serial.wait_ms"]; !ok {
		t.Error("expected the serial group to use the work directory from -asmhdr")
	}
}

func TestSerialWarningsWithoutTracing(t *testing.T) {
	tool := fakeTool(t, "compile")
	for _, tc := range []struct {
		name, parent, key string
		explicit          bool
	}{
		{"directory overrides key", "bad", "job", true},
		{"key overrides parent", ciTraceparent, "job", false},
		{"parent only", ciTraceparent, "", false},
		{"no session", "", "", false},
		{"invalid parent", "bad", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			var dir string
			switch {
			case tc.explicit:
				dir = filepath.Join(base, "session")
			case tc.key != "":
				dir = tracing.Config{BaseDir: base, Key: tc.key}.SessionDirFor([16]byte{})
			case tc.parent == ciTraceparent:
				dir = filepath.Join(base, ciTraceparent[3:35])
			}
			env := []string{"GOBUILDD_SERIAL_PACKAGES=[bad", "GOBUILDD_TRACE_EXPORT_BATCH=0",
				"TRACEPARENT=" + tc.parent, "GOBUILDD_TRACE_BASE_DIR=" + base, "GOBUILDD_TRACE_KEY=" + tc.key}
			if tc.explicit {
				env = append(env, "GOBUILDD_TRACE_SESSION_DIR="+dir)
			}
			got := toolexec(t, tool, compileArgs, 7, env...)
			if want := (toolexecRun{7, "from stdin", fmt.Sprintf("args=%q", compileArgs)}); got != want {
				t.Fatalf("tool result %+v, want %+v", got, want)
			}
			if dir == "" {
				if entries, err := os.ReadDir(base); err != nil || len(entries) != 0 {
					t.Fatalf("without session: %v, %v", entries, err)
				}
				return
			}
			log, err := os.ReadFile(filepath.Join(dir, "warnings.log"))
			if err != nil || !strings.HasPrefix(string(log), `gobuildd toolexec: level=WARN msg="serial disabled"`) || strings.Count(string(log), "\n") != 1 {
				t.Fatalf("want only a serial warning, got %q, %v", log, err)
			}
		})
	}
}

func TestSerialFailuresPreserveToolResult(t *testing.T) {
	tool := fakeTool(t, "compile")
	for _, tc := range []struct{ rules, timeout, warning string }{
		{"[bad", "1s", "GOBUILDD_SERIAL_PACKAGES"},
		{".*", "0s", "GOBUILDD_SERIAL_TIMEOUT"},
		{".*", "1s", "work directory"},
		{"none", "bad", ""},
		{" , ", "bad", ""},
	} {
		dir := t.TempDir()
		got := toolexec(t, tool, compileArgs, 7, tracedEnv(dir, "GOBUILDD_SERIAL_PACKAGES="+tc.rules, "GOBUILDD_SERIAL_TIMEOUT="+tc.timeout)...)
		if want := (toolexecRun{7, "from stdin", fmt.Sprintf("args=%q", compileArgs)}); got != want {
			t.Errorf("tool result %+v, want %+v", got, want)
		}
		log, err := os.ReadFile(filepath.Join(dir, "warnings.log"))
		if tc.warning == "" && !os.IsNotExist(err) || !strings.Contains(string(log), tc.warning) {
			t.Errorf("warnings.log %q, %v, want %q", log, err, tc.warning)
		}
		if _, ok := spanAttrs(spooled(t, dir)[0])["gobuildd.serial.wait_ms"]; ok {
			t.Error("recorded a lock wait without a usable group and work directory")
		}
	}
}
