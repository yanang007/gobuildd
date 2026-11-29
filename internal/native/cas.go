package native

import (
	"container/list"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yanang007/gobuildd/executor"
)

// DefaultScratchLimit bounds the bytes held by blobs and pending uploads.
const DefaultScratchLimit int64 = 4 << 30

type scratchCAS struct {
	dir    string
	limit  int64
	mu     sync.Mutex
	used   int64 // includes reservations for writes in progress
	byHash map[string]*list.Element
	lru    list.List // least recently used at front
}

type entry struct {
	digest  executor.Digest
	readers int
}

func openScratch(dir string, limit int64) (*scratchCAS, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("scratch CAS limit must be positive")
	}
	c := &scratchCAS{dir: dir, limit: limit, byHash: make(map[string]*list.Element)}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var existing []os.FileInfo
	for _, file := range files {
		if !file.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(file.Name(), "upload-") {
			if err := os.Remove(filepath.Join(dir, file.Name())); err != nil {
				return nil, err
			}
			continue
		}
		info, err := file.Info()
		if err != nil {
			return nil, err
		}
		if (executor.Digest{Hash: info.Name(), Size: info.Size()}).Valid() {
			existing = append(existing, info)
		}
	}
	// Recover the on-disk blobs in modification order. ReadDir sorted any ties by name.
	slices.SortStableFunc(existing, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, info := range existing {
		d := executor.Digest{Hash: info.Name(), Size: info.Size()}
		c.add(d)
		c.used += d.Size
	}
	if err := c.reserve(0); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *scratchCAS) add(d executor.Digest) {
	c.byHash[d.Hash] = c.lru.PushBack(&entry{digest: d})
}

// reserve counts a write before its first byte reaches disk. A live reader
// holds its file until Close on all platforms, including Windows.
func (c *scratchCAS) reserve(size int64) error {
	if size > c.limit {
		return fmt.Errorf("blob of %d bytes exceeds scratch CAS limit %d", size, c.limit)
	}
	for item := c.lru.Front(); c.used > c.limit-size && item != nil; {
		next := item.Next()
		e := item.Value.(*entry)
		if e.readers == 0 {
			if err := os.Remove(filepath.Join(c.dir, e.digest.Hash)); err != nil && !os.IsNotExist(err) {
				return err
			}
			delete(c.byHash, e.digest.Hash)
			c.lru.Remove(item)
			c.used -= e.digest.Size
		}
		item = next
	}
	if c.used > c.limit-size {
		return fmt.Errorf("scratch CAS capacity in use")
	}
	c.used += size
	return nil
}

type scratchReader struct {
	*os.File
	cas *scratchCAS
	e   *entry
}

func (r *scratchReader) Close() error {
	r.cas.mu.Lock()
	defer r.cas.mu.Unlock()
	err := r.File.Close()
	r.e.readers--
	return err
}

func (c *scratchCAS) open(d executor.Digest) (io.ReadCloser, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item := c.byHash[d.Hash]
	if item == nil {
		return nil, os.ErrNotExist
	}
	e := item.Value.(*entry)
	if d != e.digest {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(filepath.Join(c.dir, d.Hash))
	if err != nil {
		if os.IsNotExist(err) {
			delete(c.byHash, d.Hash)
			c.lru.Remove(item)
			c.used -= d.Size
		}
		return nil, err
	}
	// Modification times restore recency after a process restart.
	now := time.Now()
	if err := os.Chtimes(f.Name(), now, now); err != nil {
		f.Close()
		return nil, err
	}
	c.lru.MoveToBack(item)
	e.readers++
	return &scratchReader{f, c, e}, nil
}

func (c *scratchCAS) upload(d executor.Digest, r io.Reader) error {
	if f, err := c.open(d); err == nil {
		defer f.Close()
		return d.Verify(io.Discard, r)
	} else if !os.IsNotExist(err) {
		return err
	}
	_, err := c.write(r, d.Size, &d)
	return err
}

func (c *scratchCAS) storeOutput(ctx context.Context, f *os.File) (executor.Digest, error) {
	info, err := f.Stat()
	if err != nil {
		return executor.Digest{}, err
	}
	return c.write(executor.WithContext(ctx, f), info.Size(), nil)
}

func (c *scratchCAS) write(r io.Reader, size int64, want *executor.Digest) (executor.Digest, error) {
	c.mu.Lock()
	err := c.reserve(size)
	c.mu.Unlock()
	if err != nil {
		return executor.Digest{}, err
	}
	// Keep the reservation until the temporary file is removed or renamed.
	reservation := size
	defer func() {
		c.mu.Lock()
		c.used -= reservation
		c.mu.Unlock()
	}()
	f, err := os.CreateTemp(c.dir, "upload-")
	if err != nil {
		return executor.Digest{}, err
	}
	defer os.Remove(f.Name())
	var d executor.Digest
	if want != nil {
		d = *want
		err = d.Verify(f, r)
	} else {
		d, err = executor.Copy(f, io.LimitReader(r, size))
		if err == nil && d.Size != size {
			err = io.ErrUnexpectedEOF
		}
	}
	closeErr := f.Close()
	if err != nil {
		return d, err
	}
	if closeErr != nil {
		return d, closeErr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if item := c.byHash[d.Hash]; item != nil {
		c.lru.MoveToBack(item)
		return d, nil
	}
	if err := os.Rename(f.Name(), filepath.Join(c.dir, d.Hash)); err != nil {
		return d, err
	}
	c.add(d)
	reservation = 0 // the committed blob now owns the reservation
	return d, nil
}
