package gocache_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/protocol/gocache"
)

func TestResolvePrivateDefaultsToUserCacheDir(t *testing.T) {
	base := t.TempDir()
	got, err := gocache.Resolve(gocache.ResolveOptions{
		UserCacheDir: func() (string, error) { return base, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(base, "gobuildd"); got != want {
		t.Fatalf("private default: got %q, want %q", got, want)
	}
}

// freshGOCACHE returns a fresh dir that holds go's README, as go leaves it
// after initializing a cache dir.
func freshGOCACHE(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte(gocache.README), 0o666); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResolveSharedUsesGoEnvGOCACHE(t *testing.T) {
	dir := freshGOCACHE(t)
	got, err := gocache.Resolve(gocache.ResolveOptions{
		Shared:       true,
		GoEnvGOCACHE: func() (string, error) { return dir, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != dir {
		t.Fatalf("shared default: got %q, want go env GOCACHE %q", got, dir)
	}
}

func TestResolveSharedFallsBackToGOCACHEEnvWhenGoFails(t *testing.T) {
	dir := freshGOCACHE(t)
	var logged []string
	got, err := gocache.Resolve(gocache.ResolveOptions{
		Shared:       true,
		GoEnvGOCACHE: func() (string, error) { return "", errors.New(`exec: "go": executable file not found`) },
		Getenv: func(k string) string {
			if k == "GOCACHE" {
				return dir
			}
			return ""
		},
		Logf: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != dir {
		t.Fatalf("fallback: got %q, want $GOCACHE %q", got, dir)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "fell back") {
		t.Fatalf("want one log line saying it fell back, got %q", logged)
	}
}

func TestResolveSharedFallsBackToUserGoBuildWithoutGOCACHE(t *testing.T) {
	base := t.TempDir()
	want := filepath.Join(base, "go-build")
	if err := os.MkdirAll(want, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(want, "README"), []byte(gocache.README), 0o666); err != nil {
		t.Fatal(err)
	}
	var logged int
	got, err := gocache.Resolve(gocache.ResolveOptions{
		Shared:       true,
		GoEnvGOCACHE: func() (string, error) { return "", errors.New("exit status 1") },
		Getenv:       func(string) string { return "" },
		UserCacheDir: func() (string, error) { return base, nil },
		Logf:         func(string, ...any) { logged++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != want || logged != 1 {
		t.Fatalf("fallback: got %q with %d log lines, want %q with one", got, logged, want)
	}
}

func TestResolveSharedDirOverridesGoEnv(t *testing.T) {
	dir := freshGOCACHE(t)
	got, err := gocache.Resolve(gocache.ResolveOptions{
		Dir:          dir,
		Shared:       true,
		GoEnvGOCACHE: func() (string, error) { return "off", nil },
	})
	if err != nil || got != dir {
		t.Fatalf("GOBUILDD_DIR should override go env GOCACHE: got %q, %v", got, err)
	}
}

func TestResolveSharedRejectsGOCACHEOff(t *testing.T) {
	_, err := gocache.Resolve(gocache.ResolveOptions{
		Shared:       true,
		GoEnvGOCACHE: func() (string, error) { return "off", nil },
	})
	if !errors.Is(err, gocache.ErrGOCACHEOff) {
		t.Fatalf("want ErrGOCACHEOff, got %v", err)
	}
}

func TestResolveSharedRequiresREADME(t *testing.T) {
	dir := t.TempDir() // exists, but go never initialized it
	_, err := gocache.Resolve(gocache.ResolveOptions{Dir: dir, Shared: true})
	if !errors.Is(err, gocache.ErrNoREADME) {
		t.Fatalf("want ErrNoREADME, got %v", err)
	}
	if !strings.Contains(err.Error(), "GOCACHE="+dir) {
		t.Fatalf("error should say how to initialize the dir, got %v", err)
	}
}
