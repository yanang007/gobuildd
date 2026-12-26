// Package cas stores executor blobs by SHA-256 digest.
// Its API is unstable and may change in any release.
package cas

import (
	"context"
	"io"

	"github.com/yanang007/gobuildd/cache"
)

// Digest is the SHA-256 of a blob, 32 bytes.
type Digest []byte

// Hint describes the intended use of a blob. It does not change its identity.
type Hint uint8

const (
	Unknown       Hint = iota
	Input              // input staged for an action
	Output             // raw output downloaded by the client
	CacheArtifact      // finalized artifact eligible for Go's cache
)

// ErrMiss reports that a store does not hold the requested digest.
var ErrMiss = cache.ErrMiss

// CAS is a content-addressed blob store safe for concurrent use.
type CAS interface {
	// Missing reports absent digests in request order, including repeats.
	Missing(ctx context.Context, digests []Digest, hint Hint) ([]Digest, error)
	// Open returns a stream the caller must close, or ErrMiss for an absent blob.
	Open(ctx context.Context, digest Digest, hint Hint) (io.ReadCloser, error)
	// Put stores one blob of exactly size bytes. The caller owns body.
	Put(ctx context.Context, digest Digest, size int64, body io.Reader, hint Hint) error
}
