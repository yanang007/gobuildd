package execserver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Prober returns the `-V=full` output of a compile binary.
type Prober func(compile string) (string, error)

// ProbeCompile runs compile -V=full.
func ProbeCompile(compile string) (string, error) {
	out, err := exec.Command(compile, "-V=full").Output()
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		return "", fmt.Errorf("empty -V=full output")
	}
	return v, nil
}

// Layout names the places to look for installed toolchains.
type Layout struct {
	Home         string // the user's home directory
	LocalAppData string // %LOCALAPPDATA% on Windows; empty elsewhere
	MiseData     string // $MISE_DATA_DIR, when set
	GOMODCACHE   string // the module cache, for GOTOOLCHAIN modules
}

// DefaultPatterns returns the GOROOT globs searched by default: mise
// installs, ~/sdk/go*, GOTOOLCHAIN modules in GOMODCACHE and /usr/local/go
// (ADR 0010). Patterns whose base directory is unknown are left out.
func DefaultPatterns(l Layout) []string {
	var ps []string
	add := func(base string, elem ...string) {
		if base != "" {
			ps = append(ps, filepath.Join(append([]string{base}, elem...)...))
		}
	}
	add(l.MiseData, "installs", "go", "*")
	add(l.Home, ".local", "share", "mise", "installs", "go", "*")
	add(l.LocalAppData, "mise", "installs", "go", "*")
	add(l.Home, "sdk", "go*")
	add(l.GOMODCACHE, "golang.org", "toolchain@v0.0.1-go*")
	ps = append(ps, filepath.FromSlash("/usr/local/go"))
	return ps
}

// Found is one discovered toolchain.
type Found struct {
	Version string // compile -V=full output, the match key
	Compile string // path of the compile binary
}

// Discover expands each GOROOT pattern, probes the compile of every match
// for the host platform, and returns one toolchain per version. When several
// GOROOTs give the same version, the one whose resolved path sorts first
// wins, so the choice does not depend on glob or directory order. A pattern
// that matches nothing is not an error; a compile that fails its probe is
// reported and skipped.
func Discover(patterns []string, hostOS, hostArch string, probe Prober) ([]Found, []error) {
	var roots []string
	seen := map[string]bool{}
	for _, pat := range patterns {
		matches, err := filepath.Glob(pat)
		if err != nil {
			return nil, []error{fmt.Errorf("bad pattern %q: %w", pat, err)}
		}
		for _, m := range matches {
			real, err := filepath.EvalSymlinks(m)
			if err != nil {
				continue
			}
			if !seen[real] {
				seen[real] = true
				roots = append(roots, real)
			}
		}
	}
	sort.Strings(roots)

	var errs []error
	byVersion := map[string]Found{}
	for _, root := range roots {
		compile := compilePath(root, hostOS, hostArch)
		if fi, err := os.Stat(compile); err != nil || fi.IsDir() {
			continue // not a GOROOT, or no tools for this host
		}
		v, err := probe(compile)
		if err != nil {
			errs = append(errs, fmt.Errorf("probe %s: %w", compile, err))
			continue
		}
		if _, dup := byVersion[v]; !dup {
			byVersion[v] = Found{Version: v, Compile: compile}
		}
	}
	found := make([]Found, 0, len(byVersion))
	for _, f := range byVersion {
		found = append(found, f)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Version < found[j].Version })
	return found, errs
}

// compilePath is the compile binary of the GOROOT root for a host platform.
func compilePath(root, hostOS, hostArch string) string {
	name := "compile"
	if hostOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(root, "pkg", "tool", hostOS+"_"+hostArch, name)
}
