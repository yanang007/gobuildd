// Package remote is a backend that talks to a gobuildd server over HTTP.
// The wire format is defined in internal/wire.
//
// The API is unstable: it may change in any release.
package remote

import (
	"context"
	"net/http"

	backend "github.com/yanang007/gobuildd/internal/legacycache"
	"github.com/yanang007/gobuildd/internal/wire"
)

// Remote is a backend.Backend over a gobuildd server.
type Remote struct {
	base   string
	client *http.Client
}

var _ backend.Backend = (*Remote)(nil)

// New returns a Remote for the server at baseURL (e.g. "http://host:8080").
// A nil client means http.DefaultClient. Per-request deadlines come from the
// context passed to Get and Put.
func New(baseURL string, client *http.Client) *Remote {
	if client == nil {
		client = http.DefaultClient
	}
	return &Remote{base: baseURL, client: client}
}

// Get implements backend.Backend with one batch-get request. A transport
// error or a bad response fails the whole call. The returned objects are
// what the server claims; callers that write them to disk must verify the
// content. The bodies share the response stream: read them in order.
func (r *Remote) Get(ctx context.Context, actionIDs [][]byte) ([]backend.GetResult, error) {
	req, err := wire.NewGetRequest(ctx, r.base, actionIDs)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	return wire.ReadGetResponse(resp, actionIDs)
}

// Put first commits references and opens only the remaining items, in order.
func (r *Remote) Put(ctx context.Context, items []backend.PutItem) ([]error, error) {
	req, err := wire.NewRefRequest(ctx, r.base, items)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	refs, err := wire.ReadRefResponse(resp, len(items))
	if err != nil {
		return nil, err
	}
	if refs == nil {
		return r.upload(ctx, items)
	}
	errs := make([]error, len(items))
	var missing []backend.PutItem
	var indices []int
	for i, ref := range refs {
		if ref.Result == wire.ResultNeedBody {
			missing = append(missing, items[i])
			indices = append(indices, i)
		} else {
			errs[i] = ref.Err()
		}
	}
	if len(missing) > 0 {
		results, err := r.upload(ctx, missing)
		if err != nil {
			if len(missing) == len(items) {
				return nil, err
			}
			// Preserve committed references and refusals while the breaker
			// still sees one failure for the failed multipart request.
			for _, i := range indices {
				errs[i] = err
			}
			return errs, err
		}
		for j, i := range indices {
			errs[i] = results[j]
		}
	}
	return errs, nil
}

func (r *Remote) upload(ctx context.Context, items []backend.PutItem) ([]error, error) {
	req, pb, err := wire.NewPutRequest(ctx, r.base, items)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	return wire.ReadPutResponse(resp, pb)
}
