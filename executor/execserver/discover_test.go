package execserver_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor/execserver"
)

// fakeRoot writes a fake GOROOT whose compile "binary" holds its version,
// for fakeProbe to read.
func fakeRoot(t *testing.T, root, version string) {
	t.Helper()
	dir := filepath.Join(root, "pkg", "tool", "linux_amd64")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compile"), []byte(version), 0o777); err != nil {
		t.Fatal(err)
	}
}

func fakeProbe(compile string) (string, error) {
	b, err := os.ReadFile(compile)
	return "compile version " + strings.TrimSpace(string(b)), err
}

func TestDiscoverFindsEveryDefaultLayout(t *testing.T) {
	home := t.TempDir()
	modcache := filepath.Join(home, "go", "pkg", "mod")
	local := filepath.Join(home, "AppData", "Local")
	fakeRoot(t, filepath.Join(home, ".local", "share", "mise", "installs", "go", "1.25.12"), "go1.25.12")
	fakeRoot(t, filepath.Join(local, "mise", "installs", "go", "1.24.13"), "go1.24.13")
	fakeRoot(t, filepath.Join(home, "sdk", "go1.26.11"), "go1.26.11")
	fakeRoot(t, filepath.Join(modcache, "golang.org", "toolchain@v0.0.1-go1.27.4.linux-amd64"), "go1.27.4")
	// Not a GOROOT for this host: no linux_amd64 tools.
	if err := os.MkdirAll(filepath.Join(home, "sdk", "go1.20", "pkg", "tool", "darwin_arm64"), 0o777); err != nil {
		t.Fatal(err)
	}

	patterns := execserver.DefaultPatterns(execserver.Layout{Home: home, LocalAppData: local, GOMODCACHE: modcache})
	found, errs := execserver.Discover(patterns, "linux", "amd64", fakeProbe)
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs)
	}
	var got []string
	for _, f := range found {
		got = append(got, f.Version)
	}
	want := "compile version go1.24.13,compile version go1.25.12,compile version go1.26.11,compile version go1.27.4"
	if strings.Join(got, ",") != want {
		t.Fatalf("versions = %v\nwant %s", got, want)
	}
}

func TestDiscoverResolvesDuplicatesDeterministically(t *testing.T) {
	// Discover reports resolved paths; the temp dir may not be one (macOS
	// /var is /private/var, Windows may give an 8.3 short name).
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(base, "a", "go")
	b := filepath.Join(base, "b", "go")
	fakeRoot(t, b, "go1.25.12")
	fakeRoot(t, a, "go1.25.12")
	for _, patterns := range [][]string{
		{filepath.Join(base, "*", "go")},
		{b, a},
	} {
		found, _ := execserver.Discover(patterns, "linux", "amd64", fakeProbe)
		if len(found) != 1 {
			t.Fatalf("found %d toolchains, want 1", len(found))
		}
		if !strings.HasPrefix(found[0].Compile, a) {
			t.Errorf("patterns %v chose %s, want the one under %s", patterns, found[0].Compile, a)
		}
	}
}

func TestDiscoverReportsAFailingProbe(t *testing.T) {
	root := filepath.Join(t.TempDir(), "go")
	fakeRoot(t, root, "go1.25.12")
	found, errs := execserver.Discover([]string{root}, "linux", "amd64", func(string) (string, error) {
		return "", os.ErrPermission
	})
	if len(found) != 0 || len(errs) != 1 {
		t.Fatalf("found %v errs %v, want no toolchain and one error", found, errs)
	}
}
