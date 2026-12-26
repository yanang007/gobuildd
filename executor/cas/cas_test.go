package cas_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor/cas"
)

func digest(s string) cas.Digest {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func store(t *testing.T) cas.CAS {
	t.Helper()
	backend, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return cas.NewCacheAdapter(backend)
}

func put(t *testing.T, s cas.CAS, content string, hint cas.Hint) {
	t.Helper()
	if err := s.Put(t.Context(), digest(content), int64(len(content)), strings.NewReader(content), hint); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, s cas.CAS, content string, hint cas.Hint) {
	t.Helper()
	r, err := s.Open(t.Context(), digest(content), hint)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil {
		t.Error(err)
	}
	if err := r.Close(); err != nil {
		t.Error(err)
	}
	if string(got) != content {
		t.Errorf("opened %q, want %q", got, content)
	}
}

func TestAdapterStoresByOutputRegardlessOfHint(t *testing.T) {
	s := store(t)
	for _, content := range []string{"", "archive"} {
		put(t, s, content, cas.CacheArtifact)
		read(t, s, content, cas.Input)
	}
	if _, err := s.Open(t.Context(), digest("absent"), cas.Unknown); !errors.Is(err, cache.ErrMiss) {
		t.Fatalf("absent: %v", err)
	}
	if err := s.Put(t.Context(), digest("bad"), 2, strings.NewReader("bad"), cas.Output); !errors.Is(err, disk.ErrVerify) {
		t.Fatalf("wrong size: %v", err)
	}
}

// probeBackend can answer batched metadata requests but cannot serve content.
type probeBackend struct{ cache.Backend }

func (b probeBackend) Get(ctx context.Context, items []cache.GetItem) ([]cache.GetResult, error) {
	if len(items) < 2 {
		return nil, errors.New("expected a batch")
	}
	for _, item := range items {
		if _, ok := item.OutputID(); !ok || item.WantsBody() {
			return nil, cache.ErrUnsupported
		}
	}
	return b.Backend.Get(ctx, items)
}

func TestAdapterProbesOutputMetadataInOneBatch(t *testing.T) {
	b, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := cas.NewCacheAdapter(probeBackend{b})
	put(t, s, "present", cas.Output)
	x, y := digest("x"), digest("y")
	got, err := s.Missing(t.Context(), []cas.Digest{x, digest("present"), y, x}, cas.Unknown)
	if err != nil || !slices.EqualFunc(got, []cas.Digest{x, y, x}, func(x, y cas.Digest) bool { return bytes.Equal(x, y) }) {
		t.Fatalf("missing = %x, %v", got, err)
	}
	if _, err := s.Missing(t.Context(), nil, cas.Input); err != nil {
		t.Errorf("empty batch: %v", err)
	}
}

func absent(t *testing.T, s cas.CAS, content string) {
	t.Helper()
	r, err := s.Open(t.Context(), digest(content), cas.Unknown)
	if r != nil {
		r.Close()
	}
	if !errors.Is(err, cas.ErrMiss) {
		t.Errorf("%q: want miss, got %v", content, err)
	}
}

func TestRouterStoresAtOneDestinationAndReadsFromEitherWithoutFill(t *testing.T) {
	host, scratch := store(t), store(t)
	router := cas.NewRouter(host, scratch, nil)
	for content, hint := range map[string]cas.Hint{"upload": cas.Input, "raw": cas.Output, "other": cas.Unknown} {
		put(t, router, content, hint)
		read(t, scratch, content, cas.Unknown)
		read(t, router, content, cas.CacheArtifact)
		absent(t, host, content)
	}
	put(t, router, "archive", cas.CacheArtifact)
	read(t, host, "archive", cas.Unknown)
	read(t, router, "archive", cas.Output)
	absent(t, scratch, "archive")
	absent(t, router, "missing")
	x, y := digest("x"), digest("y")
	got, err := router.Missing(t.Context(), []cas.Digest{digest("upload"), x, digest("archive"), y, x, digest("archive")}, cas.Input)
	if err != nil || !slices.EqualFunc(got, []cas.Digest{x, y, x}, func(a, b cas.Digest) bool { return bytes.Equal(a, b) }) {
		t.Fatalf("missing = %x, %v", got, err)
	}
}

// unavailable rejects every attempted lookup with a storage failure.
type unavailable struct{ cas.CAS }

func (unavailable) Open(context.Context, cas.Digest, cas.Hint) (io.ReadCloser, error) {
	return nil, cache.ErrUnsupported
}

func (unavailable) Missing(context.Context, []cas.Digest, cas.Hint) ([]cas.Digest, error) {
	return nil, cache.ErrUnsupported
}

func TestRouterOnlyFallsThroughOnMiss(t *testing.T) {
	healthy := store(t)
	put(t, healthy, "shared", cas.Output)
	for _, hint := range []cas.Hint{cas.Unknown, cas.Input, cas.Output, cas.CacheArtifact} {
		first, second := cas.CAS(unavailable{}), healthy
		if hint == cas.Output {
			first, second = second, first
		}
		r := cas.NewRouter(first, second, nil)
		d := digest("shared")
		if _, err := r.Open(t.Context(), d, hint); !errors.Is(err, cache.ErrUnsupported) {
			t.Errorf("hint %d: Open error = %v", hint, err)
		}
		if _, err := r.Missing(t.Context(), []cas.Digest{d}, hint); !errors.Is(err, cache.ErrUnsupported) {
			t.Errorf("hint %d: Missing error = %v", hint, err)
		}
		r = cas.NewRouter(second, first, nil)
		read(t, r, "shared", hint)
		if got, err := r.Missing(t.Context(), []cas.Digest{d}, hint); err != nil || len(got) != 0 {
			t.Errorf("hint %d: Missing = %x, %v", hint, got, err)
		}
	}
}

// A one-shot store goes offline after answering one request.
type onceStore struct{ cas.CAS }

func (s *onceStore) Open(ctx context.Context, d cas.Digest, hint cas.Hint) (io.ReadCloser, error) {
	defer func() { s.CAS = unavailable{} }()
	return s.CAS.Open(ctx, d, hint)
}

func (s *onceStore) Missing(ctx context.Context, d []cas.Digest, hint cas.Hint) ([]cas.Digest, error) {
	defer func() { s.CAS = unavailable{} }()
	return s.CAS.Missing(ctx, d, hint)
}

func TestRouterDoesNotRetryTheSameStore(t *testing.T) {
	s := &onceStore{store(t)}
	put(t, s, "one", cas.Input)
	var total int64
	r := cas.NewRouter(s, s, func(_ context.Context, _ string, n int64) { total += n })
	read(t, r, "one", cas.Input)
	if total != 3 {
		t.Errorf("shared store counted %d bytes, want 3", total)
	}
	s.CAS = store(t)
	absent(t, r, "missing")
	s.CAS = store(t)
	if got, err := r.Missing(t.Context(), []cas.Digest{digest("missing")}, cas.Output); err != nil || len(got) != 1 {
		t.Errorf("Missing = %x, %v", got, err)
	}
}

func TestRouterReportsInputBytesAtTheirActualSource(t *testing.T) {
	ctx := t.Context()
	type sample struct {
		source string
		bytes  int64
	}
	var got []sample
	count := func(c context.Context, source string, n int64) {
		if c != ctx {
			t.Error("lost request context")
		}
		got = append(got, sample{source, n})
	}
	s := cas.NewRouter(store(t), store(t), count)
	put(t, s, "archive", cas.CacheArtifact)
	put(t, s, "abc", cas.Input)
	if _, err := s.Missing(ctx, []cas.Digest{digest("abc"), digest("archive")}, cas.Input); err != nil {
		t.Fatal(err)
	}
	read(t, s, "abc", cas.Output)
	read(t, s, "abc", cas.Unknown)
	read(t, s, "archive", cas.CacheArtifact)
	read(t, s, "archive", cas.Input)
	read(t, s, "abc", cas.Input)
	if want := []sample{{"gocache", 7}, {"cas", 3}}; !slices.Equal(got, want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
}

func TestStandaloneMetricsCountOnlyBytesReadOnce(t *testing.T) {
	var sizes []int64
	s := cas.NewMetricsWrapper(store(t), func(ctx context.Context, source string, n int64) {
		if source != "cas" {
			t.Errorf("source = %q", source)
		}
		sizes = append(sizes, n)
	}, "")
	put(t, s, "partial", cas.Input)
	r, err := s.Open(t.Context(), digest("partial"), cas.Input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, r, 2); err != nil {
		t.Error(err)
	}
	r.Close()
	r.Close()
	if !slices.Equal(sizes, []int64{2}) {
		t.Errorf("sizes = %v, want [2]", sizes)
	}
}

type resultBackend struct {
	cache.Backend
	hit cache.GetResult
}

func (b resultBackend) Get(context.Context, []cache.GetItem) ([]cache.GetResult, error) {
	return []cache.GetResult{b.hit}, nil
}

func TestAdapterRejectsInconsistentHits(t *testing.T) {
	r, w := io.Pipe()
	for _, hit := range []cache.GetResult{
		{Object: cache.Object{OutputID: digest("different")}, Body: r},
		{Object: cache.Object{OutputID: digest("wanted")}},
	} {
		s := cas.NewCacheAdapter(resultBackend{hit: hit})
		if body, err := s.Open(t.Context(), digest("wanted"), cas.CacheArtifact); body != nil || err == nil || errors.Is(err, cas.ErrMiss) {
			t.Errorf("invalid hit: %v, %v", body, err)
		}
	}
	// Closing the writer lets Read return EOF instead of blocking if the
	// adapter leaked its reader.
	w.Close()
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("rejected stream was not closed: %v", err)
	}
}
