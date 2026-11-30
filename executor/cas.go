package executor

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// CAS is a content-addressed blob store on disk: a blob lives at a path
// derived from its digest, so an upload of the same content is idempotent.
// It is the server's scratch store for inputs that are not in the host
// GOCACHE (ADR 0010). It is safe for concurrent use.
//
// A blob with hex digest "ab…" lives at "<dir>/<digest>". The store is flat:
// scratch holds recent builds' inputs, not a whole cache.
//
// With a size limit, storing a blob evicts the least recently used blobs
// until the total fits. Use is a lookup or a store; the order survives a
// restart through file modification times. Eviction only unlinks a blob, so
// an action that has hard-linked or copied it keeps its own file.
type CAS struct {
	dir   string
	limit int64 // total bytes; 0 means no limit

	mu    sync.Mutex
	blobs map[string]*casEntry // hex digest -> entry
	size  int64
	clock int64 // logical time of the last use
}

type casEntry struct {
	size int64
	used int64
}

// OpenCAS opens or creates a scratch CAS rooted at dir with no size limit.
func OpenCAS(dir string) (*CAS, error) { return OpenCASLimit(dir, 0) }

// OpenCASLimit opens or creates a scratch CAS rooted at dir that keeps at
// most limit bytes (0 for no limit). It indexes the blobs already in dir,
// oldest modification time first, and removes leftover temporary files.
func OpenCASLimit(dir string, limit int64) (*CAS, error) {
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, err
	}
	c := &CAS{dir: dir, limit: limit, blobs: map[string]*casEntry{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type found struct {
		name  string
		size  int64
		mtime time.Time
	}
	var all []found
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if _, err := DecodeDigest(e.Name()); err != nil {
			os.Remove(filepath.Join(dir, e.Name())) // an interrupted Put
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		all = append(all, found{e.Name(), info.Size(), info.ModTime()})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].mtime.Before(all[j].mtime) })
	for _, f := range all {
		c.clock++
		c.blobs[f.name] = &casEntry{size: f.size, used: c.clock}
		c.size += f.size
	}
	c.mu.Lock()
	c.evictLocked("")
	c.mu.Unlock()
	return c, nil
}

// Dir returns the CAS root.
func (c *CAS) Dir() string { return c.dir }

// Size returns the total bytes stored.
func (c *CAS) Size() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.size
}

// Path returns the absolute path of the blob with digest dg and whether it
// exists, and marks the blob as used.
func (c *CAS) Path(dg Digest) (string, bool) {
	key := EncodeDigest(dg)
	c.mu.Lock()
	e, ok := c.blobs[key]
	if ok {
		c.clock++
		e.used = c.clock
	}
	c.mu.Unlock()
	if !ok {
		return "", false
	}
	p := filepath.Join(c.dir, key)
	now := time.Now()
	os.Chtimes(p, now, now) // keeps the use order across a restart
	return p, true
}

// Has reports whether the CAS holds a blob with digest dg, and marks it as
// used.
func (c *CAS) Has(dg Digest) bool {
	_, ok := c.Path(dg)
	return ok
}

// Put stores the blob read from r under dg. It verifies the content hashes
// to dg: a mismatch stores nothing and returns an error. A blob already
// present is kept. Storing may evict least recently used blobs, never the
// one just stored.
func (c *CAS) Put(dg Digest, r io.Reader) error {
	if c.Has(dg) {
		_, _ = io.Copy(io.Discard, r)
		return nil
	}
	key := EncodeDigest(dg)
	dest := filepath.Join(c.dir, key)
	tmp, err := os.CreateTemp(c.dir, ".put-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	got, n, err := DigestReader(io.TeeReader(r, tmp))
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if !equalDigest(got, dg) {
		return fmt.Errorf("cas: content digest %s does not match %s", EncodeDigest(got), key)
	}
	if err := os.Rename(tmpName, dest); err != nil && !c.Has(dg) {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.blobs[key]; !ok {
		c.size += n
		c.clock++
		c.blobs[key] = &casEntry{size: n, used: c.clock}
	}
	c.evictLocked(key)
	return nil
}

// evictLocked removes least recently used blobs other than keep until the
// total fits the limit.
func (c *CAS) evictLocked(keep string) {
	if c.limit <= 0 || c.size <= c.limit {
		return
	}
	keys := make([]string, 0, len(c.blobs))
	for k := range c.blobs {
		if k != keep {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return c.blobs[keys[i]].used < c.blobs[keys[j]].used })
	for _, k := range keys {
		if c.size <= c.limit {
			return
		}
		if err := os.Remove(filepath.Join(c.dir, k)); err != nil && !os.IsNotExist(err) {
			continue // e.g. open on Windows; try again on the next store
		}
		c.size -= c.blobs[k].size
		delete(c.blobs, k)
	}
}

// equalDigest reports whether two digests are equal.
func equalDigest(a, b Digest) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
