// Package cache defines the storage interface shared by every gobuildd
// cache backend (local disk, remote server, and future ones such as OSS).
//
// Every operation takes a batch. A caller with one object passes a batch of
// one.
//
// The API is unstable: it may change in any release.
package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/yanang007/gobuildd/protocol/gocache"
)

// ErrMiss reports that the backend does not hold the requested action or output.
var ErrMiss = errors.New("cache miss")

// ErrUnsupported reports that this backend does not support the item's operation.
var ErrUnsupported = errors.New("unsupported cache operation")

// ErrRejected reports that a backend declined to store an object because
// of its kind. It is a policy answer, not a failure. Errors carrying it are
// a *RejectedError; match them with errors.Is.
var ErrRejected = errors.New("kind rejected")

// ErrTooLarge reports that a backend refused a whole Put because the batch
// exceeds its limits. Like ErrRejected it is an answer from a working
// backend, not a sign that it is down; smaller batches would be accepted.
var ErrTooLarge = errors.New("batch exceeds the backend's limits")

// RejectedError is a per-item Put result when the backend does not accept
// objects of Kind.
type RejectedError struct {
	Kind gocache.Kind // as named by the backend; may be unknown to this build
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("kind %q rejected by backend", string(e.Kind))
}

func (e *RejectedError) Is(target error) bool { return target == ErrRejected }

// Object describes the output stored for one key.
type Object struct {
	OutputID []byte    // sha256 of the output content
	Size     int64     // output size in bytes
	Time     time.Time // action entry time, or output mtime for direct disk lookups

	// Kind is what the content is, when the caller classified it. Put may
	// pass it on (the remote backend declares it to the server); Get leaves
	// it empty.
	Kind gocache.Kind
}

// GetResult is the outcome of looking up one key.
type GetResult struct {
	Object Object
	// Body is nil on a miss, error or metadata-only hit.
	// Results may share a single stream. Read and close bodies in result
	// order. Reading a body after a later one was read can fail.
	Body io.ReadCloser
	Err  error // ErrMiss on a miss
}

// Close releases r's body, if any.
func (r GetResult) Close() error {
	if r.Body != nil {
		return r.Body.Close()
	}
	return nil
}

// Backend stores outputs by content hash and maps actions to outputs.
// Implementations are safe for concurrent use. A batch preserves result order
// but is not a transaction. Send dependent operations in separate calls.
// An unsupported key or operation returns ErrUnsupported for just that item.
type Backend interface {
	// Get returns one result per key in order. Even a metadata-only action
	// lookup misses if its output is unavailable. A request failure returns
	// a nil slice and a non-nil error.
	Get(ctx context.Context, items []GetItem) ([]GetResult, error)

	// Put verifies the size and SHA-256 of new content before publishing it.
	// Existing outputs can be reused. Replacing an action preserves its old
	// output and all other actions until eviction.
	//
	// Put opens bodies at most once each, in order, just before use. It
	// closes each body before opening the next. BindAction never opens a body
	// and returns ErrMiss if the backend lacks content of the given size.
	//
	// Put stores every item and returns one error per item, in order: nil
	// when stored, a *RejectedError when the backend refuses its kind, any
	// other error when storing it failed. A request failure also returns a
	// non-nil second result for the breaker. When some items already have
	// results, the slice still reports every outcome, including failures.
	// A nil slice means the request failure applies to all items.
	Put(ctx context.Context, items []PutItem) ([]error, error)
}
