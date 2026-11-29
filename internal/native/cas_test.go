package native_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/native"
)

func TestScratchEvictsLeastRecentlyUsed(t *testing.T) {
	scratch, host := t.TempDir(), t.TempDir()
	open := func(limit int64) *remote.Client {
		h, err := native.New(host, scratch, nil, native.WithScratchLimit(limit))
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return remote.New(srv.URL, srv.Client())
	}
	client := open(6)
	upload := func(body string) executor.Digest {
		d, _ := executor.Copy(io.Discard, strings.NewReader(body))
		if err := client.Upload(t.Context(), d, strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
		return d
	}
	a, b := upload("aaa"), upload("bbb")
	if err := client.Download(t.Context(), a, io.Discard); err != nil {
		t.Fatal(err)
	}
	c := upload("ccc")
	missing, err := client.FindMissing(t.Context(), []executor.Digest{a, b, c})
	if err != nil || !slices.Equal(missing, []executor.Digest{b}) {
		t.Fatalf("missing = %v, %v; want only %v", missing, err, b)
	}
	// On restart, existing blobs count toward a reduced budget.
	client = open(3)
	missing, err = client.FindMissing(t.Context(), []executor.Digest{a, b, c})
	if err != nil || len(missing) != 2 || !slices.Contains(missing, b) {
		t.Fatalf("after restart missing = %v, %v", missing, err)
	}
	large, _ := executor.Copy(io.Discard, strings.NewReader("oversized"))
	if err := client.Upload(t.Context(), large, strings.NewReader("oversized")); err == nil {
		t.Fatal("oversized upload succeeded")
	}
}

func TestStartupCleansOnlyInterruptedExecutorWork(t *testing.T) {
	scratch := t.TempDir()
	stale := filepath.Join(scratch, "actions", "action-123", "src")
	unrelated := filepath.Join(scratch, "action-123", "keep")
	for _, dir := range []string{stale, unrelated, filepath.Join(scratch, "blobs")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	partial := filepath.Join(scratch, "blobs", "upload-123")
	if err := os.WriteFile(partial, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := native.New(t.TempDir(), scratch, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{stale, partial} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Errorf("stale %s: stat %v", name, err)
		}
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatal(err)
	}
}

// gatedReader stops an upload after the executor has begun reading it.
type gatedReader struct {
	entered chan struct{}
	resume  chan struct{}
	body    io.Reader
}

func (r *gatedReader) Read(p []byte) (int, error) {
	if r.entered != nil {
		close(r.entered)
		<-r.resume
		r.entered = nil
	}
	return r.body.Read(p)
}

func TestPendingUploadCountsTowardCap(t *testing.T) {
	handler, err := native.New(t.TempDir(), t.TempDir(), nil, native.WithScratchLimit(5))
	if err != nil {
		t.Fatal(err)
	}
	put := func(content string, r io.Reader) int {
		d, _ := executor.Copy(io.Discard, strings.NewReader(content))
		req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/exec/blobs/%s/%d", d.Hash, d.Size), r)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response.Code
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	done := make(chan int, 1)
	go func() {
		done <- put("first", &gatedReader{entered, resume, strings.NewReader("bad")})
	}()
	<-entered
	second := put("other", strings.NewReader("other"))
	close(resume)
	if first := <-done; first < 400 || second < 400 {
		t.Fatalf("invalid upload %d, competing upload %d", first, second)
	}
	if code := put("other", strings.NewReader("other")); code != 204 {
		t.Fatalf("retry after failed upload: %d", code)
	}
}
