package execserver

import (
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"sync"
)

// Toolchains maps a `compile -V=full` string to the compile binary that
// produces it. The key is exact, down to the patch release and any
// experiment suffix; it is the same string go hashes into the action ID
// (ADR 0010). The server runs only a compile it has registered, never a
// path the client names.
type Toolchains struct {
	mu   sync.RWMutex
	byID map[string]string // -V=full output -> compile path
}

// NewToolchains returns an empty registry.
func NewToolchains() *Toolchains {
	return &Toolchains{byID: map[string]string{}}
}

// Register probes compilePath with -V=full and records it under that key.
func (r *Toolchains) Register(compilePath string) error {
	if !isCompile(compilePath) {
		return fmt.Errorf("toolchain %q is not a compile tool", compilePath)
	}
	v, err := ProbeCompile(compilePath)
	if err != nil {
		return fmt.Errorf("probe %q: %w", compilePath, err)
	}
	return r.Add(v, compilePath)
}

// Add records compilePath under the -V=full key version. It rejects a tool
// whose base name is not "compile", so only a compiler is ever run. An
// existing entry for the same version is kept.
func (r *Toolchains) Add(version, compilePath string) error {
	if !isCompile(compilePath) {
		return fmt.Errorf("toolchain %q is not a compile tool", compilePath)
	}
	key := strings.TrimSpace(version)
	if key == "" {
		return fmt.Errorf("toolchain %q: empty version", compilePath)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byID[key]; !ok {
		r.byID[key] = compilePath
	}
	return nil
}

// Lookup returns the compile path for the given -V=full key and whether it
// is registered. The key is matched exactly.
func (r *Toolchains) Lookup(versionFull string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byID[strings.TrimSpace(versionFull)]
	return p, ok
}

// Len returns how many toolchains are registered.
func (r *Toolchains) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byID)
}

// Keys returns the registered -V=full keys, each mapped to its compile path.
// The returned map is a copy.
func (r *Toolchains) Keys() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]string, len(r.byID))
	maps.Copy(out, r.byID)
	return out
}

// isCompile reports whether path's base name is the compile tool, with or
// without a ".exe" suffix.
func isCompile(path string) bool {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); strings.EqualFold(ext, ".exe") {
		base = base[:len(base)-len(ext)]
	}
	return base == "compile"
}
