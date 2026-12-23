// Package conf defines gobuildd settings shared by multiple commands.
package conf

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// CacheDirEnv is the environment shared by the client and the server that
// selects the cache dir. Both resolve it with gocache.Resolve (ADR 0003).
type CacheDirEnv struct {
	Dir    string    `env:"GOBUILDD_DIR" envDescription:"Cache directory. Defaults to the user cache or the shared GOCACHE."`
	Shared envx.Flag `env:"GOBUILDD_SHARE" envDescription:"Use an initialized host GOCACHE."`
	// GOCACHE is go's own variable, the shared-mode fallback when `go env
	// GOCACHE` fails.
	GOCACHE string `env:"GOCACHE"`
}

// Resolve replaces Dir with the resolved cache dir.
func (e *CacheDirEnv) Resolve() error {
	dir, err := gocache.Resolve(gocache.ResolveOptions{
		Dir:    e.Dir,
		Shared: bool(e.Shared),
		// Resolve reads only GOCACHE, already parsed here.
		Getenv: func(string) string { return e.GOCACHE },
	})
	e.Dir = dir
	return err
}

// Default limits shared by both sides of the upload protocol.
const (
	DefaultBatchBytes = 16 << 20
	DefaultBatchItems = 256
)

// BatchLimits is the environment shared by the client and the server that
// bounds one upload batch: the client's batching limits and the server's
// hard limits (ADR 0005).
type BatchLimits struct {
	BatchItems envx.Count `env:"GOBUILDD_UPLOAD_BATCH_ITEMS" envDescription:"Maximum objects per upload batch."`
	BatchBytes envx.Count `env:"GOBUILDD_UPLOAD_BATCH_BYTES" envDescription:"Maximum bytes per multi-object batch."`
}

// SkipKindsEnv is the environment shared by the client and the server that
// names the entry kinds a role skips; it defaults to index. Each role's
// Config documents what skipping means for it.
type SkipKindsEnv struct {
	SkipKinds KindSet `env:"GOBUILDD_SKIP_KINDS" envDescription:"Cache entry kinds to skip, comma separated."`
}

// DefaultSkipKinds is shared by both roles.
func DefaultSkipKinds() SkipKindsEnv {
	return SkipKindsEnv{SkipKinds: KindSet(gocache.SetOf(gocache.Index))}
}

// SessionEnv locates a session for warnings even when tracing is off.
type SessionEnv struct {
	SessionDir string `env:"GOBUILDD_TRACE_SESSION_DIR"`
	BaseDir    string `env:"GOBUILDD_TRACE_BASE_DIR"`
	Key        string `env:"GOBUILDD_TRACE_KEY"`
}

// DefaultBaseDir is the parent of sessions without an explicit base dir.
func DefaultBaseDir() string {
	return filepath.Join(os.TempDir(), "gobuildd-trace")
}

// DirFor locates both spans and warnings. An explicit directory takes
// precedence over a session key, which takes precedence over the trace ID.
func (e SessionEnv) DirFor(traceID [16]byte) string {
	if e.SessionDir != "" {
		return e.SessionDir
	}
	base := e.BaseDir
	if base == "" {
		base = DefaultBaseDir()
	}
	if e.Key != "" {
		h := sha256.Sum256([]byte("gobuildd trace session\x00" + e.Key))
		return filepath.Join(base, "key-"+hex.EncodeToString(h[:16]))
	}
	return filepath.Join(base, hex.EncodeToString(traceID[:]))
}

// KindSet is a GOBUILDD_SKIP_KINDS list: comma-separated kind names. "none"
// is the empty set and "all" is every kind, including other; neither
// combines with names.
type KindSet gocache.Set

// UnmarshalText parses text as a KindSet.
func (s *KindSet) UnmarshalText(text []byte) error {
	v := string(text)
	switch strings.TrimSpace(v) {
	case "none":
		*s = 0
		return nil
	case "all":
		*s = KindSet(gocache.SetOf(gocache.All[:]...))
		return nil
	}
	var set gocache.Set
	for _, name := range strings.Split(v, ",") {
		k := gocache.Kind(strings.TrimSpace(name))
		if !k.Known() {
			return fmt.Errorf("unknown kind %q, want none, all or a list of %s", k, kindNames())
		}
		set = set.With(k)
	}
	*s = KindSet(set)
	return nil
}

// kindNames lists every kind, for error messages.
func kindNames() string {
	parts := make([]string, len(gocache.All))
	for i, k := range gocache.All {
		parts[i] = string(k)
	}
	return strings.Join(parts, ", ")
}
