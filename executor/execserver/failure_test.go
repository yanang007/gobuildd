package execserver_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/cas"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

const fakeVersion = "compile version go0.0.0-fake"

// buildFakeCompile builds testdata/fakecompile as a binary named compile.
func buildFakeCompile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "compile")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", path, "./testdata/fakecompile").CombinedOutput(); err != nil {
		t.Fatalf("build fakecompile: %v\n%s", err, out)
	}
	return path
}

type fakeRig struct {
	runner *execserver.Runner
	adm    *execserver.Admission
	action executor.Action
}

// newFakeRig returns a runner whose only toolchain is the fake compile,
// behaving as mode, with capacity cpu=2 and a demand of cpu=1.
func newFakeRig(t *testing.T, compile, mode string) fakeRig {
	return newFakeRigDemand(t, compile, mode, "")
}

// newFakeRigDemand is newFakeRig with demand rules.
func newFakeRigDemand(t *testing.T, compile, mode, spec string) fakeRig {
	t.Helper()
	return newFakeRigOpts(t, compile, mode, spec, nil)
}

// newFakeRigOpts is newFakeRigDemand with opts applied to the runner's
// options, so a test can set Handler and TracerProvider.
func newFakeRigOpts(t *testing.T, compile, mode, spec string, opts func(*execserver.RunnerOptions)) fakeRig {
	t.Helper()
	tools := execserver.NewToolchains()
	if err := tools.Add(fakeVersion, compile); err != nil {
		t.Fatal(err)
	}
	store := testStore(t)
	src := []byte("package p\n")
	dg := putInput(t, store, src)
	adm := execserver.NewAdmission(execserver.Resources{"cpu": 2})
	ro := execserver.RunnerOptions{
		Root: t.TempDir(), Env: []string{"FAKECOMPILE=" + mode}, Admission: adm,
		Demand: execserver.NewDemand(demandRules(t, spec), execserver.Resources{"cpu": 1}),
	}
	if opts != nil {
		opts(&ro)
	}
	return fakeRig{runner: execserver.NewRunner(store, tools, ro), adm: adm, action: executor.Action{
		Command:   []string{"-o", "out/_pkg_.a", "src/0/p.go"},
		Toolchain: fakeVersion,
		Inputs:    []executor.File{{Path: "src/0/p.go", Digest: dg, Size: int64(len(src))}},
		Outputs:   []string{"out/_pkg_.a"},
	}}
}

func TestRunnerReportsSignalKillAsExecFailed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no signals; a killed process looks like an exit code")
	}
	rig := newFakeRig(t, buildFakeCompile(t), "kill")
	res, err := rig.runner.Run(context.Background(), rig.action)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusExecFailed || !res.Fallback {
		t.Fatalf("got %q fallback %v, want exec_failed with fallback", res.Status, res.Fallback)
	}
}

func TestRunnerReportsCompileThatCannotStartAsExecFailed(t *testing.T) {
	compile := buildFakeCompile(t)
	rig := newFakeRig(t, compile, "")
	if err := os.Remove(compile); err != nil {
		t.Fatal(err)
	}
	res, err := rig.runner.Run(context.Background(), rig.action)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusExecFailed || !res.Fallback {
		t.Fatalf("got %q fallback %v, want exec_failed with fallback", res.Status, res.Fallback)
	}
}

func TestRunnerReportsNonZeroExitAsCompileError(t *testing.T) {
	rig := newFakeRig(t, buildFakeCompile(t), "")
	res, err := rig.runner.Run(context.Background(), rig.action)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusCompileError || res.Fallback || res.ExitCode != 3 {
		t.Fatalf("got %q fallback %v exit %d, want compile_error exit 3 without fallback", res.Status, res.Fallback, res.ExitCode)
	}
}

func TestRunnerCancelKillsCompileAndReleasesEverything(t *testing.T) {
	rig := newFakeRig(t, buildFakeCompile(t), "sleep")
	rig.action.QueueTimeout = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		rig.runner.Run(ctx, rig.action)
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for rig.adm.InUse()["cpu"] != 1 || rig.runner.Status().Actions != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("compile did not start: %+v", rig.runner.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("admitted compile ended at its queue timeout")
	case <-time.After(2 * rig.action.QueueTimeout):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if st := rig.runner.Status(); st.InUse["cpu"] != 0 || st.Actions != 0 {
		t.Fatalf("after cancel: %+v, want nothing in use and no action dir", st)
	}
}

func TestRunnerRejectsDemandAboveCapacity(t *testing.T) {
	rig := newFakeRigDemand(t, buildFakeCompile(t), "", `^example\.com/big$=>cpu=3`)
	big := rig.action
	big.Platform = map[string]string{executor.PropPackage: "example.com/big"}
	res, err := rig.runner.Run(context.Background(), big)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusRejectedResources || !res.Fallback {
		t.Fatalf("got %q fallback %v, want rejected_resources with fallback", res.Status, res.Fallback)
	}
}

func TestRunnerAnswersQueueTimeoutBeforeTheClientGivesUp(t *testing.T) {
	rig := newFakeRig(t, buildFakeCompile(t), "")
	hold, err := rig.adm.Acquire(context.Background(), execserver.Resources{"cpu": 2})
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	for _, tc := range []struct {
		name               string
		total, queue, want time.Duration
	}{
		{"default", 10 * time.Second, 0, 9 * time.Second},
		{"short queue", 10 * time.Second, time.Second, time.Second},
		{"long queue", 10 * time.Second, time.Minute, 9 * time.Second},
		{"queue only", 0, time.Second, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				action := rig.action
				action.Timeout, action.QueueTimeout = tc.total, tc.queue
				start := time.Now()
				res, err := rig.runner.Run(t.Context(), action)
				if err != nil || res.Status != executor.StatusQueueTimeout || !res.Fallback {
					t.Fatalf("got %+v, %v, want queue_timeout with fallback", res, err)
				}
				if elapsed := time.Since(start); elapsed != tc.want || rig.adm.QueueLen() != 0 {
					t.Errorf("elapsed %v, queue length %d, want %v and an empty queue", elapsed, rig.adm.QueueLen(), tc.want)
				}
			})
		})
	}
}

func TestRunnerRefusesAnOutputThatIsAnInput(t *testing.T) {
	rig := newFakeRig(t, buildFakeCompile(t), "")
	a := rig.action
	a.Outputs = []string{a.Inputs[0].Path}
	res, err := rig.runner.Run(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusInternalError || !res.Fallback {
		t.Fatalf("got %q fallback %v, want a refusal with fallback", res.Status, res.Fallback)
	}
}

func TestStagedInputsArePrivateCopiesThatSurviveEviction(t *testing.T) {
	const src = "package p\n"
	backend, err := disk.New(t.TempDir(), disk.WithCapacity(int64(len(src))))
	if err != nil {
		t.Fatal(err)
	}
	store := cas.NewCacheAdapter(backend)
	dg := putInput(t, store, []byte(src))
	tools := execserver.NewToolchains()
	if err := tools.Add(fakeVersion, "compile"); err != nil {
		t.Fatal(err)
	}
	var staged int64
	measured := cas.NewMetricsWrapper(store, func(_ context.Context, _ string, n int64) { staged += n }, "")
	runner := execserver.NewRunner(measured, tools, execserver.RunnerOptions{
		Root: t.TempDir(),
		Handler: func(ctx context.Context, inv *toolexec.Invocation) toolexec.Result {
			if staged != 10 {
				t.Fatalf("staged %d bytes before compile, want 10", staged)
			}
			path := filepath.Join(inv.Dir(), "src", "p.go")
			if err := os.WriteFile(path, []byte("tampered"), 0o666); err != nil {
				t.Fatal(err)
			}
			blob, err := store.Open(ctx, dg, cas.Input)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(blob)
			blob.Close()
			if err != nil || string(got) != src {
				t.Fatalf("CAS blob changed through the staged input: %q, %v", got, err)
			}

			putInput(t, store, []byte("x"))
			if missing, err := store.Missing(ctx, []cas.Digest{dg}, cas.Input); err != nil || len(missing) != 1 {
				t.Fatalf("expected eviction, got %x, %v", missing, err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "tampered" {
				t.Fatalf("staged input after eviction: %q, %v", got, err)
			}
			return toolexec.Result{}
		},
	})
	res, err := runner.Run(t.Context(), executor.Action{
		Command:   []string{"-o", "out.a", "src/p.go"},
		Toolchain: fakeVersion,
		Inputs:    []executor.File{{Path: "src/p.go", Digest: dg, Size: int64(len(src))}},
	})
	if err != nil || res.Status != "" || staged != 10 {
		t.Fatalf("Run = %+v, %v, staged %d", res, err, staged)
	}
}

func TestRunnerRefusesACommandNamingHostPaths(t *testing.T) {
	rig := newFakeRig(t, buildFakeCompile(t), "")
	for _, cmd := range [][]string{
		{"-o", "/srv/gocache/ab/abc-d", "src/0/p.go"},
		{"-o", "out/_pkg_.a", "-importcfg", "/etc/passwd", "src/0/p.go"},
		{"-o", "out/_pkg_.a", "-cpuprofile", "/tmp/x", "src/0/p.go"},
	} {
		a := rig.action
		a.Command = cmd
		res, err := rig.runner.Run(context.Background(), a)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != executor.StatusInternalError || !res.Fallback || !strings.Contains(res.Message, "input root") && !strings.Contains(res.Message, "names files") {
			t.Errorf("%q: got %q fallback %v %q, want a refusal with fallback", cmd, res.Status, res.Fallback, res.Message)
		}
		if st := rig.runner.Status(); st.Actions != 0 {
			t.Errorf("%q: compile was staged", cmd)
		}
	}
}

func TestWindowsCrashExitIsExecFailed(t *testing.T) {
	// compile prints its diagnostics on stdout; a Windows exit with no
	// output at all is a crash or a kill, not a compile error.
	for _, c := range []struct {
		code   int
		output string
		want   string
	}{
		{1, "", executor.StatusExecFailed},           // TerminateProcess(…, 1), as taskkill /F does
		{-1073741571, "", executor.StatusExecFailed}, // 0xC00000FD stack overflow
		{-1073741801, "", executor.StatusExecFailed}, // 0xC0000017 out of memory
		{2, "p.go:1:1: syntax error", executor.StatusCompileError},
		{1, "p.go:1:1: undefined: x", executor.StatusCompileError},
	} {
		if got := execserver.ExitStatus("windows", c.code, []byte(c.output), nil); got != c.want {
			t.Errorf("windows exit %d with output %q = %q, want %q", c.code, c.output, got, c.want)
		}
	}
	if got := execserver.ExitStatus("linux", 1, nil, nil); got != executor.StatusCompileError {
		t.Errorf("linux exit 1 = %q, want compile_error", got)
	}
	if got := execserver.ExitStatus("linux", -1, nil, nil); got != executor.StatusExecFailed {
		t.Errorf("linux signal = %q, want exec_failed", got)
	}
}

// A cancelled request kills the compile, whether or not it has written
// output yet. On Unix the kill is a signal; on Windows the process exits
// with code 1 and the run reports the context error. On every OS the result
// is exec_failed with Fallback=true, so the client compiles locally, and
// the output written before the kill is returned as it is. Neither case is
// skipped on any OS.
func TestRunnerCancelReportsExecFailedWithFallback(t *testing.T) {
	for _, c := range []struct {
		name, mode, stdout string
	}{
		{"no output", "sleep", ""},
		{"output written", "print-sleep", "p.go:1:1: partial output\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "started")
			rig := newFakeRigOpts(t, buildFakeCompile(t), c.mode, "", func(o *execserver.RunnerOptions) {
				o.Env = append(o.Env, "FAKECOMPILE_STARTED="+marker)
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type outcome struct {
				res executor.Result
				err error
			}
			done := make(chan outcome, 1)
			go func() {
				res, err := rig.runner.Run(ctx, rig.action)
				done <- outcome{res, err}
			}()
			// Wait until the fake compile has written its output, if any, and
			// is sleeping, so the cancel lands on a running compile.
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(marker); err == nil {
					break
				}
				select {
				case o := <-done:
					t.Fatalf("Run returned before the compile slept: %+v, %v", o.res, o.err)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatalf("fake compile did not reach its sleep: %+v", rig.runner.Status())
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
			var o outcome
			select {
			case o = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("Run did not return after cancel")
			}
			if o.err != nil {
				t.Fatalf("Run: %v", o.err)
			}
			if o.res.Status != executor.StatusExecFailed || !o.res.Fallback {
				t.Fatalf("got %q fallback %v (%s); want exec_failed with fallback", o.res.Status, o.res.Fallback, o.res.Message)
			}
			if got := strings.ReplaceAll(string(o.res.Stdout), "\r\n", "\n"); got != c.stdout {
				t.Errorf("stdout %q; want %q, what compile wrote before the kill", got, c.stdout)
			}
		})
	}
}

func TestRunnerRequestsUploadIfAnInputIsEvictedDuringStaging(t *testing.T) {
	backend, err := disk.New(t.TempDir(), disk.WithCapacity(20))
	if err != nil {
		t.Fatal(err)
	}
	store := cas.NewCacheAdapter(backend)
	p := putInput(t, store, []byte("package p\n"))
	q := putInput(t, store, []byte("package q\n"))
	// Reading p makes q the oldest input. Evict q after the batch
	// check, just as the first staged stream closes.
	measured := cas.NewMetricsWrapper(store, func(context.Context, string, int64) { putInput(t, store, []byte("x")) }, "")
	tools := execserver.NewToolchains()
	if err := tools.Add(fakeVersion, "compile"); err != nil {
		t.Fatal(err)
	}
	runner := execserver.NewRunner(measured, tools, execserver.RunnerOptions{Root: t.TempDir()})
	res, err := runner.Run(t.Context(), executor.Action{
		Command:   []string{"-pack", "-o", "out.a", "p.go", "q.go"},
		Toolchain: fakeVersion,
		Inputs:    []executor.File{{Path: "p.go", Digest: p, Size: 10}, {Path: "q.go", Digest: q, Size: 10}},
	})
	if err != nil || res.Status != executor.StatusMissingInputs || res.Fallback || !strings.Contains(res.Message, "q.go") {
		t.Fatalf("Run = %+v, %v, want missing_inputs naming q.go for retry", res, err)
	}
}
