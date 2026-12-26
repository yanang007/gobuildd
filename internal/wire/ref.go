package wire

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

const (
	pathRef        = "/cache/batch-ref"
	RouteRef       = "PUT " + pathRef
	ResultNeedBody = "need_body"
)

// A reference carries the same metadata as one multipart upload part.
type reference struct {
	ActionID string       `json:"actionID"`
	OutputID string       `json:"outputID"`
	Size     int64        `json:"size"`
	Kind     gocache.Kind `json:"kind,omitempty"`
}

// NewRefRequest never opens a body, even if the file is no longer local.
func NewRefRequest(ctx context.Context, base string, items []backend.PutItem) (*http.Request, error) {
	refs := make([]reference, len(items))
	for i, it := range items {
		action, _ := it.ActionID()
		d := it.Digest()
		refs[i] = reference{hex.EncodeToString(action[:]), hex.EncodeToString(d.OutputID[:]), d.Size, it.Kind()}
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint(base, pathRef), bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// ParseRefs applies the batch limits before committing any action entries.
func ParseRefs(r *http.Request, maxItems int, maxBytes int64) ([]PutPart, error) {
	var refs []reference
	limit := int64(maxItems)*512 + 2
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, badRequest("batch-ref: %v", err)
	}
	if int64(len(data)) > limit {
		return nil, &RequestError{http.StatusRequestEntityTooLarge, "reference metadata too large"}
	}
	if json.Unmarshal(data, &refs) != nil || refs == nil {
		return nil, badRequest("expected an array of references")
	}
	if len(refs) > maxItems {
		return nil, &RequestError{http.StatusRequestEntityTooLarge, "too many references"}
	}
	parts := make([]PutPart, len(refs))
	for i, ref := range refs {
		if ref.Size < 0 {
			return nil, badRequest("negative size")
		}
		if len(refs) > 1 && ref.Size > maxBytes {
			return nil, &RequestError{http.StatusRequestEntityTooLarge, "batch content exceeds limit"}
		}
		maxBytes -= ref.Size
		aid, aok := parseID(ref.ActionID)
		oid, ook := parseID(ref.OutputID)
		if !aok || !ook {
			parts[i].Err = fmt.Errorf("invalid reference ID")
			continue
		}
		if !ref.Kind.Known() {
			ref.Kind = ""
		}
		parts[i] = PutPart{ActionID: aid, Object: backend.Object{OutputID: oid, Size: ref.Size, Kind: ref.Kind}}
	}
	return parts, nil
}

// ReadRefResponse returns nil results for a peer without reference support.
func ReadRefResponse(resp *http.Response, n int) ([]PutResult, error) {
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, nil
	}
	if err := putStatus(resp); err != nil {
		return nil, err
	}
	var results []PutResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, int64(n)*4096+64)).Decode(&results); err != nil {
		return nil, fmt.Errorf("wire: bad reference response: %w", err)
	}
	if len(results) != n {
		return nil, fmt.Errorf("wire: got %d reference results, want %d", len(results), n)
	}
	return results, nil
}
