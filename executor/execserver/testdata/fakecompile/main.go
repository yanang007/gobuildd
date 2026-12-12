// Command fakecompile stands in for compile in executor tests.
//
// It answers -V=full with $FAKECOMPILE_VERSION, or a fake version. Run
// otherwise, it does what $FAKECOMPILE says, or else what the file
// "<executable>.mode" says, since the executor runs compile with only an
// allowlisted environment: "kill" kills itself with SIGKILL, "sleep" sleeps
// until it is killed without writing anything, "print-sleep" prints a line
// on stdout and then sleeps until it is killed, "crash" exits with status 3
// and no output, "record" writes a Record of its command line as JSON to
// the file $FAKECOMPILE_RECORD and then behaves as the default, anything
// else prints a compile error and exits with status 3. Before either sleep
// it creates the file $FAKECOMPILE_STARTED, when set, so a test can wait for
// the sleep instead of guessing its timing.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Record is what the "record" mode writes. A test decodes it with its own
// copy of these fields.
type Record struct {
	// Argv0 is os.Args[0] as the process received it.
	Argv0 string `json:"argv0"`
	// Args is os.Args[1:] exactly as the process received it.
	Args []string `json:"args"`
	// Files maps each "@path" argument of Args to the raw content of path,
	// read while the process runs, before the executor removes the file.
	Files map[string]string `json:"files"`
	// Expanded is Args expanded with toolexec.ExpandArgs in the format of
	// the Go that built fakecompile, as a real compile of that version reads
	// it; empty when ExpandErr is set.
	Expanded []string `json:"expanded"`
	// ExpandErr is the error ExpandArgs returned, if any.
	ExpandErr string `json:"expand_err,omitempty"`
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-V=full" {
		v := os.Getenv("FAKECOMPILE_VERSION")
		if v == "" {
			v = "compile version go0.0.0-fake"
		}
		fmt.Println(v)
		return
	}
	switch mode() {
	case "kill":
		killSelf()
	case "sleep":
		started()
		time.Sleep(time.Hour)
	case "print-sleep":
		fmt.Println("p.go:1:1: partial output")
		started()
		time.Sleep(time.Hour)
	case "crash":
		os.Exit(3) // no diagnostic, as a crash or a kill leaves it
	case "record":
		if err := record(); err != nil {
			fmt.Fprintln(os.Stderr, "fakecompile: record:", err)
			os.Exit(4)
		}
	}
	fmt.Println("p.go:1:1: fake compile error") // compile reports errors on stdout
	os.Exit(3)
}

// record writes a Record of os.Args to $FAKECOMPILE_RECORD.
func record() error {
	path := os.Getenv("FAKECOMPILE_RECORD")
	if path == "" {
		return fmt.Errorf("FAKECOMPILE_RECORD is not set")
	}
	r := Record{Argv0: os.Args[0], Args: os.Args[1:], Files: map[string]string{}}
	for _, a := range r.Args {
		if name, ok := strings.CutPrefix(a, "@"); ok {
			b, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			r.Files[a] = string(b)
		}
	}
	f, err := toolexec.ForGoVersion(runtime.Version())
	if err != nil {
		return err
	}
	if exp, err := toolexec.ExpandArgs(f, r.Args); err != nil {
		r.ExpandErr = err.Error()
	} else {
		r.Expanded = exp
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o666)
}

// started creates $FAKECOMPILE_STARTED, when set, after any output the mode
// writes before it sleeps.
func started() {
	if p := os.Getenv("FAKECOMPILE_STARTED"); p != "" {
		os.WriteFile(p, nil, 0o666)
	}
}

func mode() string {
	if m := os.Getenv("FAKECOMPILE"); m != "" {
		return m
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	b, _ := os.ReadFile(exe + ".mode")
	return strings.TrimSpace(string(b))
}
