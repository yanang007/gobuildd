package tracecmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/diagnostics"
)

// fakeSelf writes a stand-in gobuildd binary and returns its path.
func fakeSelf(t *testing.T) string {
	t.Helper()
	self := filepath.Join(t.TempDir(), "gobuildd")
	if runtime.GOOS == "windows" {
		self += ".exe"
	}
	if err := os.WriteFile(self, []byte("gobuildd binary"), 0o777); err != nil {
		t.Fatal(err)
	}
	return self
}

// testMaker returns the aliasMaker of the running OS with its cache dir in
// a temporary directory, and that directory.
func testMaker(t *testing.T) (aliasMaker, string) {
	t.Helper()
	base := t.TempDir()
	m := newAliasMaker(nil)
	m.cacheDir = func() (string, error) { return base, nil }
	return m, base
}

// aliasFile is the alias base name on the running OS.
func aliasFile() string {
	if runtime.GOOS == "windows" {
		return "compile.exe"
	}
	return "compile"
}

func TestAliasKeyHashesPathSizeAndMtime(t *testing.T) {
	now := time.Unix(1700000000, 5)
	k := aliasKey("/opt/gobuildd", 100, now)
	if k != aliasKey("/opt/gobuildd", 100, now) {
		t.Error("the key of the same binary changed")
	}
	for name, other := range map[string]string{
		"path":  aliasKey("/opt/gobuildd2", 100, now),
		"size":  aliasKey("/opt/gobuildd", 101, now),
		"mtime": aliasKey("/opt/gobuildd", 100, now.Add(time.Nanosecond)),
	} {
		if other == k {
			t.Errorf("a different %s gives the same key %s", name, k)
		}
	}
}

func TestAliasLivesUnderTheCacheDirAndRunsSelf(t *testing.T) {
	self := fakeSelf(t)
	m, base := testMaker(t)
	alias, err := m.make(self)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(self)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "gobuildd", "toolexec", aliasKey(self, fi.Size(), fi.ModTime()), aliasFile())
	if alias != want {
		t.Errorf("alias %s, want %s", alias, want)
	}
	if !filepath.IsAbs(alias) {
		t.Errorf("alias %s is not absolute", alias)
	}
	data, err := os.ReadFile(alias)
	if err != nil || string(data) != "gobuildd binary" {
		t.Errorf("alias content %q, %v; want the binary", data, err)
	}
	if runtime.GOOS != "windows" {
		if target, err := os.Readlink(alias); err != nil || target != self {
			t.Errorf("alias is not a symlink to %s: %q, %v", self, target, err)
		}
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(alias), ".*.tmp")); len(leftovers) != 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}
}

func TestAnUpgradedBinaryGetsANewAlias(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	old, err := m.make(self)
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(self, later, later); err != nil {
		t.Fatal(err)
	}
	new, err := m.make(self)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(new) == filepath.Dir(old) {
		t.Errorf("a new mtime reused the key dir %s", filepath.Dir(old))
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("the old alias was removed: %v", err)
	}
}

func TestAnExistingAliasIsReused(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	first, err := m.make(self)
	if err != nil {
		t.Fatal(err)
	}
	m.link = func(string, string) error { return errors.New("link called") }
	m.copy = nil
	m.rename = func(string, string) error { return errors.New("rename called") }
	second, err := m.make(self)
	if err != nil || second != first {
		t.Errorf("second make = %s, %v; want %s reused", second, err, first)
	}
}

func TestAFailedRenameReusesTheAliasAnotherProcessMade(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	m.rename = func(_, newpath string) error {
		// Another process won the race, and its alias is running.
		if err := os.WriteFile(newpath, []byte("other"), 0o777); err != nil {
			t.Fatal(err)
		}
		return errors.New("access is denied")
	}
	alias, err := m.make(self)
	if err != nil {
		t.Fatalf("make: %v", err)
	}
	if data, _ := os.ReadFile(alias); string(data) != "other" {
		t.Errorf("alias %q, want the other process's", data)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(alias), ".*.tmp")); len(leftovers) != 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}
}

func TestAFailedRenameWithoutAnAliasIsAnError(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	m.rename = func(string, string) error { return errors.New("rename failed") }
	if alias, err := m.make(self); err == nil {
		t.Errorf("make = %s, want an error", alias)
	}
}

func TestAFailedMkdirIsAnError(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	m.mkdirAll = func(string, os.FileMode) error { return errors.New("read-only file system") }
	m.link = func(string, string) error {
		t.Error("link called after a failed mkdir")
		return errors.New("link called")
	}
	if alias, err := m.make(self); err == nil {
		t.Errorf("make = %s, want an error", alias)
	}
}

func TestConcurrentCreationGivesEveryCallerAUsableAlias(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	const n = 32
	var wg sync.WaitGroup
	paths := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			paths[i], errs[i] = m.make(self)
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Errorf("caller %d: %v", i, errs[i])
			continue
		}
		if paths[i] != paths[0] {
			t.Errorf("caller %d got %s, caller 0 %s", i, paths[i], paths[0])
		}
	}
	if data, err := os.ReadFile(paths[0]); err != nil || string(data) != "gobuildd binary" {
		t.Errorf("alias content %q, %v; want the binary", data, err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(paths[0]), ".*.tmp")); len(leftovers) != 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}
}

func TestWindowsFallsBackToACopyWhenTheHardlinkFails(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	m.goos = "windows"
	m.link = func(string, string) error { return errors.New("not the same device") }
	m.copy = copyFile
	alias, err := m.make(self)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(alias) != "compile.exe" {
		t.Errorf("alias %s, want compile.exe", alias)
	}
	fi, err := os.Lstat(alias)
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("alias is not a regular file: %v, %v", fi, err)
	}
	if data, _ := os.ReadFile(alias); string(data) != "gobuildd binary" {
		t.Errorf("copy content %q, want the binary", data)
	}
}

func TestAFailedLinkWithoutACopyIsAnErrorAndLeavesNothing(t *testing.T) {
	self := fakeSelf(t)
	m, base := testMaker(t)
	m.link = func(string, string) error { return errors.New("no symlinks here") }
	m.copy = nil
	if alias, err := m.make(self); err == nil {
		t.Fatalf("make = %s, want an error", alias)
	}
	leftovers, _ := filepath.Glob(filepath.Join(base, "gobuildd", "toolexec", "*", "*"))
	if len(leftovers) != 0 {
		t.Errorf("files left: %v", leftovers)
	}
}

func TestToolexecPathFallsBackToSelfWithOneNote(t *testing.T) {
	self := fakeSelf(t)
	m, _ := testMaker(t)
	m.cacheDir = func() (string, error) { return "", errors.New("no cache dir\nat all") }
	var stderr bytes.Buffer
	defer diagnostics.Install(&stderr, "gobuildd trace: ")()
	if got := toolexecPath(self, m); got != self {
		t.Errorf("toolexec %s, want self %s", got, self)
	}
	out := stderr.String()
	if strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "gobuildd trace: level=WARN") || !strings.Contains(out, "long command lines may fail") {
		t.Errorf("stderr %q, want one note that long command lines may fail", out)
	}
}

func TestToolexecPathIsTheAliasWithoutANote(t *testing.T) {
	self := fakeSelf(t)
	m, base := testMaker(t)
	var stderr bytes.Buffer
	defer diagnostics.Install(&stderr, "gobuildd trace: ")()
	got := toolexecPath(self, m)
	if !strings.HasPrefix(got, base) || filepath.Base(got) != aliasFile() {
		t.Errorf("toolexec %s, want the alias under %s", got, base)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr %q, want nothing", stderr.String())
	}
}

func TestUserCacheDirReadsTheGivenEnvironment(t *testing.T) {
	for _, c := range []struct {
		goos    string
		environ []string
		want    string
		ok      bool
	}{
		{"linux", []string{"XDG_CACHE_HOME=/x", "HOME=/h"}, "/x", true},
		{"linux", []string{"HOME=/h"}, "/h/.cache", true},
		{"linux", []string{"XDG_CACHE_HOME=rel"}, "", false},
		{"linux", nil, "", false},
		{"darwin", []string{"HOME=/Users/a"}, "/Users/a/Library/Caches", true},
		{"windows", []string{`LOCALAPPDATA=C:\L`}, `C:\L`, true},
		{"windows", nil, "", false},
	} {
		got, err := userCacheDir(c.environ, c.goos)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%s %v: %q, %v; want %q, ok %v", c.goos, c.environ, got, err, c.want, c.ok)
		}
	}
}

// cacheEnviron is an environment whose user cache dir is under base on
// every OS, with what `go env GOCACHE` needs.
func cacheEnviron(base string) []string {
	env := []string{"XDG_CACHE_HOME=" + base, "HOME=" + base, "LOCALAPPDATA=" + base, "GOBUILDD_TRACE_FILE=t.jsonl"}
	for _, k := range []string{"PATH", "Path", "SystemRoot", "GOROOT", "USERPROFILE"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// cacheBase is the user cache dir that cacheEnviron(base) gives.
func cacheBase(base string) string {
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		return base + "/Library/Caches"
	}
	return base
}

func TestGoPresetInjectsToolexecThroughTheAlias(t *testing.T) {
	base := filepath.Join(t.TempDir(), "cache with spaces")
	var stderr bytes.Buffer
	defer diagnostics.Install(&stderr, "gobuildd trace: ")()
	// A binary that is not running: Windows cannot delete a hardlink
	// to a running one, such as the test binary.
	env := goPreset(cacheEnviron(base), fakeSelf(t), &stderr)
	goflags, _ := envx.Lookup(env, "GOFLAGS")
	dir := filepath.Join(cacheBase(base), "gobuildd", "toolexec")
	flags := splitQuoted(goflags)
	if len(flags) != 1 || !strings.HasPrefix(flags[0], "-toolexec=") {
		t.Fatalf("GOFLAGS=%q, want one -toolexec flag", goflags)
	}
	cmd := splitQuoted(strings.TrimPrefix(flags[0], "-toolexec="))
	if len(cmd) != 1 || !strings.HasPrefix(cmd[0], dir) || filepath.Base(cmd[0]) != aliasFile() {
		t.Errorf("-toolexec command %q, want only the alias path under %s", cmd, dir)
	}
	prog, _ := envx.Lookup(env, "GOCACHEPROG")
	if strings.Contains(prog, dir) {
		t.Errorf("GOCACHEPROG=%q runs the alias, want the real binary", prog)
	}
	if strings.Contains(stderr.String(), "long command lines") {
		t.Errorf("stderr %q, want no fallback note", stderr.String())
	}
}

func TestGoPresetMakesNoAliasForAUserToolexec(t *testing.T) {
	base := t.TempDir()
	for _, goflags := range []string{"-toolexec=mine", "'--toolexec=my wrapper'"} {
		var stderr bytes.Buffer
		env := goPreset(append(cacheEnviron(base), "GOFLAGS="+goflags), fakeSelf(t), &stderr)
		if got, _ := envx.Lookup(env, "GOFLAGS"); got != goflags {
			t.Errorf("GOFLAGS=%q became %q", goflags, got)
		}
		if _, err := os.Stat(filepath.Join(cacheBase(base), "gobuildd", "toolexec")); !os.IsNotExist(err) {
			t.Errorf("with GOFLAGS=%q an alias dir exists: %v", goflags, err)
		}
	}
}
