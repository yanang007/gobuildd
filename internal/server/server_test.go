package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/cache/remote"
	"github.com/yanang007/gobuildd/internal/backendtest"
	"github.com/yanang007/gobuildd/internal/server"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func start(t *testing.T, skip gocache.Set) *httptest.Server {
	t.Helper()
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(chain.New(local), server.WithSkipKinds(skip)))
	t.Cleanup(srv.Close)
	return srv
}

func object(body string, k gocache.Kind) backend.Object {
	sum := sha256.Sum256([]byte(body))
	return backend.Object{OutputID: sum[:], Size: int64(len(body)), Kind: k}
}

func id(seed string) []byte {
	h := sha256.Sum256([]byte(seed))
	return h[:]
}

const indexBody = "go index v2\n\x00\x00\x00\x00 rest of an index"

// part is one raw item of a hand-built batch PUT.
type part struct {
	header map[string]string
	body   string
}

func rawPart(seed, body string, k string) part {
	sum := sha256.Sum256([]byte(body))
	h := map[string]string{
		wire.HeaderActionID: hex.EncodeToString(id(seed)),
		wire.HeaderOutputID: hex.EncodeToString(sum[:]),
		wire.HeaderSize:     fmt.Sprint(len(body)),
	}
	if k != "" {
		h[wire.HeaderKind] = k
	}
	return part{h, body}
}

// putRaw sends a hand-built batch PUT and returns the status and results.
func putRaw(t *testing.T, url string, parts ...part) (int, []wire.PutResult) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		for k, v := range p.header {
			h.Set(k, v)
		}
		w, _ := mw.CreatePart(h)
		io.WriteString(w, p.body)
	}
	mw.Close()
	req, _ := http.NewRequest(http.MethodPut, url+"/cache/batch", &buf)
	req.Header.Set("Content-Type", "multipart/mixed; boundary="+mw.Boundary())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var res []wire.PutResult
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, res
}

func TestDeclaredSkippedKindIsTrustedWithoutSniffing(t *testing.T) {
	srv := start(t, gocache.SetOf(gocache.Index))
	// Declared as an index, though the content is not one.
	code, res := putRaw(t, srv.URL, rawPart("a", "plain content", "index"), rawPart("b", "after it", ""))
	if code != http.StatusOK || len(res) != 2 {
		t.Fatalf("status %d, results %+v", code, res)
	}
	if res[0].Result != wire.ResultSkipped || res[0].Kind != gocache.Index {
		t.Fatalf("declared index: %+v, want skipped naming index", res[0])
	}
	if res[1].Result != wire.ResultStored || res[1].Kind != "" {
		t.Fatalf("the next item should still be stored: %+v", res[1])
	}
}

func TestMislabeledBodyIsRejectedBySniffing(t *testing.T) {
	srv := start(t, gocache.SetOf(gocache.Index))
	for _, declared := range []gocache.Kind{gocache.Other, gocache.Archive, ""} {
		err := backendtest.Put(context.Background(), remote.New(srv.URL, nil), id("b"+string(declared)), object(indexBody, declared), indexBody)
		var rej *backend.RejectedError
		if !errors.As(err, &rej) || rej.Kind != gocache.Index {
			t.Errorf("index declared as %q: err %v, want a rejection naming index", declared, err)
		}
	}
}

func TestUnknownDeclaredKindIsSniffed(t *testing.T) {
	srv := start(t, gocache.SetOf(gocache.Index))
	code, res := putRaw(t, srv.URL, rawPart("c", indexBody, "future"))
	if code != http.StatusOK || res[0].Result != wire.ResultSkipped || res[0].Kind != gocache.Index {
		t.Fatalf("status %d, results %+v", code, res)
	}
}

func TestBadItemsAreAnsweredPerItem(t *testing.T) {
	srv := start(t, 0)
	bad := rawPart("x", "body", "")
	bad.header[wire.HeaderOutputID] = "zz"
	short := rawPart("y", "promised", "")
	short.body = "prom"
	code, res := putRaw(t, srv.URL, bad, short, rawPart("z", "fine", ""))
	if code != http.StatusOK || len(res) != 3 {
		t.Fatalf("status %d, results %+v", code, res)
	}
	if res[0].Result != wire.ResultRejected || res[1].Result != wire.ResultCorrupt || res[2].Result != wire.ResultStored {
		t.Fatalf("results %+v, want rejected, corrupt, stored", res)
	}
}

func TestMalformedBatchesFailAsAWhole(t *testing.T) {
	srv := start(t, 0)
	noSize := rawPart("s", "body", "")
	delete(noSize.header, wire.HeaderSize)
	// Far more data than the part declares: the server stops reading.
	long := rawPart("l", strings.Repeat("x", 1<<20), "")
	long.header[wire.HeaderSize] = "1"
	for name, p := range map[string]part{"missing size": noSize, "part far longer than its size": long} {
		if code, _ := putRaw(t, srv.URL, p); code/100 != 4 {
			t.Errorf("%s: status %d, want 4xx", name, code)
		}
	}
	// A little more than declared is just a corrupt item.
	slightly := rawPart("m", "body", "")
	slightly.header[wire.HeaderSize] = "1"
	if code, res := putRaw(t, srv.URL, slightly); code != http.StatusOK || res[0].Result != wire.ResultCorrupt {
		t.Errorf("slightly long part: status %d, results %+v; want corrupt", code, res)
	}
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/cache/batch", strings.NewReader("x"))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("non-multipart body: status %d, want 400", resp.StatusCode)
	}
}

func TestAcceptedBodiesAreStoredIntactAndVerified(t *testing.T) {
	srv := start(t, gocache.SetOf(gocache.Index))
	r := remote.New(srv.URL, nil)
	ctx := context.Background()
	for i, body := range []string{"", "x", "!<arch>\n", "!<arch>\nlonger archive body", strings.Repeat("y", 1<<20)} {
		key := id("d" + string(rune('0'+i)))
		if err := backendtest.Put(ctx, r, key, object(body, ""), body); err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
		_, got, err := backendtest.GetString(ctx, r, key)
		if err != nil {
			t.Fatalf("get %d: %v", i, err)
		}
		if got != body {
			t.Fatalf("object %d came back different (%d bytes, want %d)", i, len(got), len(body))
		}
	}
	// Verification still applies after the head was read.
	tampered := object("!<arch>\noriginal", "")
	if err := backendtest.Put(ctx, r, id("e"), tampered, "!<arch>\ntampered"); err == nil || errors.Is(err, backend.ErrRejected) {
		t.Fatalf("tampered put: err %v, want a corrupt failure", err)
	}
}

func TestSkipAllRefusesEveryKindButStillServesGets(t *testing.T) {
	open := start(t, 0)
	ctx := context.Background()
	if err := backendtest.Put(ctx, remote.New(open.URL, nil), id("f"), object("plain", ""), "plain"); err != nil {
		t.Fatal(err)
	}
	srv := start(t, gocache.SetOf(gocache.All[:]...))
	for _, body := range []string{"", "plain", indexBody} {
		err := backendtest.Put(ctx, remote.New(srv.URL, nil), id("g"+body), object(body, ""), body)
		if !errors.Is(err, backend.ErrRejected) {
			t.Errorf("put %q with all skipped: err %v", body, err)
		}
	}
	if _, _, err := backendtest.Get(ctx, remote.New(srv.URL, nil), id("h")); !errors.Is(err, backend.ErrMiss) {
		t.Fatalf("get should still be served, got %v", err)
	}
}

func TestBatchGetIsCapped(t *testing.T) {
	srv := start(t, 0)
	ids := make([]string, wire.MaxGetItems+1)
	for i := range ids {
		ids[i] = hex.EncodeToString(id(fmt.Sprint(i)))
	}
	body, _ := json.Marshal(ids)
	resp, err := http.Post(srv.URL+"/cache/batch-get", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", resp.StatusCode)
	}
}

func TestBindBeforeFirstActionHonorsSizeAndStoredKind(t *testing.T) {
	ctx := t.Context()
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(chain.New(local), server.WithSkipKinds(gocache.SetOf(gocache.Index))))
	defer srv.Close()
	r := remote.New(srv.URL, nil)
	store := func(body string) backend.Digest {
		d, _ := object(body, "").Digest()
		errs, err := local.Put(ctx, []backend.PutItem{backend.PutOutput(d, func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(body)), nil
		})})
		if err != nil || errs[0] != nil {
			t.Fatal(errs, err)
		}
		return d
	}
	d, index := store("archive"), store(indexBody)
	wrong := d
	wrong.Size++
	a := backend.ActionID{1}
	errs, err := r.Put(ctx, []backend.PutItem{
		backend.BindAction(a, d),
		backend.BindAction(backend.ActionID{2}, wrong),
		backend.BindAction(backend.ActionID{3}, index).WithKind(gocache.Other),
	})
	if err != nil || len(errs) != 3 || errs[0] != nil || !errors.Is(errs[1], backend.ErrMiss) || !errors.Is(errs[2], backend.ErrRejected) {
		t.Fatalf("bind results = %v, %v", errs, err)
	}
	if _, got, err := backendtest.GetString(ctx, r, a[:]); err != nil || got != "archive" {
		t.Fatalf("bound action = %q, %v", got, err)
	}
}

func TestReferenceLookupErrorDoesNotRequestAnotherUpload(t *testing.T) {
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := server.New(chain.New(local))
	d, _ := object("body", "").Digest()
	bind := backend.BindAction(backend.ActionID{1}, d)
	check := func(t *testing.T, ctx context.Context) {
		t.Helper()
		req, err := wire.NewRefRequest(ctx, "http://cache", []backend.PutItem{bind})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		results, err := wire.ReadRefResponse(w.Result(), 1)
		if err != nil || len(results) != 1 || results[0].Result != wire.ResultError {
			t.Fatalf("reference lookup failed: got %v, %v", results, err)
		}
	}
	t.Run("canceled request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		check(t, ctx)
	})
	t.Run("unreadable output", func(t *testing.T) {
		// A loop makes lookup fail even when tests run as root.
		path := local.OutputFile(d.OutputID)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, path); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		check(t, t.Context())
	})
}

func TestReferenceNeedsBodyIfOutputChangesDuringBind(t *testing.T) {
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, _ := object("previous", "").Digest()
	a := backend.ActionID(d.OutputID)
	// Make publication itself change the output size, simulating a trim
	// between the existence check and publication without racing a goroutine.
	path := local.OutputFile(d.OutputID)
	entry := strings.TrimSuffix(path, "-d") + "-a"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(entry, path); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	srv := httptest.NewServer(server.New(chain.New(local)))
	defer srv.Close()
	errs, err := remote.New(srv.URL, nil).Put(t.Context(), []backend.PutItem{backend.BindAction(a, d)})
	if err != nil || len(errs) != 1 || !errors.Is(errs[0], backend.ErrMiss) {
		t.Fatalf("bind result = %v, %v", errs, err)
	}
}
