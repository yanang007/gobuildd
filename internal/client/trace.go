package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/internal/tracing"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// Prog spans (ADR 0007) are named "{action} {target}"; each kind has its
// own GOBUILDD_TRACE_SKIP key.
type spanKind struct{ name, skipKey string }

var (
	spanSession = spanKind{"gocacheprog", "cache.session"}
	spanGetHit  = spanKind{"cache get", "cache.get.hit"}
	spanGetMiss = spanKind{"cache get", "cache.get.miss"}
	spanPut     = spanKind{"cache put", "cache.put"}
	spanUpload  = spanKind{"cache upload", "cache.upload"}
)

// Prog span attributes.
const (
	cacheResultAttr = "gobuildd.cache.result" // get: hit or miss
	backendAttr     = "gobuildd.backend"      // get hit: local or remote
	kindAttrKey     = "gobuildd.kind"
	sizeAttrKey     = "gobuildd.size"
	uploadAttrKey   = "gobuildd.upload"
	localOnlyAttr   = "gobuildd.local_only" // get and put: the session has no remote
	batchSizeAttr   = "gobuildd.batch_size"
	uploadedAttr    = "gobuildd.uploaded" // upload: objects stored
	skippedAttr     = "gobuildd.skipped"  // upload: objects whose kind was refused
	failedAttr      = "gobuildd.failed"   // upload: objects that failed

	// uploadFailedEvent is the upload span event of each failed object,
	// with the OTel semantic convention attribute for the error.
	uploadFailedEvent    = "upload failed"
	exceptionMessageAttr = "exception.message"
)

// tracer collects the spans of one prog session and spools them on close.
// A nil tracer records nothing, so the tracing-off path does no extra work.
type tracer struct {
	cfg     tracing.Config
	session tracing.Span
	ctx     trace.SpanContext // session span, or incoming parent when the session is skipped

	mu      sync.Mutex
	spans   []tracing.Span
	uploads map[trace.SpanID]uploadBatchSpan // started batches still awaiting their backend
	flushed bool                             // spans have been written; later ones are dropped
}

// newTracer starts the session under parent unless its skip key is set.
// An invalid parent disables recording.
func newTracer(cfg tracing.Config, parent trace.SpanContext) *tracer {
	if !parent.IsValid() {
		return nil
	}
	t := &tracer{cfg: cfg, ctx: parent, uploads: make(map[trace.SpanID]uploadBatchSpan)}
	if !cfg.Skip(spanSession.skipKey) {
		t.session = cfg.NewSpan(parent, spanSession.name)
		t.ctx = tracing.Context(t.session, parent.TraceFlags())
	}
	return t
}

// addEvent appends an event to the session span. A nil tracer is a no-op.
func (t *tracer) addEvent(name string, attrs ...tracing.Attr) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.session.Events = append(t.session.Events, tracing.Event{
		Time:  time.Now(),
		Name:  name,
		Attrs: attrs,
	})
}

// setAttr adds an attribute to the session span. A nil tracer is a no-op.
func (t *tracer) setAttr(a tracing.Attr) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.session.Attrs = append(t.session.Attrs, a)
}

// now returns the current time, or the zero time when t is nil, so callers
// time an operation only when tracing.
func (t *tracer) now() time.Time {
	if t == nil {
		return time.Time{}
	}
	return time.Now()
}

// newPutSpanID returns the span ID a put's span will have, generated when
// the put starts so the upload span can link to it. It is invalid when put
// spans are not recorded, so no link points to a missing span.
func (t *tracer) newPutSpanID() trace.SpanID {
	if t == nil || t.cfg.Skip(spanPut.skipKey) {
		return trace.SpanID{}
	}
	return tracing.NewSpanID()
}

// startGet reserves a span ID only if both possible outcomes are recorded.
func (t *tracer) startGet(ctx context.Context) (context.Context, trace.SpanID) {
	if t == nil {
		return ctx, trace.SpanID{}
	}
	if t.cfg.Skip(spanGetHit.skipKey) || t.cfg.Skip(spanGetMiss.skipKey) {
		return trace.ContextWithSpanContext(ctx, t.ctx), trace.SpanID{}
	}
	id := tracing.NewSpanID()
	return trace.ContextWithSpanContext(ctx, t.ctx.WithSpanID(id).WithRemote(false)), id
}

// recordID adds a finished child span unless its skip key is set.
func (t *tracer) recordID(k spanKind, id trace.SpanID, start time.Time, actionID []byte, status tracing.Status, attrs ...tracing.Attr) {
	if t == nil || t.cfg.Skip(k.skipKey) {
		return
	}
	s := t.cfg.NewSpan(t.ctx, k.name)
	if id.IsValid() {
		s.SpanID = id
	}
	s.Start, s.End = start, time.Now()
	s.Attrs = tracing.MergeAttrs(s.Attrs, append([]tracing.Attr{actionIDAttr(actionID)}, attrs...)...)
	s.Status = status
	t.add(s)
}

func (t *tracer) add(s tracing.Span) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.flushed {
		t.spans = append(t.spans, s)
	}
}

func actionIDAttr(actionID []byte) tracing.Attr {
	var id [32]byte
	copy(id[:], actionID)
	return tracing.Attr{Key: tracing.ActionIDAttr, Value: tracing.String(tracing.ActionIDString(id))}
}

type uploadBatchSpan struct {
	span    tracing.Span
	sent    []queued
	dropped int
}

// Register the batch before propagating its ID. Flush can then finish it
// even when a backend ignores cancellation and outlives the session.
func (t *tracer) startUpload(ctx context.Context, sent, dropped []queued) (context.Context, trace.SpanID) {
	if t == nil {
		return ctx, trace.SpanID{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.flushed || t.cfg.Skip(spanUpload.skipKey) {
		return trace.ContextWithSpanContext(ctx, t.ctx), trace.SpanID{}
	}
	s := t.cfg.NewSpan(t.ctx, spanUpload.name)
	for _, batch := range [][]queued{sent, dropped} {
		for _, q := range batch {
			if q.putSpan.IsValid() {
				s.Links = append(s.Links, tracing.Link{TraceID: s.TraceID, SpanID: q.putSpan})
			}
		}
	}
	t.uploads[s.SpanID] = uploadBatchSpan{span: s, sent: sent, dropped: len(dropped)}
	return trace.ContextWithSpanContext(ctx, tracing.Context(s, t.ctx.TraceFlags())), s.SpanID
}

func (t *tracer) finishUpload(id trace.SpanID, errs []error, drainErr error) {
	if !id.IsValid() {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if b, ok := t.uploads[id]; ok {
		t.spans = append(t.spans, b.end(errs, drainErr))
		delete(t.uploads, id)
	}
}

func (b uploadBatchSpan) end(errs []error, drainErr error) tracing.Span {
	s := b.span
	s.End = time.Now()
	skipped := int64(b.dropped)
	var uploaded, failed int64
	for i, q := range b.sent {
		err := drainErr
		if err == nil {
			err = errs[i]
		}
		var rej *backend.RejectedError
		switch {
		case err == nil:
			uploaded++
		case errors.As(err, &rej):
			skipped++
		default:
			failed++
			if s.Status.Code != tracing.StatusError {
				s.Status = tracing.Status{Code: tracing.StatusError, Message: err.Error()}
			}
			s.Events = append(s.Events, tracing.Event{Time: s.End, Name: uploadFailedEvent, Attrs: []tracing.Attr{
				actionIDAttr(q.ActionID), kindAttr(q.Object.Kind), sizeAttr(q.Object.Size),
				{Key: exceptionMessageAttr, Value: tracing.String(err.Error())},
			}})
		}
	}
	s.Attrs = tracing.MergeAttrs(s.Attrs,
		tracing.Attr{Key: batchSizeAttr, Value: tracing.Int(int64(len(b.sent) + b.dropped))},
		tracing.Attr{Key: uploadedAttr, Value: tracing.Int(uploaded)},
		tracing.Attr{Key: skippedAttr, Value: tracing.Int(skipped)},
		tracing.Attr{Key: failedAttr, Value: tracing.Int(failed)})
	return s
}

func kindAttr(k gocache.Kind) tracing.Attr {
	return tracing.Attr{Key: kindAttrKey, Value: tracing.String(string(k))}
}

func uploadAttr(result string) tracing.Attr {
	return tracing.Attr{Key: uploadAttrKey, Value: tracing.String(result)}
}

func sizeAttr(n int64) tracing.Attr {
	return tracing.Attr{Key: sizeAttrKey, Value: tracing.Int(n)}
}

// flush ends the session span and spools it with every child span. Failures
// are only warned about on errOut: tracing never changes prog's behaviour.
func (t *tracer) flush(errOut io.Writer) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.flushed = true
	spans := t.spans
	t.spans = nil
	for _, batch := range t.uploads {
		spans = append(spans, batch.end(nil, context.DeadlineExceeded))
	}
	t.uploads = nil
	t.mu.Unlock()
	sess := t.session
	sess.End = time.Now()
	if !t.cfg.Skip(spanSession.skipKey) {
		spans = append(spans, sess)
	}
	if err := t.cfg.Record(spans...); err != nil {
		fmt.Fprintf(errOut, "gobuildd trace: warning: writing prog spans: %v\n", err)
	}
}
