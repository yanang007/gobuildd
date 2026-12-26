package chain_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/internal/backendtest"
)

// fake is an in-memory backend that records the calls it receives.
type fake struct {
	mu      sync.Mutex
	objects map[string]stored
	puts    int  // objects stored
	calls   int  // Put calls
	gets    int  // Get calls
	fail    bool // Get and Put fail as a whole
}

type stored struct {
	obj  backend.Object
	body []byte
}

func newFake() *fake { return &fake{objects: map[string]stored{}} }

func (f *fake) Get(_ context.Context, items []backend.GetItem) ([]backend.GetResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	if f.fail {
		return nil, errors.New("backend down")
	}
	res := make([]backend.GetResult, len(items))
	for i, it := range items {
		id, ok := it.ActionID()
		if !ok {
			res[i].Err = backend.ErrUnsupported
			continue
		}
		s, ok := f.objects[string(id[:])]
		if !ok {
			res[i].Err = backend.ErrMiss
			continue
		}
		res[i] = backend.GetResult{Object: s.obj, Body: io.NopCloser(bytes.NewReader(s.body))}
	}
	return res, nil
}

func (f *fake) Put(_ context.Context, items []backend.PutItem) ([]error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.fail {
		return nil, errors.New("backend down")
	}
	errs := make([]error, len(items))
	for i, it := range items {
		body, err := it.Open()
		if err != nil {
			errs[i] = err
			continue
		}
		b, err := io.ReadAll(body)
		body.Close()
		if err != nil {
			errs[i] = err
			continue
		}
		f.puts++
		id, _ := it.ActionID()
		d := it.Digest()
		obj := backend.Object{OutputID: d.OutputID[:], Size: d.Size, Time: time.Now()}
		f.objects[string(id[:])] = stored{obj, b}
	}
	return errs, nil
}

func (f *fake) putCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.puts
}

func (f *fake) has(actionID []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.objects[string(actionID)]
	return ok
}

func object(body string) backend.Object {
	sum := sha256.Sum256([]byte(body))
	return backend.Object{OutputID: sum[:], Size: int64(len(body))}
}

func actionID(seed string) []byte {
	h := sha256.Sum256([]byte("action:" + seed))
	return h[:]
}

func seed(t *testing.T, f *fake, id []byte, body string) {
	t.Helper()
	if err := backendtest.Put(context.Background(), f, id, object(body), body); err != nil {
		t.Fatal(err)
	}
	f.puts, f.calls = 0, 0
}

func newLocal(t *testing.T) *disk.Backend {
	t.Helper()
	c, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// get1 runs Get and Fill for a single action ID.
func get1(t *testing.T, c *chain.Chain, id []byte) (chain.Hit, chain.Filled) {
	t.Helper()
	ids := []backend.GetItem{backend.ByAction(backend.ActionID(id))}
	hits := c.Get(context.Background(), ids)
	return hits[0], c.Fill(context.Background(), hits)[0]
}

// put1 stores body locally and uploads it, as the server does.
func put1(t *testing.T, c *chain.Chain, id []byte, body string) (string, error) {
	t.Helper()
	item := backendtest.Item(id, object(body), body)
	path, err := c.PutLocal(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	return path, c.Upload(context.Background(), []chain.Stored{{ActionID: (*backend.ActionID)(id), Digest: item.Digest(), Path: path}})[0]
}

func TestGetMissesWhenNoBackendHas(t *testing.T) {
	c := chain.New(newLocal(t), newFake(), newFake())
	if hit, f := get1(t, c, actionID("nowhere")); !errors.Is(hit.Err, backend.ErrMiss) || f.Path != "" {
		t.Fatalf("want ErrMiss, got %v, %+v", hit.Err, f)
	}
}

func TestHitAtIndexWritesBackOnlyToEarlierBackends(t *testing.T) {
	local, mid, far := newLocal(t), newFake(), newFake()
	id := actionID("far")
	seed(t, far, id, "object from far")
	c := chain.New(local, mid, far)

	hit, f := get1(t, c, id)
	if hit.Err != nil || hit.Index != 2 {
		t.Fatalf("hit = index %d, %v; want index 2", hit.Index, hit.Err)
	}
	if f.Err != nil {
		t.Fatalf("Fill: %v", f.Err)
	}
	if got := readFile(t, f.Path); got != "object from far" {
		t.Fatalf("filled file = %q", got)
	}
	if !mid.has(id) {
		t.Fatal("backend before the hit was not written back")
	}
	if far.putCount() != 0 {
		t.Fatalf("hit backend was written back %d times, want 0", far.putCount())
	}
	if h, localFill := get1(t, c, id); h.Index != 0 || localFill.Path != f.Path {
		t.Fatalf("local should now hit at %q, got %+v", f.Path, localFill)
	}
}

func TestHitInMiddleLeavesLaterBackendsUntouched(t *testing.T) {
	local, mid, far := newLocal(t), newFake(), newFake()
	id := actionID("mid")
	seed(t, mid, id, "object from mid")
	c := chain.New(local, mid, far)

	hit, f := get1(t, c, id)
	if hit.Err != nil || hit.Index != 1 || f.Err != nil {
		t.Fatalf("Get = index %d, %v, fill %v; want index 1", hit.Index, hit.Err, f.Err)
	}
	if mid.putCount() != 0 || far.putCount() != 0 {
		t.Fatalf("puts mid=%d far=%d, want 0 and 0", mid.putCount(), far.putCount())
	}
}

func TestLocalHitNeedsNoFill(t *testing.T) {
	local, remote := newLocal(t), newFake()
	id := actionID("local")
	if _, err := put1(t, chain.New(local), id, "local object"); err != nil {
		t.Fatal(err)
	}
	c := chain.New(local, remote)

	hit, f := get1(t, c, id)
	if hit.Err != nil || hit.Index != 0 {
		t.Fatalf("Get = index %d, %v; want index 0", hit.Index, hit.Err)
	}
	if f.Err != nil || readFile(t, f.Path) != "local object" {
		t.Fatalf("Fill = %+v", f)
	}
	if remote.putCount() != 0 || remote.gets != 0 {
		t.Fatalf("remote got %d puts and %d gets on a local hit", remote.putCount(), remote.gets)
	}
}

func TestFailingBackendIsSkippedOnGet(t *testing.T) {
	broken, far := newFake(), newFake()
	broken.fail = true
	id := actionID("skip")
	seed(t, far, id, "behind a broken backend")
	c := chain.New(newLocal(t), broken, far)

	hit, f := get1(t, c, id)
	if hit.Err != nil || hit.Index != 2 || f.Path == "" {
		t.Fatalf("Get = index %d, %v; want index 2", hit.Index, hit.Err)
	}
}

func TestPutWritesToAllBackends(t *testing.T) {
	local, mid, far := newLocal(t), newFake(), newFake()
	id := actionID("put")
	c := chain.New(local, mid, far)

	path, err := put1(t, c, id, "compiled by go")
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := readFile(t, path); got != "compiled by go" {
		t.Fatalf("local file = %q", got)
	}
	if !mid.has(id) || !far.has(id) {
		t.Fatalf("put should reach every backend: mid=%v far=%v", mid.has(id), far.has(id))
	}
}

func TestPutReportsUploadFailureButKeepsLocalCopy(t *testing.T) {
	local, broken := newLocal(t), newFake()
	broken.fail = true
	id := actionID("putfail")
	c := chain.New(local, broken)

	path, err := put1(t, c, id, "still local")
	if err == nil {
		t.Fatal("want an upload error")
	}
	if path == "" || readFile(t, path) != "still local" {
		t.Fatalf("local copy missing at %q", path)
	}
}

func TestBatchGetAsksEachBackendOnceForWhatIsStillMissing(t *testing.T) {
	local, mid, far := newLocal(t), newFake(), newFake()
	ids := [][]byte{actionID("l"), actionID("m"), actionID("f"), actionID("none")}
	if _, err := put1(t, chain.New(local), ids[0], "on local"); err != nil {
		t.Fatal(err)
	}
	seed(t, mid, ids[1], "on mid")
	seed(t, far, ids[2], "on far")
	c := chain.New(local, mid, far)

	var items []backend.GetItem
	for _, id := range ids {
		items = append(items, backend.ByAction(backend.ActionID(id)))
	}
	hits := c.Get(context.Background(), items)
	filled := c.Fill(context.Background(), hits)
	for i, want := range []int{0, 1, 2} {
		if hits[i].Err != nil || hits[i].Index != want {
			t.Fatalf("hit %d = index %d, %v; want %d", i, hits[i].Index, hits[i].Err, want)
		}
	}
	if !errors.Is(hits[3].Err, backend.ErrMiss) || filled[3].Path != "" {
		t.Fatalf("last ID should miss, got %+v %+v", hits[3], filled[3])
	}
	if readFile(t, filled[2].Path) != "on far" || !mid.has(ids[2]) {
		t.Fatal("far hit should land locally and on mid")
	}
	if mid.gets != 1 || far.gets != 1 || mid.calls != 1 {
		t.Fatalf("gets mid=%d far=%d, write-back calls to mid=%d; want 1 each", mid.gets, far.gets, mid.calls)
	}
}

func TestUploadSendsOneBatchPerBackend(t *testing.T) {
	local, mid, far := newLocal(t), newFake(), newFake()
	c := chain.New(local, mid, far)
	var items []chain.Stored
	for _, b := range []string{"one", "two", "three"} {
		id := actionID(b)
		item := backendtest.Item(id, object(b), b)
		path, err := c.PutLocal(context.Background(), item)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, chain.Stored{ActionID: (*backend.ActionID)(id), Digest: item.Digest(), Path: path})
	}
	for i, err := range c.Upload(context.Background(), items) {
		if err != nil {
			t.Fatalf("item %d: %v", i, err)
		}
	}
	if mid.calls != 1 || far.calls != 1 || mid.puts != 3 || far.puts != 3 {
		t.Fatalf("mid %d calls/%d puts, far %d/%d; want 1/3 each", mid.calls, mid.puts, far.calls, far.puts)
	}
}

func TestMixedFillKeepsStandaloneOutputSeparateFromAction(t *testing.T) {
	ctx := t.Context()
	local, far := newLocal(t), newLocal(t)
	d := backend.Digest{OutputID: sha256.Sum256([]byte("only")), Size: 4}
	a := backend.ActionID(d.OutputID)
	errs, err := far.Put(ctx, []backend.PutItem{
		backend.PutOutput(d, func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("only")), nil }),
		backendtest.Item(a[:], object("mapped"), "mapped"),
	})
	if err != nil || errs[0] != nil || errs[1] != nil {
		t.Fatal(errs, err)
	}
	c := chain.New(local, far)
	items := []backend.GetItem{backend.ByAction(a).MetadataOnly(), backend.ByOutput(d.OutputID)}
	hits := c.Get(ctx, items)
	filled := c.Fill(ctx, hits)
	if hits[0].Err != nil || hits[0].Object.Size != 6 || filled[0].Err != nil || filled[0].Path != "" {
		t.Fatalf("metadata-only hit = %+v, fill = %+v", hits[0], filled[0])
	}
	if filled[1].Err != nil || filled[1].Path != local.OutputFile(d.OutputID) || readFile(t, filled[1].Path) != "only" {
		t.Fatalf("output fill = %+v", filled[1])
	}
	if _, _, err := backendtest.Get(ctx, local, a[:]); !errors.Is(err, backend.ErrMiss) {
		t.Fatalf("unexpected local mapping: %v", err)
	}
}

func TestStandaloneUploadAndUnsupportedLookup(t *testing.T) {
	local, far := newLocal(t), newLocal(t)
	ctx := t.Context()
	d, _ := object("only").Digest()
	c := chain.New(local, newFake(), far)
	key := backend.ByOutput(d.OutputID)
	if hit := c.Get(ctx, []backend.GetItem{key})[0]; !errors.Is(hit.Err, backend.ErrUnsupported) {
		t.Fatalf("lost per-item error: %+v", hit)
	}
	path, err := c.PutLocal(ctx, backend.PutOutput(d, func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("only")), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if errs := chain.New(local, far).Upload(ctx, []chain.Stored{{Digest: d, Path: path}}); errs[0] != nil {
		t.Fatal(errs)
	}
	res, err := far.Get(ctx, []backend.GetItem{key.MetadataOnly(), backend.ByAction(backend.ActionID{}).MetadataOnly()})
	if err != nil || res[0].Err != nil || !errors.Is(res[1].Err, backend.ErrMiss) {
		t.Fatalf("output created unexpected action: %+v %v", res, err)
	}
}

type wrongOutput struct{ backend.Backend }

func (wrongOutput) Get(context.Context, []backend.GetItem) ([]backend.GetResult, error) {
	return []backend.GetResult{{Object: object("other"), Body: io.NopCloser(strings.NewReader("other"))}}, nil
}

func TestFillRejectsAnotherOutputsContent(t *testing.T) {
	ctx := t.Context()
	local := newLocal(t)
	c := chain.New(local, wrongOutput{})
	d, _ := object("wanted").Digest()
	f := c.Fill(ctx, c.Get(ctx, []backend.GetItem{backend.ByOutput(d.OutputID)}))[0]
	if f.Err == nil || f.Path != "" {
		t.Fatalf("returned wrong output: %+v", f)
	}
}
