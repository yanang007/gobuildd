package client_test

import (
	"context"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/client"
	backend "github.com/yanang007/gobuildd/internal/legacycache"
)

// spanRemote is a remote backend that misses every get, accepts every put
// and records the span context of each call's context, which the HTTP
// transport would send as traceparent.
type spanRemote struct {
	mu   sync.Mutex
	gets []trace.SpanContext
	puts []trace.SpanContext
}

func (r *spanRemote) Get(ctx context.Context, ids [][]byte) ([]backend.GetResult, error) {
	r.mu.Lock()
	r.gets = append(r.gets, trace.SpanContextFromContext(ctx))
	r.mu.Unlock()
	return misses(ids), nil
}

func (r *spanRemote) Put(ctx context.Context, items []backend.PutItem) ([]error, error) {
	readAll(items)
	r.mu.Lock()
	r.puts = append(r.puts, trace.SpanContextFromContext(ctx))
	r.mu.Unlock()
	return make([]error, len(items)), nil
}

func (r *spanRemote) calls() (gets, puts []trace.SpanContext) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]trace.SpanContext(nil), r.gets...), append([]trace.SpanContext(nil), r.puts...)
}

func TestRemoteGetIsAChildOfTheGetSpan(t *testing.T) {
	remote := &spanRemote{}
	opts, dir := traced(t, client.Options{Chain: newChain(t, remote)})
	s := start(t, opts)
	if r := s.get(knownAction); r.Err != "" || r.DiskPath != "" {
		t.Fatalf("want a miss, got %+v", r)
	}
	s.close()

	misses := gets(spooled(t, dir), "miss")
	if len(misses) != 1 {
		t.Fatalf("want one miss span, got %v", misses)
	}
	m := misses[0]
	got, _ := remote.calls()
	if len(got) == 0 {
		t.Fatal("the remote was not asked")
	}
	for _, sc := range got {
		if !sc.IsValid() || sc.TraceID() != m.TraceID || sc.SpanID() != m.SpanID || !sc.IsSampled() {
			t.Errorf("remote get carried %v, want the miss span %s/%s", sc, m.TraceID, m.SpanID)
		}
	}
}

func TestRemoteUploadIsAChildOfTheUploadSpan(t *testing.T) {
	remote := &spanRemote{}
	opts, dir := traced(t, client.Options{Chain: newChain(t, remote)})
	s := start(t, opts)
	id := s.put("object")
	if r := s.read(); r.ID != id || r.Err != "" {
		t.Fatalf("put failed: %+v", r)
	}
	s.close()

	uploads := named(spooled(t, dir), "cache upload")
	if len(uploads) != 1 {
		t.Fatalf("want one upload span, got %v", uploads)
	}
	u := uploads[0]
	_, got := remote.calls()
	if len(got) != 1 {
		t.Fatalf("want one remote put, got %d", len(got))
	}
	if sc := got[0]; !sc.IsValid() || sc.TraceID() != u.TraceID || sc.SpanID() != u.SpanID {
		t.Errorf("remote put carried %v, want the upload span %s/%s", sc, u.TraceID, u.SpanID)
	}
}

func TestSkippedGetSpansFallBackToTheSessionSpan(t *testing.T) {
	remote := &spanRemote{}
	opts, dir := traced(t, client.Options{Chain: newChain(t, remote)}, "cache.get.hit,cache.get.miss")
	s := start(t, opts)
	s.get(knownAction)
	s.close()

	sessions := named(spooled(t, dir), "gocacheprog")
	if len(sessions) != 1 {
		t.Fatalf("want one session span, got %v", sessions)
	}
	got, _ := remote.calls()
	for _, sc := range got {
		if sc.SpanID() != sessions[0].SpanID {
			t.Errorf("remote get carried %v, want the session span %s", sc, sessions[0].SpanID)
		}
	}
}

func TestWithoutTracingRemoteCallsCarryNoSpan(t *testing.T) {
	remote := &spanRemote{}
	s := start(t, client.Options{Chain: newChain(t, remote)})
	s.get(knownAction)
	id := s.put("object")
	if r := s.read(); r.ID != id || r.Err != "" {
		t.Fatalf("put failed: %+v", r)
	}
	s.close()

	gets, puts := remote.calls()
	if len(gets) == 0 || len(puts) == 0 {
		t.Fatalf("want remote gets and puts, got %d and %d", len(gets), len(puts))
	}
	for _, sc := range append(gets, puts...) {
		if sc.IsValid() {
			t.Errorf("remote call carried %v with tracing off", sc)
		}
	}
}
