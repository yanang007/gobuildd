// Package cache temporarily exposes the action-only interface during migration.
package cache

import (
	"context"
	"io"

	"github.com/yanang007/gobuildd/cache"
)

type Object = cache.Object
type GetResult = cache.GetResult
type RejectedError = cache.RejectedError

var (
	ErrMiss     = cache.ErrMiss
	ErrRejected = cache.ErrRejected
	ErrTooLarge = cache.ErrTooLarge
)

// PutItem is one object to store.
type PutItem struct {
	ActionID []byte
	Object   Object // OutputID and Size describe the content; Time is ignored

	// Open returns the content. Put calls it at most once per item, in
	// order, when it is about to send that item, and closes what it returns,
	// so a batch holds at most one item open at a time.
	Open func() (io.ReadCloser, error)
}

// Backend stores outputs keyed by action ID.
type Backend interface {
	// Get looks up every action ID and returns one result per ID, in order.
	// A non-nil error is a failure of the whole call; there are no results
	// then.
	Get(ctx context.Context, actionIDs [][]byte) ([]GetResult, error)

	// Put stores every item and returns one error per item, in order: nil
	// when stored, a *RejectedError when the backend refuses its kind, any
	// other error when storing it failed. A request failure also returns a
	// non-nil second result for the breaker. When some items already have
	// results, the slice still reports every outcome, including failures.
	// A nil slice means the request failure applies to all items.
	Put(ctx context.Context, items []PutItem) ([]error, error)
}
