// Package disk is a cache.Backend over a directory in go's native
// GOCACHE format, so the same directory can be shared with the go command
// itself. The format lives in protocol/gocache. Private directories can
// opt into least-recently-used eviction with WithCapacity.
//
// The API is unstable: it may change in any release.
package disk

import (
	"context"
	"errors"
	"os"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// Errors from Put that are the caller's fault rather than local I/O
// failures. Put wraps them, so test with errors.Is.
var (
	// ErrInvalidID reports an action or output ID of the wrong length.
	ErrInvalidID = gocache.ErrInvalidID
	// ErrVerify reports a body whose size or sha256 does not match the
	// object it claims to be. Nothing is stored.
	ErrVerify = gocache.ErrVerify
)

// Backend is a cache.Backend over a GOCACHE-format directory.
type Backend struct {
	dir      *gocache.Dir
	capacity *capacity
}

var _ cache.Backend = (*Backend)(nil)

// Option configures a disk backend.
type Option func(*options)

type options struct {
	limit            int64
	writeBufferBytes int
}

// WithWriteBuffer sets the maximum buffer size in bytes per new output.
// A nonpositive size disables buffering, the default.
func WithWriteBuffer(size int) Option {
	return func(o *options) { o.writeBufferBytes = size }
}

// New returns a Backend rooted at dir, creating the directory if missing.
func New(dir string, opts ...Option) (*Backend, error) {
	d, err := gocache.Open(dir)
	if err != nil {
		return nil, err
	}
	b := &Backend{dir: d}
	var cfg options
	for _, opt := range opts {
		opt(&cfg)
	}
	d.WriteBufferBytes = cfg.writeBufferBytes
	if cfg.limit > 0 {
		b.capacity, err = newCapacity(d, cfg.limit)
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

// Dir returns the absolute cache directory.
func (c *Backend) Dir() string { return c.dir.Path() }

// OutputFile returns the absolute path for id.
func (c *Backend) OutputFile(id cache.OutputID) string { return c.dir.OutputFile(id[:]) }

func (c *Backend) lookup(it cache.GetItem) (gocache.Entry, string, error) {
	if err := it.Validate(); err != nil {
		return gocache.Entry{}, "", err
	}
	if output, ok := it.OutputID(); ok {
		return c.dir.LookupOutput(output[:])
	}
	action, _ := it.ActionID()
	return c.dir.Lookup(action[:])
}

// Get implements cache.Backend. Each body is its own open file.
func (c *Backend) Get(ctx context.Context, items []cache.GetItem) ([]cache.GetResult, error) {
	results := make([]cache.GetResult, len(items))
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			for _, r := range results[:i] {
				r.Close()
			}
			return nil, err
		}
		entry, path, err := c.lookup(it)
		if err != nil {
			if errors.Is(err, gocache.ErrNotFound) {
				err = cache.ErrMiss
			}
			results[i].Err = err
			continue
		}
		if c.capacity != nil {
			c.capacity.touch(cache.OutputID(entry.OutputID))
		}
		results[i].Object = cache.Object{OutputID: entry.OutputID, Size: entry.Size, Time: entry.Time}
		if !it.WantsBody() {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				err = cache.ErrMiss
			}
			results[i] = cache.GetResult{Err: err}
			continue
		}
		results[i].Body = f
	}
	return results, nil
}

// Put implements cache.Backend.
func (c *Backend) Put(ctx context.Context, items []cache.PutItem) ([]error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	errs := make([]error, len(items))
	for i, it := range items {
		if c.capacity != nil {
			c.capacity.begin(it.Digest().OutputID)
		}
		errs[i] = c.put(ctx, it)
		if c.capacity != nil {
			c.capacity.finish(it.Digest(), errs[i])
		}
	}
	return errs, nil
}

func (c *Backend) put(ctx context.Context, it cache.PutItem) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := it.Validate(); err != nil {
		return err
	}
	d := it.Digest()
	action, mapped := it.ActionID()
	if !it.HasBody() {
		err := c.dir.Bind(action[:], d.OutputID[:], d.Size)
		if errors.Is(err, gocache.ErrNotFound) {
			return cache.ErrMiss
		}
		return err
	}
	body, err := it.Open()
	if err != nil {
		return err
	}
	defer body.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if mapped {
		return c.dir.Put(action[:], d.OutputID[:], d.Size, body)
	}
	return c.dir.PutOutput(d.OutputID[:], d.Size, body)
}
