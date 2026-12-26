// Package remote is a backend that talks to a gobuildd server over HTTP.
// The wire format is defined in internal/wire.
//
// The API is unstable: it may change in any release.
package remote

import (
	"context"
	"net/http"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/internal/wire"
)

// Remote is a backend.Backend over a gobuildd server. The wire addresses
// actions only. Standalone output lookups and writes return ErrUnsupported
// per item without sending an HTTP request for those items.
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
func (r *Remote) Get(ctx context.Context, items []backend.GetItem) ([]backend.GetResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]backend.GetResult, len(items))
	var actionIDs [][]byte
	var positions []int
	for i, it := range items {
		if err := it.Validate(); err != nil {
			out[i].Err = err
			continue
		}
		id, ok := it.ActionID()
		if !ok {
			out[i].Err = backend.ErrUnsupported
			continue
		}
		actionIDs = append(actionIDs, id[:])
		positions = append(positions, i)
	}
	if len(positions) == 0 {
		return out, nil
	}
	req, err := wire.NewGetRequest(ctx, r.base, actionIDs)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	results, err := wire.ReadGetResponse(resp, actionIDs)
	if err != nil {
		return nil, err
	}
	for j, i := range positions {
		out[i] = results[j]
		if !items[i].WantsBody() {
			// Closing a wire body drops its reference without advancing
			// the stream. Later reads will skip its part in order.
			out[i].Close()
			out[i].Body = nil
		}
	}
	return out, nil
}

// Put first commits references and opens only the remaining items, in order.
// A bind without a body returns ErrMiss if the server requires content, or
// ErrUnsupported if the peer does not implement reference commits.
func (r *Remote) Put(ctx context.Context, items []backend.PutItem) ([]error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]error, len(items))
	var actions []backend.PutItem
	var positions []int
	for i, it := range items {
		if err := it.Validate(); err != nil {
			out[i] = err
			continue
		}
		if _, ok := it.ActionID(); !ok {
			out[i] = backend.ErrUnsupported
			continue
		}
		actions = append(actions, it)
		positions = append(positions, i)
	}
	if len(actions) == 0 {
		return out, nil
	}
	results, err := r.putActions(ctx, actions)
	if len(actions) == len(items) {
		return results, err
	}
	for j, i := range positions {
		if results == nil {
			out[i] = err
		} else {
			out[i] = results[j]
		}
	}
	return out, err
}

func (r *Remote) putActions(ctx context.Context, items []backend.PutItem) ([]error, error) {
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
	errs := make([]error, len(items))
	var missing []backend.PutItem
	var indices []int
	for i, item := range items {
		switch {
		case refs != nil && refs[i].Result != wire.ResultNeedBody:
			errs[i] = refs[i].Err()
		case item.HasBody():
			missing = append(missing, item)
			indices = append(indices, i)
		case refs == nil:
			errs[i] = backend.ErrUnsupported // legacy peer without batch-ref
		default:
			errs[i] = backend.ErrMiss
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
