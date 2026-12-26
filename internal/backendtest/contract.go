package backendtest

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func digest(s string) cache.Digest {
	return cache.Digest{OutputID: sha256.Sum256([]byte(s)), Size: int64(len(s))}
}

func openString(s string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(s)), nil }
}

// Run exercises the contract of a backend supporting both key spaces.
// Each subtest gets an empty backend.
func Run(t *testing.T, newBackend func(*testing.T) cache.Backend) {
	t.Run("rebind and preserve shared output", func(t *testing.T) {
		b := newBackend(t)
		a, c := cache.ActionID{1}, cache.ActionID{2}
		old, newer := digest("old"), digest("new")
		put(t, b, cache.PutAction(a, old, openString("old")), cache.PutOutput(newer, openString("new")))
		put(t, b, cache.BindAction(c, old), cache.BindAction(a, newer))
		missing := digest("absent")
		wrong := old
		wrong.Size++
		errs, err := b.Put(t.Context(), []cache.PutItem{cache.BindAction(a, missing), cache.BindAction(c, wrong)})
		if err != nil || len(errs) != 2 || !errors.Is(errs[0], cache.ErrMiss) || !errors.Is(errs[1], cache.ErrMiss) {
			t.Fatalf("Bind = %v, %v", errs, err)
		}
		results := get(t, b, cache.ByAction(a), cache.ByAction(c), cache.ByOutput(old.OutputID))
		checkHit(t, results[0], "new", false)
		checkHit(t, results[1], "old", false)
		checkHit(t, results[2], "old", false)
		put(t, b, cache.PutAction(c, newer, openString("new")))
		checkHit(t, get(t, b, cache.ByOutput(old.OutputID))[0], "old", false)
	})

	t.Run("ordered bodies and per-item failures", func(t *testing.T) {
		b := newBackend(t)
		a := cache.ActionID{1}
		var trace strings.Builder
		open := func(s string) func() (io.ReadCloser, error) {
			return func() (io.ReadCloser, error) {
				trace.WriteString("+" + s)
				return &body{Reader: strings.NewReader(s), close: func() { trace.WriteString("-" + s) }}, nil
			}
		}
		failure := errors.New("cannot open")
		wrong := digest("short")
		wrong.Size++
		items := []cache.PutItem{
			cache.PutOutput(digest("first"), open("first")),
			cache.PutAction(a, digest("genuine"), open("forgery")),
			cache.PutOutput(wrong, open("short")),
			cache.PutOutput(digest("absent"), func() (io.ReadCloser, error) { return nil, failure }),
			cache.PutOutput(digest("last"), open("last")),
		}
		errs, err := b.Put(t.Context(), items)
		if err != nil || len(errs) != 5 || errs[0] != nil || errs[1] == nil ||
			errs[2] == nil || !errors.Is(errs[3], failure) || errs[4] != nil {
			t.Fatalf("Put = %v, %v", errs, err)
		}
		if got := trace.String(); got != "+first-first+forgery-forgery+short-short+last-last" {
			t.Errorf("body order %q", got)
		}
		results := get(t, b,
			cache.ByAction(a), cache.ByOutput(digest("genuine").OutputID),
			cache.ByOutput(wrong.OutputID), cache.ByOutput(digest("last").OutputID),
		)
		for i, r := range results[:3] {
			if !errors.Is(r.Err, cache.ErrMiss) || r.Body != nil {
				t.Errorf("published invalid item %d: %+v", i, r)
			}
		}
		checkHit(t, results[3], "last", false)
	})

	t.Run("concurrent writers share an output", func(t *testing.T) {
		b := newBackend(t)
		d := digest("shared")
		for i := range 8 {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				id := cache.ActionID{byte(i)}
				put(t, b, cache.PutAction(id, d, openString("shared")))
				hits := get(t, b, cache.ByAction(id), cache.ByOutput(d.OutputID))
				checkHit(t, hits[0], "shared", false)
				checkHit(t, hits[1], "shared", false)
			})
		}
	})

	t.Run("cancellation", func(t *testing.T) {
		b := newBackend(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d := digest("file")
		errs, err := b.Put(ctx, []cache.PutItem{cache.PutOutput(d, func() (io.ReadCloser, error) {
			cancel()
			return openString("file")()
		})})
		if !errors.Is(err, context.Canceled) && (len(errs) != 1 || !errors.Is(errs[0], context.Canceled)) {
			t.Fatalf("Put after cancel = %v, %v", errs, err)
		}
		never := func() (io.ReadCloser, error) {
			t.Error("opened body of canceled request")
			return nil, context.Canceled
		}
		if errs, err := b.Put(ctx, []cache.PutItem{cache.PutOutput(d, never)}); !errors.Is(err, context.Canceled) || errs != nil {
			t.Fatalf("canceled Put = %v, %v", errs, err)
		}
		if got, err := b.Get(ctx, []cache.GetItem{cache.ByOutput(d.OutputID)}); !errors.Is(err, context.Canceled) || got != nil {
			t.Fatalf("canceled Get = %v, %v", got, err)
		}
	})

	t.Run("invalid requests", func(t *testing.T) {
		b := newBackend(t)
		a := cache.ActionID{}
		d := digest("valid")
		for _, n := range []int{0, 1, 31, 33, 64} {
			raw := make([]byte, n)
			if _, err := cache.ParseActionID(raw); err == nil {
				t.Errorf("accepted %d-byte action ID", n)
			}
			if _, err := cache.ParseOutputID(raw); err == nil {
				t.Errorf("accepted %d-byte output ID", n)
			}
			if _, err := cache.NewDigest(raw, 0); err == nil {
				t.Errorf("accepted %d-byte digest", n)
			}
		}
		if _, err := cache.NewDigest(d.OutputID[:], -1); err == nil {
			t.Error("accepted negative size")
		}
		invalid := d
		invalid.Size = -1
		badOpen := func() (io.ReadCloser, error) {
			t.Error("opened body for invalid digest")
			return nil, errors.New("unexpected open")
		}
		withoutKind := cache.PutAction(a, d, openString("valid"))
		classified := withoutKind.WithKind(gocache.Archive)
		if classified.Kind() != gocache.Archive || withoutKind.Kind() != "" {
			t.Fatal("WithKind did not return an independent classified item")
		}
		items := []cache.PutItem{
			{}, cache.PutAction(a, d, nil), cache.PutOutput(invalid, badOpen),
			cache.BindAction(a, invalid), classified,
		}
		errs, err := b.Put(t.Context(), items)
		if err != nil || len(errs) != len(items) || errs[len(errs)-1] != nil {
			t.Fatalf("Put = %v, %v", errs, err)
		}
		for i, e := range errs[:len(errs)-1] {
			if e == nil {
				t.Errorf("invalid Put[%d] succeeded", i)
			}
		}
		results, err := b.Get(t.Context(), []cache.GetItem{{}, cache.ByAction(a)})
		if err != nil || len(results) != 2 || results[0].Err == nil || errors.Is(results[0].Err, cache.ErrMiss) {
			t.Fatalf("Get = %+v, %v", results, err)
		}
		checkHit(t, results[1], "valid", false)
	})

	t.Run("mixed reads and writes", func(t *testing.T) {
		b := newBackend(t)
		d := digest("shared")
		a, both, c := cache.ActionID{1}, cache.ActionID(d.OutputID), cache.ActionID{3}
		put(t, b, cache.PutOutput(d, openString("shared")))
		put(t, b,
			cache.BindAction(a, d),
			cache.PutAction(both, digest(""), openString("")),
			cache.PutOutput(digest("extra"), openString("extra")),
			cache.BindAction(c, d),
		)
		got := get(t, b,
			cache.ByAction(a).MetadataOnly(),
			cache.ByOutput(d.OutputID),
			cache.ByAction(both),
			cache.ByOutput(digest("extra").OutputID).MetadataOnly(),
			cache.ByAction(c),
		)
		for i, want := range []string{"shared", "shared", "", "extra", "shared"} {
			checkHit(t, got[i], want, i == 0 || i == 3)
		}
	})

	t.Run("standalone output", func(t *testing.T) {
		b := newBackend(t)
		d := digest("archive")
		put(t, b, cache.PutOutput(d, openString("archive")))
		got := get(t, b, cache.ByOutput(d.OutputID), cache.ByAction(cache.ActionID(d.OutputID)))
		checkHit(t, got[0], "archive", false)
		if !errors.Is(got[1].Err, cache.ErrMiss) || got[1].Body != nil {
			t.Fatalf("unexpected action: %+v", got[1])
		}
	})
}

func put(t *testing.T, b cache.Backend, items ...cache.PutItem) {
	t.Helper()
	errs, err := b.Put(t.Context(), items)
	if err != nil || len(errs) != len(items) {
		t.Fatalf("Put = %v, %v", errs, err)
	}
	for i, e := range errs {
		if e != nil {
			t.Fatalf("Put[%d]: %v", i, e)
		}
	}
}

func checkHit(t *testing.T, r cache.GetResult, want string, metadata bool) {
	t.Helper()
	defer r.Close()
	d, err := r.Object.Digest()
	if r.Err != nil || err != nil || d != digest(want) || r.Object.Time.IsZero() {
		t.Fatalf("Get = %+v, want %q", r, want)
	}
	if metadata {
		if r.Body != nil {
			t.Error("unexpected body for metadata-only lookup")
		}
		return
	}
	if r.Body == nil {
		t.Fatal("no body on hit")
	}
	data, err := io.ReadAll(r.Body)
	if err != nil || string(data) != want {
		t.Fatalf("read = %q, %v; want %q", data, err, want)
	}
}

type body struct {
	io.Reader
	close func()
}

func (b *body) Close() error { b.close(); return nil }

func get(t *testing.T, b cache.Backend, items ...cache.GetItem) []cache.GetResult {
	t.Helper()
	results, err := b.Get(t.Context(), items)
	if err != nil || len(results) != len(items) {
		t.Fatalf("Get = %v, %v", results, err)
	}
	return results
}
