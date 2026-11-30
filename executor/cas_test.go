package executor_test

import (
	"bytes"
	"os"
	"path/filepath"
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
