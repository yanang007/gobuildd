package toolexec

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestToolFormat checks the cached debug/buildinfo lookup Exec uses: a Go
// binary gets the format of its Go version, anything else none, and a file
// that changes is read again.
func TestToolFormat(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := ForGoVersion(runtime.Version())
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent lookups, cached or not, agree.
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := toolFormat(self); got != want {
				t.Errorf("toolFormat(test binary) = %v, want %s", got, want.Name())
			}
		}()
	}
	wg.Wait()

	dir := t.TempDir()
	fake := filepath.Join(dir, "compile")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := toolFormat(fake); got != nil {
		t.Errorf("toolFormat(non-Go file) = %s, want nil", got.Name())
	}
	if got := toolFormat(filepath.Join(dir, "missing")); got != nil {
		t.Errorf("toolFormat(missing) = %s, want nil", got.Name())
	}
	if got := toolFormat(dir); got != nil {
		t.Errorf("toolFormat(directory) = %s, want nil", got.Name())
	}

	// Replacing the non-Go file with the Go binary changes size and mtime,
	// so the cached nil is not reused.
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fake, data, 0o755); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(fake, later, later); err != nil {
		t.Fatal(err)
	}
	if got := toolFormat(fake); got != want {
		t.Errorf("toolFormat(replaced file) = %v, want %s", got, want.Name())
	}
}
