package tracing

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
)

// TracerProvider returns an OpenTelemetry TracerProvider that records into
// c's trace session. A span it starts is c.NewSpan of the span in ctx (or a
// new root with trace.WithNewRoot or without one), with the start options'
// time, kind, attributes and links. When it ends it is spooled with Record;
// a Record error goes to c.Warn. Every span is recorded, whatever the
// parent's sampled flag, as the in-house spans always were.
//
// It implements only the OTel API, over Span and the spool, so gobuildd
// links no OTel SDK (docs/research/otel-sdk-toolexec.md).
func (c Config) TracerProvider() trace.TracerProvider { return &provider{cfg: c} }

type provider struct {
	embedded.TracerProvider
	cfg Config
}

func (p *provider) Tracer(string, ...trace.TracerOption) trace.Tracer { return &tracer{p: p} }

type tracer struct {
	embedded.Tracer
	p *provider
}

func (t *tracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	sc := trace.NewSpanStartConfig(opts...)
	parent := trace.SpanContextFromContext(ctx)
	if sc.NewRoot() {
		parent = trace.SpanContext{}
	}
	s := t.p.cfg.NewSpan(parent, name)
	if ts := sc.Timestamp(); !ts.IsZero() {
		s.Start = ts
	}
	s.Kind = SpanKind(sc.SpanKind()) // the API numbers kinds as OTLP does
	s.Attrs = MergeAttrs(s.Attrs, attrsFromOTel(sc.Attributes())...)
	for _, l := range sc.Links() {
		s.Links = append(s.Links, linkFromOTel(l))
	}
	flags := trace.FlagsSampled
	if parent.IsValid() {
		flags = parent.TraceFlags()
	}
	sp := &span{p: t.p, sc: Context(s, flags), s: s}
	return trace.ContextWithSpan(ctx, sp), sp
}

// span is a recording span until End spools it.
type span struct {
	embedded.Span
	p  *provider
	sc trace.SpanContext

	mu    sync.Mutex
	s     Span
	ended bool
}

func (s *span) End(opts ...trace.SpanEndOption) {
	ec := trace.NewSpanEndConfig(opts...)
	end := ec.Timestamp()
	if end.IsZero() {
		end = time.Now()
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	s.s.End = end
	out := s.s
	s.mu.Unlock()
	if err := s.p.cfg.Record(out); err != nil && s.p.cfg.Warn != nil {
		fmt.Fprintf(s.p.cfg.Warn, "gobuildd trace: record span %q: %v\n", out.Name, err)
	}
}

// update runs f on the span unless it has ended.
func (s *span) update(f func(*Span)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		f(&s.s)
	}
}

func (s *span) AddEvent(name string, opts ...trace.EventOption) {
	ec := trace.NewEventConfig(opts...)
	at := ec.Timestamp()
	if at.IsZero() {
		at = time.Now()
	}
	s.update(func(sp *Span) {
		sp.Events = append(sp.Events, Event{Time: at, Name: name, Attrs: attrsFromOTel(ec.Attributes())})
	})
}

func (s *span) AddLink(l trace.Link) {
	s.update(func(sp *Span) { sp.Links = append(sp.Links, linkFromOTel(l)) })
}

func (s *span) IsRecording() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.ended
}

// RecordError adds an "exception" event, as the OTel semantic conventions
// name it.
func (s *span) RecordError(err error, opts ...trace.EventOption) {
	if err == nil {
		return
	}
	opts = append(opts, trace.WithAttributes(
		attribute.String("exception.type", fmt.Sprintf("%T", err)),
		attribute.String("exception.message", err.Error()),
	))
	s.AddEvent("exception", opts...)
}

func (s *span) SpanContext() trace.SpanContext { return s.sc }

// SetStatus follows the API: Unset is ignored, Ok is final, and only Error
// keeps its description.
func (s *span) SetStatus(code codes.Code, description string) {
	s.update(func(sp *Span) {
		if sp.Status.Code == StatusOK {
			return
		}
		switch code {
		case codes.Error:
			sp.Status = Status{Code: StatusError, Message: description}
		case codes.Ok:
			sp.Status = Status{Code: StatusOK}
		}
	})
}

func (s *span) SetName(name string) {
	s.update(func(sp *Span) { sp.Name = name })
}

func (s *span) SetAttributes(kv ...attribute.KeyValue) {
	s.update(func(sp *Span) { sp.Attrs = MergeAttrs(sp.Attrs, attrsFromOTel(kv)...) })
}

func (s *span) TracerProvider() trace.TracerProvider { return s.p }

// attrsFromOTel converts OTel attributes; values other than scalars become
// their string form.
func attrsFromOTel(kvs []attribute.KeyValue) []Attr {
	out := make([]Attr, 0, len(kvs))
	for _, kv := range kvs {
		var v Value
		switch kv.Value.Type() {
		case attribute.INT64:
			v = Int(kv.Value.AsInt64())
		case attribute.FLOAT64:
			v = Double(kv.Value.AsFloat64())
		case attribute.BOOL:
			v = Bool(kv.Value.AsBool())
		default:
			v = String(kv.Value.Emit())
		}
		out = append(out, Attr{Key: string(kv.Key), Value: v})
	}
	return out
}

func linkFromOTel(l trace.Link) Link {
	return Link{TraceID: l.SpanContext.TraceID(), SpanID: l.SpanContext.SpanID(), Attrs: attrsFromOTel(l.Attributes)}
}
