// Package chain implements the cache flow shared by the client and the
// server over an ordered list of cache backends, one batch at a time:
//
//   - Get finds, for each key, the first backend that hits and records
//     its index.
//   - Fill writes content hits back to the backends before them,
//     [0, index), and returns their local paths.
//   - PutLocal stores an object go produced on local disk; Upload then
//     copies a batch of stored objects to every other backend, each of
//     which reads the local files on its own, concurrently.
//
// Index 0 is always a local GOCACHE-format directory, because go needs a disk
// path for every hit and every put.
//
// The API is unstable: it may change in any release.
package chain

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// Chain is an ordered list of backends whose first element is local disk.
type Chain struct {
	local    *disk.Backend
	backends []backend.Backend // backends[0] == local
}

// New returns a chain that looks in local first, then in rest, in order.
func New(local *disk.Backend, rest ...backend.Backend) *Chain {
	return &Chain{local: local, backends: append([]backend.Backend{local}, rest...)}
}

// Len reports the number of backends, including the local one.
func (c *Chain) Len() int { return len(c.backends) }

// Local returns the local disk backend, which is always backends[0].
func (c *Chain) Local() *disk.Backend { return c.local }

// Hit is the result of Get for one key.
type Hit struct {
	Err    error          // backend.ErrMiss if every backend missed
	Index  int            // index of the backend that hit; 0 is local
	Object backend.Object // object as recorded by that backend

	key  backend.GetItem
	body io.ReadCloser // remote content, consumed by Fill when requested
}

// Close releases the hit's content without filling it.
func (h Hit) Close() error {
	if h.body != nil {
		return h.body.Close()
	}
	return nil
}

// Get returns one hit per key, in order. Each backend is asked once for
// the remaining keys. Local hits need only metadata to locate the file.
// A later hit takes precedence over a failure. Without a hit, the last
// non-miss error is retained. Pass the hits to Fill, or close them, in order.
func (c *Chain) Get(ctx context.Context, items []backend.GetItem) []Hit {
	hits := make([]Hit, len(items))
	missing := make([]int, len(items))
	for i := range items {
		missing[i] = i
	}
	for b, next := range c.backends {
		if len(missing) == 0 {
			break
		}
		batch := make([]backend.GetItem, len(missing))
		for j, i := range missing {
			batch[j] = items[i]
			if b == 0 {
				batch[j] = batch[j].MetadataOnly()
			}
		}
		res, err := next.Get(ctx, batch)
		if err != nil {
			for _, i := range missing {
				hits[i].Err = err
			}
			if ctx.Err() != nil {
				break
			}
			continue
		}
		still := missing[:0]
		for j, i := range missing {
			r := res[j]
			if r.Err != nil {
				if hits[i].Err == nil || !errors.Is(r.Err, backend.ErrMiss) {
					hits[i].Err = r.Err
				}
				still = append(still, i)
				continue
			}
			hits[i] = Hit{Index: b, Object: r.Object, body: r.Body, key: items[i]}
		}
		missing = still
	}
	return hits
}

// Filled is the result of Fill for one hit.
type Filled struct {
	// Path is the local path of the content, empty when the hit was a miss
	// or could not be written locally, or only metadata was requested.
	Path string
	// Err reports a lookup or write failure. A non-empty Path is valid
	// even when a write-back to an intermediate backend failed.
	Err error
}

// Fill writes each hit back to the backends before it, [0, hit.Index), and
// returns where its content is on local disk. It consumes every hit, in
// order. The local write verifies size and sha256 against the output ID,
// so a corrupted download never reaches disk.
func (c *Chain) Fill(ctx context.Context, hits []Hit) []Filled {
	out := make([]Filled, len(hits))
	// back[b] lists the objects to write back to backend b.
	back := make([][]Stored, len(c.backends))
	for i, h := range hits {
		if h.Err != nil {
			out[i].Err = h.Err
			continue
		}
		d, err := h.Object.Digest()
		if id, ok := h.key.OutputID(); ok && err == nil && id != d.OutputID {
			err = disk.ErrVerify
		}
		if err != nil || !h.key.WantsBody() {
			h.Close()
			out[i].Err = err
			continue
		}
		if h.Index == 0 {
			out[i].Path = c.local.OutputFile(d.OutputID)
			continue
		}
		stored := Stored{Digest: d, Kind: h.Object.Kind, index: i}
		if action, ok := h.key.ActionID(); ok {
			stored.ActionID = &action
		}
		// Fill owns the body even when cancellation prevents Put from opening it.
		out[i].Path, out[i].Err = c.PutLocal(ctx, stored.item(func() (io.ReadCloser, error) {
			return io.NopCloser(h.body), nil
		}))
		h.Close()
		if out[i].Err != nil {
			continue
		}
		stored.Path = out[i].Path
		for b := 1; b < h.Index; b++ {
			back[b] = append(back[b], stored)
		}
	}
	for b, errs := range c.propagate(ctx, back) {
		for j, err := range errs {
			if err != nil {
				i := back[b][j].index
				out[i].Err = errors.Join(out[i].Err, err)
			}
		}
	}
	return out
}

// PutLocal writes one item to local disk and returns its native path.
func (c *Chain) PutLocal(ctx context.Context, item backend.PutItem) (string, error) {
	errs, err := c.local.Put(ctx, []backend.PutItem{item})
	if err != nil {
		return "", err
	}
	if errs[0] != nil {
		return "", errs[0]
	}
	return c.local.OutputFile(item.Digest().OutputID), nil
}

// Stored is an object already on local disk, as PutLocal or Fill left it.
type Stored struct {
	ActionID *backend.ActionID // nil for a standalone output
	Digest   backend.Digest
	Kind     gocache.Kind
	Path     string

	index int // position in the caller's batch, for Fill
}

func (s Stored) item(open func() (io.ReadCloser, error)) backend.PutItem {
	if s.ActionID == nil {
		return backend.PutOutput(s.Digest, open).WithKind(s.Kind)
	}
	return backend.PutAction(*s.ActionID, s.Digest, open).WithKind(s.Kind)
}

// Upload stores items, already on local disk, in every non-local backend
// concurrently, one batch per backend. It returns one error per item,
// joining what each backend answered for it; a backend whose whole call
// failed contributes that error to every item. A *backend.RejectedError
// in the join means a backend refused the item's kind.
func (c *Chain) Upload(ctx context.Context, items []Stored) []error {
	out := make([]error, len(items))
	if len(c.backends) < 2 || len(items) == 0 {
		return out
	}
	batches := make([][]Stored, len(c.backends))
	for b := 1; b < len(c.backends); b++ {
		batches[b] = items
	}
	for _, errs := range c.propagate(ctx, batches) {
		for i, err := range errs {
			if err != nil {
				out[i] = errors.Join(out[i], err)
			}
		}
	}
	return out
}

// propagate puts batches[b] into backend b, for every b > 0 with a
// non-empty batch, concurrently. Every item opens its local file only when
// the backend sends it, so a slow backend never stalls another. It returns
// one error per item of each batch.
func (c *Chain) propagate(ctx context.Context, batches [][]Stored) [][]error {
	out := make([][]error, len(batches))
	var wg sync.WaitGroup
	for b := 1; b < len(batches); b++ {
		if len(batches[b]) == 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[b] = putStored(ctx, c.backends[b], batches[b])
		}()
	}
	wg.Wait()
	return out
}

func putStored(ctx context.Context, b backend.Backend, items []Stored) []error {
	put := make([]backend.PutItem, len(items))
	for i, it := range items {
		put[i] = it.item(func() (io.ReadCloser, error) { return os.Open(it.Path) })
	}
	errs, err := b.Put(ctx, put)
	if err != nil && errs == nil {
		errs = make([]error, len(items))
		for i := range errs {
			errs[i] = err
		}
	}
	return errs
}
