// Package server implements the gobuildd HTTP cache API over a chain whose
// first backend is a GOCACHE-format directory. The wire format is defined in
// internal/wire.
package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache"
	"github.com/yanang007/gobuildd/reqtrace"
)

// Default batch limits, matching the client's defaults.
const (
	DefaultMaxBatchItems = conf.DefaultBatchItems
	DefaultMaxBatchBytes = conf.DefaultBatchBytes
)

// New returns the HTTP handler serving the batch routes of internal/wire
// from c.
func New(c *chain.Chain, opts ...Option) http.Handler {
	s := &server{chain: c, maxItems: DefaultMaxBatchItems, maxBytes: DefaultMaxBatchBytes}
	for _, o := range opts {
		o(s)
	}
	mux := http.NewServeMux()
	// Only /cache/* is guarded; other routes (e.g. /healthz, /metrics) are
	// deliberately left unauthenticated.
	reqtrace.Handle(mux, wire.RouteRef, wire.RequireToken(s.token, http.HandlerFunc(s.refs)))
	reqtrace.Handle(mux, wire.RouteGet, wire.RequireToken(s.token, http.HandlerFunc(s.get)))
	reqtrace.Handle(mux, wire.RoutePut, wire.RequireToken(s.token, http.HandlerFunc(s.put)))
	return mux
}

// Option configures New.
type Option func(*server)

// WithToken requires "Authorization: Bearer <token>" on /cache/* requests.
// An empty token disables authentication.
func WithToken(token string) Option {
	return func(s *server) { s.token = token }
}

// WithSkipKinds makes the server refuse put items of the kinds in skip
// (ADR 0004). Gets are not affected.
func WithSkipKinds(skip gocache.Set) Option {
	return func(s *server) { s.skip = skip }
}

// WithBatchLimits caps a batch PUT at maxItems items and maxBytes bytes of
// content; larger requests are refused with 413. A batch of one item may
// exceed maxBytes. Non-positive values keep the defaults.
func WithBatchLimits(maxItems int, maxBytes int64) Option {
	return func(s *server) {
		if maxItems > 0 {
			s.maxItems = maxItems
		}
		if maxBytes > 0 {
			s.maxBytes = maxBytes
		}
	}
}

type server struct {
	chain    *chain.Chain
	token    string      // empty means no authentication
	skip     gocache.Set // kinds refused on put
	maxItems int
	maxBytes int64
}

// Item is the outcome of one object of a batch request, as reported to an
// OnItem hook.
type Item struct {
	Op     string       // "get" or "put"
	Result string       // get: "hit" or "miss"; put: one of the wire.Result* values
	Kind   gocache.Kind // put only: the item's kind once known, else empty
	Bytes  int64        // content bytes sent (get hit) or stored (put)
}

// logf logs a server-side problem with a request, naming the node tag the
// request carries and the trace of its request span, when present:
// " (node_tag=x trace_id=y)". The request-span middleware puts the span
// in r's context; the suffix is built by reqtrace.LogSuffix, as the
// executor's is.
func logf(r *http.Request, format string, args ...any) {
	log.Print("gobuildd-server: " + fmt.Sprintf(format, args...) + reqtrace.LogSuffix(r.Context(), wire.NodeTagOf(r)))
}

type itemHookKey struct{}

// OnItem returns a copy of ctx that makes the handler call f once for each
// object of a request carried with that context, after the object is
// handled. When a request fails partway (a malformed or oversized part),
// the objects before it have been handled and stored, and are reported;
// the client sees the whole request fail.
func OnItem(ctx context.Context, f func(Item)) context.Context {
	return context.WithValue(ctx, itemHookKey{}, f)
}

func report(ctx context.Context, it Item) {
	if f, ok := ctx.Value(itemHookKey{}).(func(Item)); ok {
		f(it)
	}
}

func (s *server) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ids, err := wire.ParseGet(r)
	if err != nil {
		wire.WriteError(w, err)
		return
	}
	items := make([]cache.GetItem, len(ids))
	for i, id := range ids {
		items[i] = cache.ByAction(cache.ActionID(id))
	}
	hits := s.chain.Get(ctx, items)
	filled := s.chain.Fill(ctx, hits)
	var out []wire.GetHit
	for i, f := range filled {
		if f.Err != nil && f.Path != "" {
			logf(r, "fill %x: %v", ids[i], f.Err)
		}
		if f.Path == "" {
			report(ctx, Item{Op: "get", Result: "miss"})
			continue
		}
		path := f.Path
		out = append(out, wire.GetHit{
			Index:  i,
			Object: hits[i].Object,
			Open:   func() (io.ReadCloser, error) { return os.Open(path) },
		})
	}
	if err := wire.WriteGetResponse(w, ids, out); err != nil {
		// The response is already under way; cutting the connection makes
		// the client see a broken stream instead of a short success.
		logf(r, "batch-get: %v", err)
		panic(http.ErrAbortHandler)
	}
	for _, h := range out {
		report(ctx, Item{Op: "get", Result: "hit", Bytes: h.Object.Size})
	}
}

func (s *server) put(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr, err := wire.NewPutReader(r, s.maxItems, s.maxBytes)
	if err != nil {
		wire.WriteError(w, err)
		return
	}
	var batch putBatch
	for {
		part, err := pr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			wire.WriteError(w, err)
			return
		}
		res, path, reqErr := s.putItem(r, pr, part)
		if reqErr != nil {
			wire.WriteError(w, reqErr)
			return
		}
		batch.add(ctx, part, res, path, storedBytes(res, part))
	}
	s.finishPut(w, r, batch)
}

type putBatch struct {
	results []wire.PutResult
	stored  []chain.Stored
}

func (b *putBatch) add(ctx context.Context, part wire.PutPart, res wire.PutResult, path string, n int64) {
	report(ctx, Item{Op: "put", Result: res.Result, Kind: res.Kind, Bytes: n})
	if path != "" {
		d, _ := part.Object.Digest() // validated by wire
		b.stored = append(b.stored, chain.Stored{ActionID: (*cache.ActionID)(part.ActionID), Digest: d, Kind: res.Kind, Path: path})
	}
	if res.Result != wire.ResultSkipped {
		res.Kind = ""
	}
	b.results = append(b.results, res)
}

func (s *server) finishPut(w http.ResponseWriter, r *http.Request, batch putBatch) {
	ctx := r.Context()
	// Stored locally; a later backend in the chain failing is not the
	// client's problem.
	for i, err := range s.chain.Upload(ctx, batch.stored) {
		if err != nil {
			logf(r, "put %x: %v", *batch.stored[i].ActionID, err)
		}
	}
	wire.WritePutResults(w, batch.results)
}

func (s *server) refs(w http.ResponseWriter, r *http.Request) {
	parts, err := wire.ParseRefs(r, s.maxItems, s.maxBytes)
	if err != nil {
		wire.WriteError(w, err)
		return
	}
	var batch putBatch
	for _, part := range parts {
		res, path, _ := s.putItem(r, nil, part)
		batch.add(r.Context(), part, res, path, 0)
	}
	s.finishPut(w, r, batch)
}

// referenceHead checks the stored size and reads just enough to classify
// an output. Close it before binding so the file is free for concurrent trim.
func (s *server) referenceHead(ctx context.Context, obj cache.Object, head *gocache.Head) error {
	key := cache.ByOutput(cache.OutputID(obj.OutputID))
	results, err := s.chain.Local().Get(ctx, []cache.GetItem{key})
	if err != nil {
		return err
	}
	hit := results[0]
	defer hit.Close()
	if hit.Err != nil {
		return hit.Err
	}
	if hit.Object.Size != obj.Size {
		return cache.ErrMiss
	}
	return head.Fill(hit.Body)
}

func storedBytes(res wire.PutResult, part wire.PutPart) int64 {
	if res.Result == wire.ResultStored {
		return part.Object.Size
	}
	return 0
}

// putItem stores one part locally and returns its result and local path.
// A nil pr means a reference commit with no upload body.
// res.Kind is the item's kind once known. A non-nil error fails the whole
// request: the upload broke off or overran its declared sizes.
func (s *server) putItem(r *http.Request, pr *wire.PutReader, part wire.PutPart) (res wire.PutResult, path string, reqErr error) {
	ctx := r.Context()
	if part.Err != nil {
		return wire.PutResult{Result: wire.ResultRejected, Msg: part.Err.Error()}, "", nil
	}
	obj := part.Object
	// A declared kind is trusted for refusing without reading the body;
	// otherwise the body's first bytes decide.
	if obj.Kind != "" && s.skip.Has(obj.Kind) {
		return wire.PutResult{Result: wire.ResultSkipped, Kind: obj.Kind}, "", nil
	}
	head := gocache.NewHead(obj.Size)
	if pr == nil {
		if err := s.referenceHead(ctx, obj, head); err != nil {
			if errors.Is(err, cache.ErrMiss) {
				return wire.PutResult{Result: wire.ResultNeedBody}, "", nil
			}
			logf(r, "checking output %x: %v", obj.OutputID, err)
			return wire.PutResult{Result: wire.ResultError, Msg: "checking output failed"}, "", nil
		}
	} else if err := head.Fill(part.Body); err != nil {
		if re, ok := pr.BodyErr(err); ok {
			return res, "", re
		}
		// The part ended before its declared size.
		return wire.PutResult{Result: wire.ResultCorrupt, Msg: "content shorter than its size"}, "", nil
	}
	obj.Kind = head.Kind()
	if s.skip.Has(obj.Kind) {
		return wire.PutResult{Result: wire.ResultSkipped, Kind: obj.Kind}, "", nil
	}
	action := cache.ActionID(part.ActionID)
	d, _ := obj.Digest() // validated by wire
	item := cache.BindAction(action, d)
	if pr != nil {
		item = cache.PutAction(action, d, func() (io.ReadCloser, error) {
			return io.NopCloser(io.MultiReader(bytes.NewReader(head.Bytes()), part.Body)), nil
		})
	}
	path, err := s.chain.PutLocal(ctx, item.WithKind(obj.Kind))
	if pr == nil && errors.Is(err, cache.ErrMiss) {
		return wire.PutResult{Result: wire.ResultNeedBody}, "", nil
	}
	if err == nil {
		return wire.PutResult{Result: wire.ResultStored, Kind: obj.Kind}, path, nil
	}
	// The local write leaves nothing behind on failure.
	if pr != nil {
		if re, ok := pr.BodyErr(err); ok {
			return res, "", re
		}
	}
	switch {
	case errors.Is(err, disk.ErrVerify):
		return wire.PutResult{Result: wire.ResultCorrupt, Kind: obj.Kind, Msg: err.Error()}, "", nil
	case errors.Is(err, disk.ErrInvalidID):
		return wire.PutResult{Result: wire.ResultRejected, Kind: obj.Kind, Msg: err.Error()}, "", nil
	}
	logf(r, "put %x: %v", part.ActionID, err)
	return wire.PutResult{Result: wire.ResultError, Kind: obj.Kind, Msg: "storing object failed"}, "", nil
}
