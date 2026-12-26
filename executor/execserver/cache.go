package execserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/legacycache"
)

// archiveStore uses only the local backend. The real Go action ID arrives
// later in the cache put, which can reuse the same content by output ID.
type archiveStore struct {
	local cache.Backend
}

func archiveActionID(output executor.Digest) []byte {
	id := sha256.Sum256(append([]byte("gobuildd/exec/archive/v1:"), output...))
	return id[:]
}

func (s archiveStore) put(ctx context.Context, output executor.Digest, data []byte) error {
	errs, err := s.local.Put(ctx, []cache.PutItem{{
		ActionID: archiveActionID(output),
		Object:   cache.Object{OutputID: output, Size: int64(len(data))},
		Open: func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(data)), nil
		},
	}})
	if err != nil {
		return err
	}
	if len(errs) != 1 {
		return errors.New("missing archive put result")
	}
	return errs[0]
}

func (s archiveStore) open(ctx context.Context, output executor.Digest) (io.ReadCloser, error) {
	results, err := s.local.Get(ctx, [][]byte{archiveActionID(output)})
	if err != nil {
		return nil, err
	}
	if len(results) != 1 {
		return nil, errors.New("missing archive get result")
	}
	r := results[0]
	if r.Err != nil {
		return nil, r.Err
	}
	if r.Body == nil || !bytes.Equal(r.Object.OutputID, output) {
		r.Close()
		return nil, errors.New("invalid archive get result")
	}
	return r.Body, nil
}
