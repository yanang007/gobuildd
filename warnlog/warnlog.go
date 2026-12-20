// Package warnlog collects warnings from tools that must leave stderr
// untouched. Go caches compiler output and replays it on cache hits.
package warnlog

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
)

const (
	warningsFile    = "warnings.log"
	warningsLimit   = 64 << 10
	warningsDropped = "gobuildd trace: further warnings dropped\n"
)

// New returns a writer that appends to warnings.log in session directory
// dir, creating both when missing, and stops at a 64 KiB cap. With dir
// empty, or when the file cannot be written, warnings are dropped. Write
// never fails, so a warning can never fail the caller. Each Write is meant
// to be one whole warning; concurrent processes may overshoot the cap a
// little.
func New(dir string) io.Writer {
	if dir == "" {
		return io.Discard
	}
	return writer(filepath.Join(dir, warningsFile))
}

type writer string

func (path writer) Write(p []byte) (int, error) {
	if err := os.MkdirAll(filepath.Dir(string(path)), 0o777); err != nil {
		return len(p), nil
	}
	f, err := os.OpenFile(string(path), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return len(p), nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return len(p), nil
	}
	switch size := fi.Size(); {
	case endsWithDropped(string(path), size):
	case size+int64(len(p)) > warningsLimit:
		f.WriteString(warningsDropped)
	default:
		f.Write(p)
	}
	return len(p), nil
}

// endsWithDropped reports whether the file at path, of the given size,
// already ends with warningsDropped.
func endsWithDropped(path string, size int64) bool {
	n := int64(len(warningsDropped))
	if size < n {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	tail := make([]byte, n)
	if _, err := f.ReadAt(tail, size-n); err != nil {
		return false
	}
	return bytes.Equal(tail, []byte(warningsDropped))
}

// Drain copies up to 64 KiB plus the truncation notice from warnings.log
// to dst and removes the file, even if dst is nil or fails. Call it after
// all writers have finished. An empty dir disables both New and Drain.
func Drain(dir string, dst io.Writer) {
	if dir == "" {
		return
	}
	path := filepath.Join(dir, warningsFile)
	f, err := os.Open(path)
	if err != nil {
		return
	}
	if dst != nil {
		io.Copy(dst, io.LimitReader(f, warningsLimit+int64(len(warningsDropped))))
	}
	f.Close()
	os.Remove(path)
}
