package tracecmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/envx"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// stubGoEnv replaces goEnvVar for the test with one that answers GOCACHE
// with a fresh directory and GOVERSION with version and err. It returns
// the environments that `go env GOVERSION` ran in, one per run.
func stubGoEnv(t *testing.T, version string, err error) *[][]string {
	t.Helper()
	gocache := t.TempDir()
	var runs [][]string
	orig := goEnvVar
	goEnvVar = func(environ []string, name string) (string, error) {
		switch name {
		case "GOCACHE":
			return gocache, nil
		case "GOVERSION":
			runs = append(runs, append([]string(nil), environ...))
			return version, err
		}
		t.Fatalf("unexpected go env %s", name)
		return "", nil
	}
	t.Cleanup(func() { goEnvVar = orig })
	return &runs
}

// goVersionEntries returns the values of every GoVersionEnv entry in env.
func goVersionEntries(env []string) []string {
	var vs []string
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, ptoolexec.GoVersionEnv) {
			vs = append(vs, v)
		}
	}
	return vs
}

func TestGoPresetSetsGoVersionWhenItInjectsToolexec(t *testing.T) {
	for _, inherited := range []string{"", ptoolexec.GoVersionEnv + "=go1.20"} {
		runs := stubGoEnv(t, "go1.27.5", nil)
		environ := cacheEnviron(t.TempDir())
		if inherited != "" {
			environ = append(environ, inherited)
		}
		var stderr bytes.Buffer
		env := goPreset(environ, fakeSelf(t), &stderr)

		if got := goVersionEntries(env); len(got) != 1 || got[0] != "go1.27.5" {
			t.Errorf("inherited %q: %s entries %q, want exactly one go1.27.5", inherited, ptoolexec.GoVersionEnv, got)
		}
		if len(*runs) != 1 {
			t.Fatalf("inherited %q: go env GOVERSION ran %d times, want once", inherited, len(*runs))
		}
		// It ran in the build's environment, with the injected -toolexec.
		if g, _ := envx.Lookup((*runs)[0], "GOFLAGS"); !hasToolexec(g) {
			t.Errorf("go env GOVERSION ran with GOFLAGS=%q, want the build's -toolexec", g)
		}
		if stderr.Len() > 0 && strings.Contains(stderr.String(), "GOVERSION") {
			t.Errorf("stderr %q, want no GOVERSION warning", stderr.String())
		}
	}
}

func TestGoPresetLeavesTheEnvironmentAloneForAUserToolexec(t *testing.T) {
	for _, inherited := range []string{"", ptoolexec.GoVersionEnv + "=go1.20"} {
		runs := stubGoEnv(t, "go1.27.5", nil)
		environ := append(cacheEnviron(t.TempDir()), "GOFLAGS=-toolexec=mine")
		if inherited != "" {
			environ = append(environ, inherited)
		}
		var stderr bytes.Buffer
		env := goPreset(environ, fakeSelf(t), &stderr)

		if len(*runs) != 0 {
			t.Errorf("inherited %q: go env GOVERSION ran %d times, want never", inherited, len(*runs))
		}
		got := goVersionEntries(env)
		switch {
		case inherited == "" && len(got) != 0:
			t.Errorf("%s set to %q, want it unset", ptoolexec.GoVersionEnv, got)
		case inherited != "" && (len(got) != 1 || got[0] != "go1.20"):
			t.Errorf("%s entries %q, want the inherited go1.20 only", ptoolexec.GoVersionEnv, got)
		}
	}
}

func TestGoPresetLeavesGoVersionUnsetWhenGoEnvFails(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		err     error
	}{
		{"error", "", errors.New("exit status 1")},
		{"empty output", "", nil},
	} {
		runs := stubGoEnv(t, tc.version, tc.err)
		environ := append(cacheEnviron(t.TempDir()), ptoolexec.GoVersionEnv+"=go1.20")
		var stderr bytes.Buffer
		env := goPreset(environ, fakeSelf(t), &stderr)

		if len(*runs) != 1 {
			t.Errorf("%s: go env GOVERSION ran %d times, want once", tc.name, len(*runs))
		}
		// Unset, not the inherited value, which may name another Go.
		if got := goVersionEntries(env); len(got) != 0 {
			t.Errorf("%s: %s=%q, want it unset", tc.name, ptoolexec.GoVersionEnv, got)
		}
		// The build still runs with the injected -toolexec.
		if g, _ := envx.Lookup(env, "GOFLAGS"); !hasToolexec(g) {
			t.Errorf("%s: GOFLAGS=%q, want the injected -toolexec", tc.name, g)
		}
		if !strings.Contains(stderr.String(), ptoolexec.GoVersionEnv) {
			t.Errorf("%s: stderr %q, want a warning naming %s", tc.name, stderr.String(), ptoolexec.GoVersionEnv)
		}
	}
}
