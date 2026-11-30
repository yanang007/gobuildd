package executor_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
)

func TestScratchCASPutHasGet(t *testing.T) {
	dir := t.TempDir()
	cas, err := executor.OpenCAS(dir)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("hello executor")
	dg := executor.ComputeDigest(body)

	if cas.Has(dg) {
		t.Fatal("empty CAS should not have the digest")
	}
	if err := cas.Put(dg, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	if !cas.Has(dg) {
		t.Fatal("CAS should have the digest after Put")
	}

	path, ok := cas.Path(dg)
	if !ok {
		t.Fatal("Path should find the blob")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("content = %q, want %q", got, body)
	}
}

func TestScratchCASPutRejectsWrongDigest(t *testing.T) {
	dir := t.TempDir()
	cas, err := executor.OpenCAS(dir)
	if err != nil {
		t.Fatal(err)
	}
	wrong := executor.ComputeDigest([]byte("not the body"))
	err = cas.Put(wrong, bytes.NewReader([]byte("the body")))
	if err == nil {
		t.Fatal("Put should reject a body that does not match its digest")
	}
	if cas.Has(wrong) {
		t.Fatal("nothing should be stored after a rejected Put")
	}
	// No temp files are left behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "README" {
			t.Errorf("unexpected leftover %q", e.Name())
		}
	}
}

func TestScratchCASPutIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	cas, err := executor.OpenCAS(dir)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("same body")
	dg := executor.ComputeDigest(body)
	if err := cas.Put(dg, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	if err := cas.Put(dg, bytes.NewReader(body)); err != nil {
		t.Fatalf("second Put: %v", err)
	}
	path, _ := cas.Path(dg)
	if filepath.Dir(path) != dir && filepath.Dir(filepath.Dir(path)) != dir {
		t.Fatalf("blob path %q is not under %q", path, dir)
	}
}

func put(t *testing.T, cas *executor.CAS, body string) executor.Digest {
	t.Helper()
	dg := executor.ComputeDigest([]byte(body))
	if err := cas.Put(dg, strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	return dg
}

func TestScratchCASEvictsLeastRecentlyUsedAtCap(t *testing.T) {
	cas, err := executor.OpenCASLimit(t.TempDir(), 30)
	if err != nil {
		t.Fatal(err)
	}
	a := put(t, cas, strings.Repeat("a", 10))
	b := put(t, cas, strings.Repeat("b", 10))
	c := put(t, cas, strings.Repeat("c", 10))
	if cas.Size() != 30 {
		t.Fatalf("size = %d, want 30", cas.Size())
	}
	// Using a makes b the least recently used blob.
	if _, ok := cas.Path(a); !ok {
		t.Fatal("a missing")
	}
	d := put(t, cas, strings.Repeat("d", 10))

	if cas.Has(b) {
		t.Error("b, the least recently used blob, should be evicted")
	}
	for name, dg := range map[string]executor.Digest{"a": a, "c": c, "d": d} {
		if !cas.Has(dg) {
			t.Errorf("%s should be kept", name)
		}
	}
	if cas.Size() > 30 {
		t.Errorf("size = %d, over the cap", cas.Size())
	}
}

func TestScratchCASKeepsABlobLargerThanTheCap(t *testing.T) {
	cas, err := executor.OpenCASLimit(t.TempDir(), 5)
	if err != nil {
		t.Fatal(err)
	}
	big := put(t, cas, strings.Repeat("x", 20))
	if !cas.Has(big) {
		t.Error("the blob just stored must stay until the next upload")
	}
}

func TestScratchCASIndexSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	cas, err := executor.OpenCASLimit(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	a := put(t, cas, "first")
	again, err := executor.OpenCASLimit(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Has(a) || again.Size() != int64(len("first")) {
		t.Fatalf("reopened CAS: has=%v size=%d", again.Has(a), again.Size())
	}
}

func TestStagedBlobSurvivesEviction(t *testing.T) {
	dir := t.TempDir()
	cas, err := executor.OpenCASLimit(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	a := put(t, cas, strings.Repeat("a", 10))
	src, _ := cas.Path(a)
	staged := filepath.Join(t.TempDir(), "staged")
	if err := os.Link(src, staged); err != nil {
		t.Skipf("hard links unsupported: %v", err)
	}
	put(t, cas, strings.Repeat("b", 10)) // evicts a
	if cas.Has(a) {
		t.Fatal("a should be evicted")
	}
	if got, err := os.ReadFile(staged); err != nil || string(got) != strings.Repeat("a", 10) {
		t.Fatalf("staged copy lost: %q %v", got, err)
	}
}
