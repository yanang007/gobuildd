package cas

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/yanang007/gobuildd/cache"
)

// CacheAdapter addresses a single backend exclusively by output ID.
// All hints use the same storage.
type CacheAdapter struct {
	backend cache.Backend
}

// NewCacheAdapter exposes backend as a CAS.
func NewCacheAdapter(backend cache.Backend) *CacheAdapter {
	return &CacheAdapter{backend: backend}
}

func (a *CacheAdapter) Open(ctx context.Context, digest Digest, _ Hint) (io.ReadCloser, error) {
	id, err := cache.ParseOutputID(digest)
	if err != nil {
		return nil, err
	}
	results, err := a.backend.Get(ctx, []cache.GetItem{cache.ByOutput(id)})
	if err != nil {
		return nil, err
	}
	hit := results[0]
	if hit.Err != nil {
		return nil, hit.Err
	}
	if hit.Body == nil || !bytes.Equal(hit.Object.OutputID, digest) {
		hit.Close()
		return nil, errors.New("cas: missing body or mismatched output ID")
	}
	return hit.Body, nil
}

func (a *CacheAdapter) Put(ctx context.Context, digest Digest, size int64, body io.Reader, _ Hint) error {
	d, err := cache.NewDigest(digest, size)
	if err != nil {
		return err
	}
	if body == nil {
		return errors.New("cas: nil body")
	}
	item := cache.PutOutput(d, func() (io.ReadCloser, error) { return io.NopCloser(body), nil })
	errs, err := a.backend.Put(ctx, []cache.PutItem{item})
	if err != nil {
		return err
	}
	return errs[0]
}

func (a *CacheAdapter) Missing(ctx context.Context, digests []Digest, _ Hint) ([]Digest, error) {
	if len(digests) == 0 {
		return nil, nil
	}
	items := make([]cache.GetItem, len(digests))
	for i, d := range digests {
		id, err := cache.ParseOutputID(d)
		if err != nil {
			return nil, err
		}
		items[i] = cache.ByOutput(id).MetadataOnly()
	}
	results, err := a.backend.Get(ctx, items)
	if err != nil {
		return nil, err
	}
	var missing []Digest
	for i, result := range results {
		if errors.Is(result.Err, cache.ErrMiss) {
			missing = append(missing, digests[i])
		} else if result.Err != nil {
			return nil, result.Err
		}
	}
	return missing, nil
}
