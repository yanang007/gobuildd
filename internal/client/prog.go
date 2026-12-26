// Package client implements the GOCACHEPROG side of gobuildd: it speaks go's
// cache-program protocol over stdin/stdout and serves requests from a chain
// of a local GOCACHE-format directory followed by optional remote backends.
package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/trace"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/bundler"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/procx"
	"github.com/yanang007/gobuildd/internal/tracing"
	"github.com/yanang007/gobuildd/protocol/cacheprog"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// Options configures a prog session.
type Options struct {
	// WriteBufferBytes bounds buffered writes from each decoded put body.
	WriteBufferBytes int

	// Chain serves requests; its first backend is the local disk directory
	// and any further ones (the remote server) are uploaded to on put.
	Chain *chain.Chain
	Quiet bool // suppress the stats line on close

	// DispatchSpool, when set, is the dispatch spool of this go command:
	// Run creates it, and the stats line ends with the dispatch decisions
	// the go command's toolexec processes recorded in it (ADR 0010).
	DispatchSpool string

	// Skip lists the kinds that are stored locally but never uploaded
	// (ADR 0004).
	Skip gocache.Set

	// SkipCommands is the parsed GOBUILDD_SKIP_COMMANDS value. When the parent
	// process command line matches a rule, the session bypasses the remote
	// backend (local disk still serves both get and put). The zero value
	// skips nothing.
	SkipCommands envx.Rules[struct{}]

	// DrainTimeout bounds how long close waits for pending uploads; the ones
	// still running after it are dropped. Zero means DefaultDrainTimeout.
	DrainTimeout time.Duration

	// Upload sets how puts are batched into uploads. Zero fields take the
	// value from DefaultUpload.
	Upload bundler.Options
	// UploadTimeout bounds each batch upload. Zero means
	// DefaultUploadTimeout.
	UploadTimeout time.Duration

	// Trace and TraceParent turn on prog spans (ADR 0007): with a valid
	// TraceParent (TRACEPARENT), a session span is its child and every get
	// and put is a child span, spooled through Trace on close after the
	// upload drain. An invalid TraceParent records nothing.
	Trace       tracing.Config
	TraceParent trace.SpanContext
}

// Upload defaults: puts are uploaded in the background, batched so that a
// build's many small objects take few requests (ADR 0005). A put blocks
// only while the buffered uploads exceed BufferBytes (backpressure).
const (
	DefaultDrainTimeout  = 60 * time.Second
	DefaultUploadTimeout = 30 * time.Second
)

// DefaultUpload are the default batching limits.
var DefaultUpload = bundler.Options{
	MaxItems:    conf.DefaultBatchItems,
	MaxBytes:    conf.DefaultBatchBytes,
	Oversize:    8 << 20,
	MaxDelay:    10 * time.Millisecond,
	Concurrency: 4,
	BufferBytes: 64 << 20,
}

// withDefaults fills the zero fields of o from DefaultUpload.
func withDefaults(o bundler.Options) bundler.Options {
	d := DefaultUpload
	if o.MaxItems > 0 {
		d.MaxItems = o.MaxItems
	}
	if o.MaxBytes > 0 {
		d.MaxBytes = o.MaxBytes
	}
	if o.Oversize > 0 {
		d.Oversize = o.Oversize
	}
	if o.MaxDelay > 0 {
		d.MaxDelay = o.MaxDelay
	}
	if o.Concurrency > 0 {
		d.Concurrency = o.Concurrency
	}
	if o.BufferBytes > 0 {
		d.BufferBytes = o.BufferBytes
	}
	return d
}

type counters struct {
	get, hitLocal, hitRemote, miss, put, uploadOK, uploadFail atomic.Int64
	skip, rejected                                            atomic.Int64

	// per kind, indexed like gocache.All: objects not uploaded (skipped by
	// config or refused by a backend) and objects uploaded
	kindSkip, kindUpload [len(gocache.All)]atomic.Int64
}

// Run serves one go command's cache session until close or EOF on in.
func Run(ctx context.Context, in io.Reader, out, errOut io.Writer, opts Options) error {
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = DefaultDrainTimeout
	}
	if opts.UploadTimeout <= 0 {
		opts.UploadTimeout = DefaultUploadTimeout
	}
	s := &session{opts: opts, errOut: errOut, tr: newTracer(opts.Trace, opts.TraceParent)}
	if opts.DispatchSpool != "" {
		if err := dispatch.CreateSpool(opts.DispatchSpool); err != nil {
			s.opts.DispatchSpool = "" // no dispatch fields rather than wrong ones
		}
	}
	s.applySkipCommand()
	s.localOnly = s.opts.Chain.Len() < 2
	s.uploads = bundler.New(withDefaults(opts.Upload), func(q queued) int64 { return q.Digest.Size }, s.uploadBatch)
	defer func() {
		// Stops uploads left over when Serve failed; a no-op after drain.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		s.uploads.Close(ctx)
	}()
	// Requests made outside a get or upload span are children of the
	// session span.
	prog := cacheprog.Options{WriteBufferBytes: opts.WriteBufferBytes}
	err := prog.Serve(s.tr.withSpan(ctx, trace.SpanID{}), in, out, s)
	if err == nil && !s.closed {
		// EOF without close: still give pending uploads their chance.
		s.drain()
		s.tr.flush()
	}
	return err
}

// session implements cacheprog.Handler on top of the chain.
type session struct {
	opts   Options
	stats  counters
	closed bool // Close ran; set and read on Serve's goroutine only

	// localOnly is set when the session has no remote backend, because none
	// is configured or GOBUILDD_SKIP_COMMANDS matched. Get and put spans
	// then carry gobuildd.local_only, apart from their own result.
	localOnly bool

	errOut  io.Writer
	tr      *tracer // nil when not tracing
	uploads *bundler.Bundler[queued]

	// upMu guards the upload bookkeeping, so that uploads finishing after
	// a drain timeout no longer change the counters already reported.
	upMu       sync.Mutex
	pending    int64 // uploads queued or running, not yet finished
	dropped    bool  // drain timed out; late results are ignored
	loggedFail bool  // the first upload failure has been logged

	// refused holds the kinds a backend rejected this session; they are
	// no longer uploaded. Guarded by upMu.
	refused map[gocache.Kind]bool
}

// parentProcess reads the parent process. Tests replace it to simulate a
// specific parent command without spawning a real one.
var parentProcess = procx.Parent

// applySkipCommand checks the parent process command line against
// SkipCommands rules. When a rule matches, it replaces opts.Chain with a
// local-only chain so every get and put bypasses the remote backend.
// A failure to read the parent process is silent: no skip, and a tracing
// event is recorded on the session span when tracing is on.
func (s *session) applySkipCommand() {
	if len(s.opts.SkipCommands) == 0 {
		return
	}
	p, err := parentProcess()
	if err != nil {
		s.tr.addEvent("parentproc failed", tracing.Attr{Key: "exception.message", Value: tracing.String(err.Error())})
		return
	}
	rule, ok := s.opts.SkipCommands.Select(strings.Join(p.Command(runtime.GOOS), " "))
	if !ok {
		return
	}
	// Replace the chain with a local-only one.
	s.opts.Chain = chain.New(s.opts.Chain.Local())
	s.tr.setAttr(tracing.Attr{Key: "gobuildd.skip_command", Value: tracing.String(rule.Raw)})
}

// withLocalOnly returns attrs, plus gobuildd.local_only when the session
// has no remote backend.
func (s *session) withLocalOnly(attrs ...tracing.Attr) []tracing.Attr {
	if s.localOnly {
		attrs = append(attrs, tracing.Attr{Key: localOnlyAttr, Value: tracing.Bool(true)})
	}
	return attrs
}

func (s *session) Get(ctx context.Context, actionID []byte) (cacheprog.Entry, error) {
	s.stats.get.Add(1)
	start := s.tr.now()
	// The remote calls carry the get span as their parent. Its ID is chosen
	// before the result is known, so when only one of the hit and miss
	// spans is skipped the remote may name a parent that is not recorded.
	getSpan := s.tr.newSpanID(spanGetHit, spanGetMiss)
	ctx = s.tr.withSpan(ctx, getSpan)
	id, err := backend.ParseActionID(actionID)
	if err != nil {
		s.stats.miss.Add(1)
		return cacheprog.Entry{}, cacheprog.ErrMiss
	}
	hit := s.opts.Chain.Get(ctx, []backend.GetItem{backend.ByAction(id)})
	// Any backend failure degrades to a miss; go will compile and put. A
	// hit whose content could not land on local disk (e.g. a corrupted or
	// truncated download) is a miss too.
	f := s.opts.Chain.Fill(ctx, hit)[0]
	if f.Path == "" {
		s.stats.miss.Add(1)
		s.tr.recordID(spanGetMiss, getSpan, start, actionID, tracing.Status{}, s.withLocalOnly(tracing.Attr{Key: cacheResultAttr, Value: tracing.String("miss")})...)
		return cacheprog.Entry{}, cacheprog.ErrMiss
	}
	h := hit[0]
	from := "local"
	if h.Index == 0 {
		s.stats.hitLocal.Add(1)
	} else {
		s.stats.hitRemote.Add(1)
		from = "remote"
	}
	if s.tr != nil {
		s.tr.recordID(spanGetHit, getSpan, start, actionID, tracing.Status{}, s.withLocalOnly(tracing.Attr{Key: cacheResultAttr, Value: tracing.String("hit")},
			tracing.Attr{Key: backendAttr, Value: tracing.String(from)}, sizeAttr(h.Object.Size))...)
	}
	return cacheprog.Entry{OutputID: h.Object.OutputID, Size: h.Object.Size, Time: h.Object.Time, DiskPath: f.Path}, nil
}

func (s *session) Put(ctx context.Context, actionID, outputID []byte, size int64, body io.Reader) (string, error) {
	s.stats.put.Add(1)
	start := s.tr.now()
	putSpan := s.tr.newSpanID(spanPut)
	id, err := backend.ParseActionID(actionID)
	if err != nil {
		return "", err
	}
	d, err := backend.NewDigest(outputID, size)
	if err != nil {
		return "", err
	}
	// An existing output may be reused without reading the body. Classify
	// it first so that the upload policy applies to those puts too.
	head := gocache.NewHead(size)
	if err := head.Fill(body); err != nil {
		return "", err
	}
	kind := head.Kind()
	item := backend.PutAction(id, d, func() (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(bytes.NewReader(head.Bytes()), body)), nil
	}).WithKind(kind)
	path, err := s.opts.Chain.PutLocal(ctx, item)
	if err != nil {
		if s.tr != nil {
			s.tr.recordID(spanPut, putSpan, start, actionID, tracing.Status{Code: tracing.StatusError, Message: err.Error()}, sizeAttr(size))
		}
		return "", err
	}
	i := kind.Index()
	result := "queued"
	switch {
	case s.opts.Chain.Len() < 2:
		result = "local_only"
	case s.skips(kind):
		s.stats.skip.Add(1)
		s.stats.kindSkip[i].Add(1)
		result = "skipped"
	default:
		s.upload(ctx, queued{Stored: chain.Stored{ActionID: &id, Digest: d, Kind: kind, Path: path}, putSpan: putSpan})
	}
	if s.tr != nil {
		s.tr.recordID(spanPut, putSpan, start, actionID, tracing.Status{}, s.withLocalOnly(kindAttr(kind), sizeAttr(size), uploadAttr(result))...)
	}
	return path, nil
}

// skips reports whether objects of kind k are not uploaded, by config or
// because a backend refused that kind earlier in the session.
func (s *session) skips(k gocache.Kind) bool {
	if s.opts.Skip.Has(k) {
		return true
	}
	s.upMu.Lock()
	defer s.upMu.Unlock()
	return s.refused[k]
}

// Close drains pending uploads and prints the stats line. Serve calls it
// after every in-flight get and put has returned.
func (s *session) Close(context.Context) error {
	s.closed = true
	s.printStats(s.errOut, s.drain())
	s.tr.flush()
	return nil
}

// queued is an object in the upload queue with the span ID of the put that
// stored it, invalid when that put span is not recorded.
type queued struct {
	chain.Stored
	putSpan trace.SpanID
}

// upload queues a locally stored object for the remaining backends. It
// blocks only while the upload buffer is full. Failures are counted and
// logged once; they never fail the put.
func (s *session) upload(ctx context.Context, q queued) {
	if s.opts.Chain.Len() < 2 {
		return
	}
	s.upMu.Lock()
	s.pending++
	s.upMu.Unlock()
	if err := s.uploads.Add(ctx, q); err != nil {
		s.finishUpload(q.ActionID[:], q.Kind, err)
	}
}

// uploadBatch uploads one batch from the bundler, records each item and
// records one upload span for the request.
func (s *session) uploadBatch(ctx context.Context, batch []queued) {
	// A backend may have refused a kind while this batch waited; those
	// items are skipped instead of sent.
	var send, dropped []queued
	var stored []chain.Stored
	for _, q := range batch {
		if s.skips(q.Kind) {
			s.finishSkip(q.Kind)
			dropped = append(dropped, q)
			continue
		}
		send = append(send, q)
		stored = append(stored, q.Stored)
	}
	start := s.tr.now()
	// The bundler's context carries no span: the upload request is the
	// child of this batch's upload span.
	uploadSpan := s.tr.newSpanID(spanUpload)
	var errs []error
	if len(send) > 0 {
		ctx, cancel := context.WithTimeout(s.tr.withSpan(ctx, uploadSpan), s.opts.UploadTimeout)
		defer cancel()
		errs = s.opts.Chain.Upload(ctx, stored)
		for i, err := range errs {
			s.finishUpload(send[i].ActionID[:], send[i].Kind, err)
		}
	}
	s.tr.recordUpload(uploadSpan, start, send, errs, dropped)
}

// finishSkip records a queued upload dropped because its kind was refused.
func (s *session) finishSkip(k gocache.Kind) {
	s.upMu.Lock()
	defer s.upMu.Unlock()
	if s.dropped {
		return
	}
	s.pending--
	s.stats.skip.Add(1)
	s.stats.kindSkip[k.Index()].Add(1)
}

func (s *session) finishUpload(actionID []byte, k gocache.Kind, err error) {
	s.upMu.Lock()
	defer s.upMu.Unlock()
	if s.dropped {
		return // already counted as failed by drain
	}
	s.pending--
	if err == nil {
		s.stats.uploadOK.Add(1)
		s.stats.kindUpload[k.Index()].Add(1)
		return
	}
	var rej *backend.RejectedError
	if errors.As(err, &rej) {
		// A policy answer: skip the kind the backend named from now on.
		s.stats.skip.Add(1)
		s.stats.rejected.Add(1)
		s.stats.kindSkip[k.Index()].Add(1)
		if s.refused == nil {
			s.refused = map[gocache.Kind]bool{}
		}
		s.refused[rej.Kind] = true
		return
	}
	s.stats.uploadFail.Add(1)
	if !s.loggedFail {
		s.loggedFail = true
		slog.Warn("upload failed (further failures are only counted)", "action_id", fmt.Sprintf("%x", actionID), "err", err)
	}
}

// drain sends what is queued and waits up to DrainTimeout for pending
// uploads. Uploads still pending after that are cancelled, counted as
// failed and logged. It returns how long it waited.
func (s *session) drain() time.Duration {
	begin := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.DrainTimeout)
	defer cancel()
	if err := s.uploads.Close(ctx); err != nil {
		s.upMu.Lock()
		s.dropped = true
		n := s.pending
		s.stats.uploadFail.Add(n)
		s.upMu.Unlock()
		slog.Warn("upload drain timed out", "timeout", s.opts.DrainTimeout, "dropped", n)
	}
	return time.Since(begin)
}

func (s *session) printStats(w io.Writer, drain time.Duration) {
	if s.opts.Quiet {
		return
	}
	c := &s.stats
	var dispatched string
	if s.opts.DispatchSpool != "" {
		if sum, err := dispatch.ReadSpool(s.opts.DispatchSpool); err == nil {
			dispatched = " " + sum.String()
		}
	}
	fmt.Fprintf(w, "gobuildd: get=%d hit_local=%d hit_remote=%d miss=%d put=%d upload_ok=%d upload_fail=%d skip=%d rejected=%d drain=%dms upload_kinds(skipped/uploaded)=%s%s\n",
		c.get.Load(), c.hitLocal.Load(), c.hitRemote.Load(), c.miss.Load(), c.put.Load(),
		c.uploadOK.Load(), c.uploadFail.Load(), c.skip.Load(), c.rejected.Load(), drain.Milliseconds(), c.uploadKinds(), dispatched)
}

// uploadKinds formats, per kind, how many objects were not uploaded and
// how many were, as kind:skipped/uploaded, e.g. "index:120/0,archive:0/40",
// or "-" if there are none. skipped counts objects of that kind kept local
// by GOBUILDD_SKIP_KINDS or refused by the server; uploaded counts
// successful uploads. Failed uploads count in neither, only in
// upload_fail, so skipped+uploaded can be less than the kind's puts.
func (c *counters) uploadKinds() string {
	var parts []string
	for i, k := range gocache.All {
		skipped, uploaded := c.kindSkip[i].Load(), c.kindUpload[i].Load()
		if skipped+uploaded > 0 {
			parts = append(parts, fmt.Sprintf("%s:%d/%d", k, skipped, uploaded))
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}
