package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/breaker"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/cache/remote"
	"github.com/yanang007/gobuildd/internal/backendtest"
	"github.com/yanang007/gobuildd/internal/server"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func actionID(seed string) []byte {
	h := sha256.Sum256([]byte("action:" + seed))
	return h[:]
}

func getAction(seed string) backend.GetItem {
	return backend.ByAction(backend.ActionID(actionID(seed)))
}

func object(body string) backend.Object {
	sum := sha256.Sum256([]byte(body))
	return backend.Object{OutputID: sum[:], Size: int64(len(body))}
}

// newPair starts a server over a fresh cache dir and returns a remote client
// for it plus the server-side cache.
func newPair(t *testing.T) (*remote.Remote, *disk.Backend) {
	t.Helper()
	cache, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(chain.New(cache)))
	t.Cleanup(srv.Close)
	return remote.New(srv.URL, srv.Client()), cache
}

func TestRemoteGetUnknownIsMiss(t *testing.T) {
	r, _ := newPair(t)
	if _, _, err := backendtest.Get(context.Background(), r, actionID("unknown")); !errors.Is(err, backend.ErrMiss) {
		t.Fatalf("want ErrMiss, got %v", err)
	}
}

func TestRemotePutThenGetRoundTrips(t *testing.T) {
	r, _ := newPair(t)
	id := actionID("roundtrip")
	obj := object("object over http")
	before := time.Now().Add(-time.Second)
	if err := backendtest.Put(context.Background(), r, id, obj, "object over http"); err != nil {
		t.Fatalf("Put: %v", err)
	}

	got, content, err := backendtest.GetString(context.Background(), r, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if content != "object over http" {
		t.Fatalf("content = %q", content)
	}
	if !bytes.Equal(got.OutputID, obj.OutputID) || got.Size != obj.Size {
		t.Fatalf("object = %+v, want %+v", got, obj)
	}
	if got.Time.Before(before) || got.Time.After(time.Now().Add(time.Second)) {
		t.Fatalf("time %v not around now", got.Time)
	}
}

func TestRemotePutLandsInServerGocache(t *testing.T) {
	r, cache := newPair(t)
	id := actionID("server-disk")
	if err := backendtest.Put(context.Background(), r, id, object("on the server"), "on the server"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, b, err := backendtest.GetString(context.Background(), cache, id); err != nil || b != "on the server" {
		t.Fatalf("server content = %q, %v", b, err)
	}
}

func TestServerRejectsPutWithMismatchedSHA256AndLeavesNoResidue(t *testing.T) {
	dir := t.TempDir()
	cache, err := disk.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(chain.New(cache)))
	defer srv.Close()
	r := remote.New(srv.URL, srv.Client())

	// The header claims the hash of "genuine", the body is something else of
	// the same length.
	err = backendtest.Put(context.Background(), r, actionID("tampered"), object("genuine"), "tamperd")
	if err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("want a corrupt result, got %v", err)
	}
	var files []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if len(files) != 0 {
		t.Fatalf("rejected PUT left files on the server: %v", files)
	}
	if _, _, err := backendtest.Get(context.Background(), r, actionID("tampered")); !errors.Is(err, backend.ErrMiss) {
		t.Fatalf("rejected object should be a miss, got %v", err)
	}
}

func TestServerRejectsMalformedActionID(t *testing.T) {
	cache, _ := disk.New(t.TempDir())
	srv := httptest.NewServer(server.New(chain.New(cache)))
	defer srv.Close()

	resp, err := srv.Client().Post(srv.URL+"/cache/batch-get", "application/json", strings.NewReader(`["not-hex"]`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestRemoteGetFromUnreachableServerIsFailureNotMiss(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	r := remote.New(url, nil)

	if _, err := r.Get(context.Background(), []backend.GetItem{getAction("down")}); err == nil {
		t.Fatal("want a failure of the whole call")
	}
}

// pattern returns n bytes of a repeating pattern.
func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return b
}

func TestMixedBatchRoundTrips(t *testing.T) {
	cache, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	h := server.New(chain.New(cache), server.WithSkipKinds(gocache.SetOf(gocache.Index)), server.WithBatchLimits(16, 8<<20))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	r := remote.New(srv.URL, srv.Client())
	ctx := context.Background()

	// A large body, an empty one, a kind the server skips, and an item
	// whose content cannot be opened, among small ones.
	bodies := []string{"small one", "", string(pattern(3 << 20)), "go index v2\n\x00\x00\x00\x00 an index", "small two"}
	ids := make([]backend.GetItem, len(bodies)+1)
	items := make([]backend.PutItem, len(bodies)+1)
	for i, b := range bodies {
		id := actionID(fmt.Sprint("mixed", i))
		ids[i] = backend.ByAction(backend.ActionID(id))
		items[i] = backendtest.Item(id, object(b), b)
	}
	last := len(bodies)
	ids[last] = getAction("unopenable")
	d, _ := object("x").Digest()
	items[last] = backend.PutAction(backend.ActionID(actionID("unopenable")), d,
		func() (io.ReadCloser, error) { return nil, errors.New("gone") })

	errs, err := r.Put(ctx, items)
	if err != nil {
		t.Fatal(err)
	}
	var rej *backend.RejectedError
	if errs[0] != nil || errs[1] != nil || errs[2] != nil || errs[4] != nil {
		t.Fatalf("per-item errors = %v", errs)
	}
	if !errors.As(errs[3], &rej) || rej.Kind != gocache.Index {
		t.Fatalf("index item: want a rejection of index, got %v", errs[3])
	}
	if errs[last] == nil {
		t.Fatal("unopenable item should fail")
	}

	res, err := r.Get(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range bodies {
		if i == 3 {
			if !errors.Is(res[i].Err, backend.ErrMiss) {
				t.Fatalf("skipped item should miss, got %v", res[i].Err)
			}
			continue
		}
		if res[i].Err != nil {
			t.Fatalf("item %d: %v", i, res[i].Err)
		}
		got, err := io.ReadAll(res[i].Body)
		res[i].Close()
		if err != nil || string(got) != want || res[i].Object.Size != int64(len(want)) {
			t.Fatalf("item %d: %d bytes, %v; want %d", i, len(got), err, len(want))
		}
	}
	if !errors.Is(res[last].Err, backend.ErrMiss) {
		t.Fatalf("unsent item should miss, got %v", res[last].Err)
	}
	if n := requests.Load(); n != 3 {
		t.Fatalf("want reference, upload and get requests, got %d", n)
	}
}

func TestBatchGetBodiesMustBeReadInOrder(t *testing.T) {
	r, _ := newPair(t)
	ctx := context.Background()
	a, b := actionID("first"), actionID("second")
	if err := backendtest.Put(ctx, r, a, object("first body"), "first body"); err != nil {
		t.Fatal(err)
	}
	if err := backendtest.Put(ctx, r, b, object("second body"), "second body"); err != nil {
		t.Fatal(err)
	}
	res, err := r.Get(ctx, []backend.GetItem{getAction("first"), getAction("second")})
	if err != nil {
		t.Fatal(err)
	}
	defer res[0].Close()
	defer res[1].Close()
	if got, _ := io.ReadAll(res[1].Body); string(got) != "second body" {
		t.Fatalf("second body = %q", got)
	}
	if _, err := io.ReadAll(res[0].Body); err == nil {
		t.Fatal("reading an earlier body after a later one should fail")
	}
}

func TestServerLimitsBatchSize(t *testing.T) {
	cache, _ := disk.New(t.TempDir())
	srv := httptest.NewServer(server.New(chain.New(cache), server.WithBatchLimits(2, 10)))
	t.Cleanup(srv.Close)
	r := remote.New(srv.URL, srv.Client())
	ctx := context.Background()
	item := func(s string) backend.PutItem { return backendtest.Item(actionID(s), object(s), s) }

	if _, err := r.Put(ctx, []backend.PutItem{item("a"), item("b"), item("c")}); err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("3 items over a limit of 2: want 413, got %v", err)
	}
	if _, err := r.Put(ctx, []backend.PutItem{item("123456"), item("abcdef")}); err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("12 bytes over a limit of 10: want 413, got %v", err)
	}
	if err := backendtest.Put(ctx, r, actionID("big"), object("a single big item"), "a single big item"); err != nil {
		t.Fatalf("a single item may exceed the byte limit, got %v", err)
	}
}

func TestCommitReferencesOnlyOpensMissingBodies(t *testing.T) {
	r, c := newPair(t)
	ctx := context.Background()
	const body = "!<arch>\nreused"
	if err := backendtest.Put(ctx, c, actionID("prior"), object(body), body); err != nil {
		t.Fatal(err)
	}
	d, _ := object(body).Digest()
	hit := backend.PutAction(backend.ActionID(actionID("new")), d, func() (io.ReadCloser, error) {
		t.Error("opened existing object")
		return nil, errors.New("unexpected open")
	})
	miss := backendtest.Item(actionID("missing"), object("other"), "other")
	errs, err := r.Put(ctx, []backend.PutItem{hit, miss})
	if err != nil || errs[0] != nil || errs[1] != nil {
		t.Fatalf("mixed commit: %v %v", errs, err)
	}
	if _, got, e := backendtest.GetString(ctx, c, actionID("new")); e != nil || got != body {
		t.Fatalf("new action: %q %v", got, e)
	}
	if _, got, e := backendtest.GetString(ctx, c, actionID("missing")); e != nil || got != "other" {
		t.Fatalf("missing body: %q %v", got, e)
	}
}

func TestRefFallbackOnLegacyServer(t *testing.T) {
	cache, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := server.New(chain.New(cache))
	var refs atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cache/batch-ref" {
			refs.Add(1)
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx := context.Background()
	id := actionID("legacy")
	item := backendtest.Item(id, object("old"), "old")
	errs, err := remote.New(srv.URL, nil).Put(ctx, []backend.PutItem{
		backend.BindAction(backend.ActionID{1}, item.Digest()), item,
	})
	if err != nil || len(errs) != 2 || !errors.Is(errs[0], backend.ErrUnsupported) || errs[1] != nil {
		t.Fatalf("legacy results = %v, %v", errs, err)
	}
	if _, got, err := backendtest.GetString(ctx, cache, id); err != nil || got != "old" || refs.Load() != 1 {
		t.Fatalf("legacy put: %q %v, refs=%d", got, err, refs.Load())
	}
}

func TestRefHitChecksStoredKind(t *testing.T) {
	_, cache := newPair(t)
	ctx := context.Background()
	const body = "!<arch>\nexisting"
	if err := backendtest.Put(ctx, cache, actionID("seed"), object(body), body); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(chain.New(cache), server.WithSkipKinds(gocache.SetOf(gocache.Archive))))
	defer srv.Close()
	obj := object(body)
	obj.Kind = gocache.Other
	id := actionID("refused")
	err := backendtest.Put(ctx, remote.New(srv.URL, nil), id, obj, body)
	if !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("want refusal, got %v", err)
	}
	if _, _, err := backendtest.Get(ctx, cache, id); !errors.Is(err, backend.ErrMiss) {
		t.Errorf("refused action was committed: %v", err)
	}
}

func TestPartialUploadFailurePreservesCompletedReferences(t *testing.T) {
	ctx := context.Background()
	_, c := newPair(t)
	if err := backendtest.Put(ctx, c, actionID("seed"), object("known"), "known"); err != nil {
		t.Fatal(err)
	}
	h := server.New(chain.New(c), server.WithSkipKinds(gocache.SetOf(gocache.Index)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cache/batch" {
			http.Error(w, "failed", http.StatusInternalServerError)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	local, _ := disk.New(t.TempDir())
	b := breaker.New(remote.New(srv.URL, nil), 1, time.Second)
	ch := chain.New(local, b)
	var items []chain.Stored
	for _, s := range []string{"known", "go index v2\n", "missing"} {
		obj := object(s)
		if s == "go index v2\n" {
			obj.Kind = gocache.Index
		}
		key := actionID(s)
		item := backendtest.Item(key, obj, s)
		path, err := ch.PutLocal(ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, chain.Stored{ActionID: (*backend.ActionID)(key), Digest: item.Digest(), Kind: obj.Kind, Path: path})
	}
	items = append(items, chain.Stored{Digest: items[0].Digest, Path: items[0].Path})
	got := ch.Upload(ctx, items)
	if got[0] != nil || !errors.Is(got[1], backend.ErrRejected) || got[2] == nil || !errors.Is(got[3], backend.ErrUnsupported) {
		t.Errorf("partial results: %v", got)
	}
	if _, err := b.Get(ctx, []backend.GetItem{getAction("known")}); !errors.Is(err, breaker.ErrOpen) {
		t.Errorf("breaker error: %v", err)
	}
}

func TestMixedGetMetadataSkipsOnlyItsOwnBody(t *testing.T) {
	r, c := newPair(t)
	for _, name := range []string{"first", "metadata", "last"} {
		if err := backendtest.Put(t.Context(), c, actionID(name), object(name), name); err != nil {
			t.Fatal(err)
		}
	}
	res, err := r.Get(t.Context(), []backend.GetItem{
		getAction("first"), backend.ByOutput(backend.OutputID{1}), getAction("metadata").MetadataOnly(),
		getAction("absent"), getAction("last"),
	})
	if err != nil || len(res) != 5 {
		t.Fatal(res, err)
	}
	defer func() {
		for _, hit := range res {
			hit.Close()
		}
	}()
	if !errors.Is(res[1].Err, backend.ErrUnsupported) || res[2].Err != nil || res[2].Object.Size != 8 ||
		res[2].Body != nil || !errors.Is(res[3].Err, backend.ErrMiss) {
		t.Fatalf("mixed get = %+v", res)
	}
	for _, tc := range []struct {
		i    int
		want string
	}{{0, "first"}, {4, "last"}} {
		got, err := io.ReadAll(res[tc.i].Body)
		res[tc.i].Close()
		if err != nil || string(got) != tc.want {
			t.Fatalf("body %d = %q, %v", tc.i, got, err)
		}
	}
}

// Drain the outgoing request synchronously, including the multipart writer.
type drainTransport struct{}

func (drainTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	if _, err := io.Copy(io.Discard, req.Body); err != nil {
		return nil, err
	}
	if req.URL.Path == "/cache/batch-ref" {
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	}
	return nil, req.Context().Err()
}

func TestCanceledUploadDoesNotOpenRemainingBodies(t *testing.T) {
	r := remote.New("http://cache", &http.Client{Transport: drainTransport{}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d, _ := object("pending").Digest()
	var opened atomic.Bool
	_, err := r.Put(ctx, []backend.PutItem{
		backend.PutAction(backend.ActionID{1}, d, func() (io.ReadCloser, error) {
			cancel()
			return nil, context.Canceled
		}),
		backend.PutAction(backend.ActionID{2}, d, func() (io.ReadCloser, error) {
			opened.Store(true)
			return nil, context.Canceled
		}),
	})
	if !errors.Is(err, context.Canceled) || opened.Load() {
		t.Fatalf("canceled upload: err %v, opened remaining body %t", err, opened.Load())
	}
}
