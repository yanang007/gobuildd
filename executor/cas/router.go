package cas

import (
	"context"
	"errors"
	"io"
	"reflect"
)

// Router shares finalized cache artifacts with a host cache while keeping
// uploads and raw outputs private to the scratch store.
type Router struct {
	host, scratch CAS
	shared        bool
}

// NewRouter pairs a host cache with private scratch storage. Reads check
// the host first except for Output. Only misses try the second store.
// A non-nil callback receives input bytes from "gocache" or "cas".
func NewRouter(host, scratch CAS, metrics MetricsFunc) *Router {
	shared := reflect.ValueOf(host).Comparable() && host == scratch
	if metrics != nil {
		host = NewMetricsWrapper(host, metrics, "gocache")
		scratch = NewMetricsWrapper(scratch, metrics, "cas")
	}
	return &Router{host: host, scratch: scratch, shared: shared}
}

func (r *Router) Put(ctx context.Context, d Digest, size int64, body io.Reader, hint Hint) error {
	target := r.scratch
	if hint == CacheArtifact {
		target = r.host
	}
	return target.Put(ctx, d, size, body, hint)
}

func (r *Router) stores(hint Hint) (CAS, CAS) {
	if hint == Output {
		return r.scratch, r.host
	}
	return r.host, r.scratch
}

func (r *Router) Open(ctx context.Context, d Digest, hint Hint) (io.ReadCloser, error) {
	first, second := r.stores(hint)
	body, err := first.Open(ctx, d, hint)
	if !r.shared && errors.Is(err, ErrMiss) {
		return second.Open(ctx, d, hint)
	}
	return body, err
}

func (r *Router) Missing(ctx context.Context, digests []Digest, hint Hint) ([]Digest, error) {
	first, second := r.stores(hint)
	missing, err := first.Missing(ctx, digests, hint)
	if err != nil || r.shared || len(missing) == 0 {
		return missing, err
	}
	return second.Missing(ctx, missing, hint)
}
