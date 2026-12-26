package disk_test

import (
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/internal/backendtest"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func newBackend(t *testing.T) *disk.Backend {
	t.Helper()
	b, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBackend(t *testing.T) {
	backendtest.Run(t, func(t *testing.T) cache.Backend { return newBackend(t) })
}

// A standalone file must be usable even when go wrote no action entry.
// After binding it, native GOCACHE lookups must resolve exactly that file.
func TestStandaloneFileAndNativeAction(t *testing.T) {
	b := newBackend(t)
	d := cache.Digest{OutputID: sha256.Sum256([]byte("hello")), Size: 5}
	a := cache.ActionID{1}
	put := func(item cache.PutItem) {
		t.Helper()
		errs, err := b.Put(t.Context(), []cache.PutItem{item})
		if err != nil || len(errs) != 1 || errs[0] != nil {
			t.Fatalf("Put = %v, %v", errs, err)
		}
	}
	put(cache.PutOutput(d, func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("hello")), nil }))
	files, err := filepath.Glob(filepath.Join(b.Dir(), "*", "*"))
	path := filepath.Join(b.Dir(), "2c", "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824-d")
	if err != nil || len(files) != 1 || files[0] != path || b.OutputFile(d.OutputID) != path {
		t.Fatalf("files = %v, %v; want only %s", files, err, path)
	}

	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	got, err := b.Get(t.Context(), []cache.GetItem{cache.ByOutput(d.OutputID).MetadataOnly()})
	if err != nil || got[0].Err != nil || got[0].Body != nil {
		t.Fatalf("metadata = %v, %v", got, err)
	}
	if fi, err := os.Stat(path); err != nil || time.Since(fi.ModTime()) > time.Minute {
		t.Fatalf("output access time was not refreshed: %v, %v", fi, err)
	}

	put(cache.BindAction(a, d))
	dir, err := gocache.Open(b.Dir())
	if err != nil {
		t.Fatal(err)
	}
	entry, file, err := dir.Lookup(a[:])
	if err != nil || file != path || entry.Size != 5 || entry.Time.IsZero() {
		t.Fatalf("native lookup = %+v, %q, %v", entry, file, err)
	}
	put(cache.BindAction(a, d))
	got, err = b.Get(t.Context(), []cache.GetItem{cache.ByAction(a).MetadataOnly()})
	if err != nil || got[0].Err != nil || !got[0].Object.Time.Equal(entry.Time) {
		t.Fatalf("action timestamp changed: %v, %v", got, err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got, err = b.Get(t.Context(), []cache.GetItem{cache.ByAction(a), cache.ByAction(a).MetadataOnly(), cache.ByOutput(d.OutputID)})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if !errors.Is(r.Err, cache.ErrMiss) || r.Body != nil {
			t.Errorf("after go trim: %+v", r)
		}
	}
}

func TestReadNativeOutputAndRejectTruncatedBinding(t *testing.T) {
	b := newBackend(t)
	dir, err := gocache.Open(b.Dir())
	if err != nil {
		t.Fatal(err)
	}
	id := cache.ActionID{1}
	d := cache.Digest{OutputID: sha256.Sum256([]byte("native")), Size: 6}
	if err := dir.Put(id[:], d.OutputID[:], d.Size, strings.NewReader("native")); err != nil {
		t.Fatal(err)
	}
	got, err := b.Get(t.Context(), []cache.GetItem{cache.ByOutput(d.OutputID)})
	if err != nil || got[0].Err != nil {
		t.Fatalf("Get = %v, %v", got, err)
	}
	data, err := io.ReadAll(got[0].Body)
	got[0].Close()
	if err != nil || string(data) != "native" {
		t.Fatalf("read = %q, %v", data, err)
	}
	if err := os.Truncate(b.OutputFile(d.OutputID), 1); err != nil {
		t.Fatal(err)
	}
	errs, err := b.Put(t.Context(), []cache.PutItem{cache.BindAction(cache.ActionID{2}, d)})
	if err != nil || !errors.Is(errs[0], cache.ErrMiss) {
		t.Fatalf("Bind = %v, %v", errs, err)
	}
	got, err = b.Get(t.Context(), []cache.GetItem{cache.ByAction(id)})
	if err != nil || !errors.Is(got[0].Err, cache.ErrMiss) {
		t.Fatalf("truncated = %v, %v", got, err)
	}
}

func TestPutVerificationError(t *testing.T) {
	b := newBackend(t)
	d := cache.Digest{OutputID: sha256.Sum256([]byte("genuine")), Size: 7}
	errs, err := b.Put(t.Context(), []cache.PutItem{cache.PutOutput(d, func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("forgery")), nil })})
	if err != nil || !errors.Is(errs[0], disk.ErrVerify) {
		t.Fatalf("Put = %v, %v", errs, err)
	}
}

func TestBackendWithCapacity(t *testing.T) {
	backendtest.Run(t, func(t *testing.T) cache.Backend { return capped(t, t.TempDir(), 1<<20) })
}
