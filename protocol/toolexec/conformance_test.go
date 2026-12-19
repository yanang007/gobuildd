package toolexec_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// recordDirEnv, when set, makes the test binary act as a -toolexec wrapper
// that records its arguments in that directory and runs the tool.
const recordDirEnv = "TOOLEXEC_TEST_RECORD_DIR"

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		os.Exit(runHelper(mode))
	}
	if dir := os.Getenv(recordDirEnv); dir != "" {
		os.Exit(runWrapper(dir, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// invocation is one tool run as go passed it to the wrapper.
type invocation struct {
	Args       []string
	ImportPath string
}

// runWrapper writes args and TOOLEXEC_IMPORTPATH to a new file in dir, then
// runs the tool unchanged and returns its exit code.
func runWrapper(dir string, args []string) int {
	data, err := json.Marshal(invocation{Args: args, ImportPath: os.Getenv("TOOLEXEC_IMPORTPATH")})
	if err == nil {
		var f *os.File
		if f, err = os.CreateTemp(dir, "run-*.json"); err == nil {
			_, err = f.Write(data)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "toolexec wrapper:", err)
		return 1
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "toolexec wrapper:", err)
		return 1
	}
	return 0
}

// action is one entry of go's -debug-actiongraph output.
type action struct {
	Mode, Package, Objdir, Target, ActionID string
}

// buildThroughWrapper builds testdata/fixture with the test binary as
// -toolexec and a fresh GOCACHE, so every tool runs. It returns what the
// wrapper recorded and the action graph go wrote.
func buildThroughWrapper(t *testing.T) ([]invocation, []action) {
	t.Helper()
	if testing.Short() {
		t.Skip("runs go build")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	records, tmp := t.TempDir(), t.TempDir()
	graph := filepath.Join(tmp, "actiongraph.json")
	cmd := exec.Command("go", "build", `-toolexec="`+self+`"`, "-debug-actiongraph="+graph,
		"-o", filepath.Join(tmp, "out"), ".")
	cmd.Dir = filepath.Join("testdata", "fixture")
	cmd.Env = append(os.Environ(), recordDirEnv+"="+records, "GOCACHE="+t.TempDir(),
		"GOCACHEPROG=", "GOFLAGS=", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	files, _ := filepath.Glob(filepath.Join(records, "*.json"))
	var runs []invocation
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var r invocation
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		runs = append(runs, r)
	}
	data, err := os.ReadFile(graph)
	if err != nil {
		t.Fatal(err)
	}
	var actions []action
	if err := json.Unmarshal(data, &actions); err != nil {
		t.Fatalf("%s: %v", graph, err)
	}
	return runs, actions
}

// TestParsesArgumentsOfRealGo runs a real go build through -toolexec and
// checks Parse against go's own action graph: a go release that changes
// how it passes tool arguments fails here.
func TestParsesArgumentsOfRealGo(t *testing.T) {
	runs, actions := buildThroughWrapper(t)
	graph := map[string]action{}
	for _, a := range actions {
		graph[a.Mode+" "+a.Package] = a
	}

	var probes int
	events := map[string]toolexec.Event{} // "<tool> <import path>"
	for _, r := range runs {
		ev := toolexec.Parse(r.Args, r.ImportPath)
		if ev.VersionProbe {
			probes++
			if len(r.Args) != 2 || r.Args[1] != "-V=full" {
				t.Errorf("VersionProbe set for %q", r.Args)
			}
			continue
		}
		events[ev.Tool+" "+ev.ImportPath] = ev
	}
	if probes == 0 {
		t.Error("no -V=full probe was recognized")
	}

	// go compiles each package to <objdir>_pkg_.a (cmd/go/internal/work).
	for _, pkg := range []string{"example.com/fixture/greet", "example.com/fixture"} {
		a, ok := graph["build "+pkg]
		if !ok {
			t.Fatalf("action graph has no build of %s", pkg)
		}
		ev, ok := events["compile "+pkg]
		if !ok {
			t.Fatalf("no compile of %s was recorded; recorded %d runs", pkg, len(runs))
		}
		if !ev.Known || ev.VersionProbe {
			t.Errorf("compile %s: Known=%v VersionProbe=%v, want known and no probe", pkg, ev.Known, ev.VersionProbe)
		}
		if want := []string{a.Objdir + "_pkg_.a"}; len(ev.Outputs) != 1 || ev.Outputs[0] != want[0] {
			t.Errorf("compile %s: outputs %q, want %q", pkg, ev.Outputs, want)
		}
		if want := filepath.Dir(filepath.Clean(a.Objdir)); ev.WorkDir != want {
			t.Errorf("compile %s: work directory %q, want %q from the action graph", pkg, ev.WorkDir, want)
		}
		if ev.ActionID != a.ActionID {
			t.Errorf("compile %s: action ID %q, want %q from the action graph", pkg, ev.ActionID, a.ActionID)
		}
	}

	a, ok := graph["link example.com/fixture"]
	if !ok {
		t.Fatal("action graph has no link of example.com/fixture")
	}
	ev, ok := events["link example.com/fixture"]
	if !ok {
		t.Fatal("no link was recorded")
	}
	if !ev.Known {
		t.Error("link is not known")
	}
	if len(ev.Outputs) != 1 || ev.Outputs[0] != a.Target {
		t.Errorf("link: outputs %q, want [%q]", ev.Outputs, a.Target)
	}
	if ev.ActionID != a.ActionID {
		t.Errorf("link: action ID %q, want %q from the action graph", ev.ActionID, a.ActionID)
	}
}
