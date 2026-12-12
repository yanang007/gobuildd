package execserver_test

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// fakeRecord mirrors the Record that fakecompile's "record" mode writes.
type fakeRecord struct {
	Argv0     string            `json:"argv0"`
	Args      []string          `json:"args"`
	Files     map[string]string `json:"files"`
	Expanded  []string          `json:"expanded"`
	ExpandErr string            `json:"expand_err"`
}

func TestRunnerPassesALongCommandToCompileInAResponseFile(t *testing.T) {
	compile := buildFakeCompile(t)
	recordPath := filepath.Join(t.TempDir(), "record.json")
	rig := newFakeRigOpts(t, compile, "record", "", func(o *execserver.RunnerOptions) {
		o.Env = append(o.Env, "FAKECOMPILE_RECORD="+recordPath)
	})
	// -trimpath is the one flag whose value the executor's command model
	// leaves free (CheckCompileInRoot), so it carries both the characters the
	// response file must encode (spaces, quotes, backslashes and a newline)
	// and the padding that puts the command over the threshold. It is kept
	// away from the ends of the list, whose whitespace the format trims.
	trim := "dir with spaces/\"quoted\"/back\\slash\\\nsecond line=>;" +
		strings.Repeat("long/prefix/", 4000) + "=>"
	cmd := []string{"-o", "out/_pkg_.a", "-trimpath", trim, "src/0/p.go"}
	rig.action.Command = cmd
	// Exec picks the format from the Go version in the tool's build info, so
	// the test reads it from the fake compile the same way.
	info, err := buildinfo.ReadFile(compile)
	if err != nil {
		t.Fatal(err)
	}
	format, err := toolexec.ForGoVersion(info.GoVersion)
	if err != nil {
		t.Fatal(err)
	}
	if !toolexec.NeedsResponseFile(format, compile, append([]string{compile}, cmd...)) {
		t.Fatal("test command is not over the response file threshold")
	}

	res, err := rig.runner.Run(context.Background(), rig.action)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusCompileError || res.ExitCode != 3 {
		t.Fatalf("got %+v; want compile_error exit 3", res)
	}
	b, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	var rec fakeRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}

	if rec.Argv0 != compile {
		t.Errorf("argv0 %q; want %q", rec.Argv0, compile)
	}
	if len(rec.Args) != 1 || !strings.HasPrefix(rec.Args[0], "@") {
		t.Fatalf("compile got args %q; want a single @file", rec.Args)
	}
	content, ok := rec.Files[rec.Args[0]]
	if !ok {
		t.Fatalf("no content recorded for %s", rec.Args[0])
	}
	// The line format holds one escaped argument per line; the GCC format's
	// layout is checked by the round trip below.
	if format == toolexec.LineFormat {
		if n := strings.Count(content, "\n"); n != len(cmd) {
			t.Errorf("response file has %d lines; want one per argument, %d", n, len(cmd))
		}
		if want := `back\\slash\\\nsecond line`; !strings.Contains(content, want) {
			t.Errorf("response file does not hold the encoded argument %q", want)
		}
	}

	// Decode the file with the package's own expansion, both in compile and
	// here from a copy, since the executor removes the original.
	if rec.ExpandErr != "" || !slices.Equal(rec.Expanded, cmd) {
		t.Errorf("compile expanded %q (err %q); want the staged command", rec.Expanded, rec.ExpandErr)
	}
	copyPath := filepath.Join(t.TempDir(), "args")
	if err := os.WriteFile(copyPath, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
	got, err := toolexec.ExpandArgs(format, []string{"@" + copyPath})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, cmd) {
		t.Errorf("ExpandArgs decoded %q; want the staged command %q", got, cmd)
	}

	if _, err := os.Stat(rec.Args[0][1:]); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("response file %s still exists after Run (stat: %v)", rec.Args[0][1:], err)
	}
}
