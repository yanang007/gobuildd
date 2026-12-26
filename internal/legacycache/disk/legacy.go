// Package disk adapts action-only callers during migration.
package disk

import (
	"context"
	"io"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/disk"
	legacy "github.com/yanang007/gobuildd/internal/legacycache"
)

var (
	ErrInvalidID = disk.ErrInvalidID
	ErrVerify    = disk.ErrVerify
)

type Cache struct{ *disk.Backend }

func New(dir string) (*Cache, error) {
	b, err := disk.New(dir)
	if err != nil {
		return nil, err
	}
	return &Cache{b}, nil
}

func (c *Cache) OutputFile(raw []byte) string {
	id, err := cache.ParseOutputID(raw)
	if err != nil {
		return ""
	}
	return c.Backend.OutputFile(id)
}

func (c *Cache) GetFile(ctx context.Context, raw []byte) (cache.Object, string, error) {
	id, err := cache.ParseActionID(raw)
	if err != nil {
		return cache.Object{}, "", cache.ErrMiss
	}
	r, err := c.Backend.Get(ctx, []cache.GetItem{cache.ByAction(id).MetadataOnly()})
	if err != nil {
		return cache.Object{}, "", err
	}
	return r[0].Object, c.OutputFile(r[0].Object.OutputID), r[0].Err
}

func (c *Cache) Get(ctx context.Context, ids [][]byte) ([]cache.GetResult, error) {
	items := make([]cache.GetItem, len(ids))
	for i, raw := range ids {
		if id, err := cache.ParseActionID(raw); err == nil {
			items[i] = cache.ByAction(id)
		}
	}
	return c.Backend.Get(ctx, items)
}

func (c *Cache) PutReader(ctx context.Context, id []byte, obj cache.Object, body io.Reader) error {
	errs, err := c.Put(ctx, []legacy.PutItem{{ActionID: id, Object: obj, Open: func() (io.ReadCloser, error) { return io.NopCloser(body), nil }}})
	if err != nil {
		return err
	}
	return errs[0]
}

func (c *Cache) Put(ctx context.Context, items []legacy.PutItem) ([]error, error) {
	batch := make([]cache.PutItem, len(items))
	for i, it := range items {
		action, err := cache.ParseActionID(it.ActionID)
		if err != nil {
			return nil, err
		}
		d, err := it.Object.Digest()
		if err != nil {
			return nil, err
		}
		batch[i] = cache.PutAction(action, d, it.Open).WithKind(it.Object.Kind)
	}
	return c.Backend.Put(ctx, batch)
}
