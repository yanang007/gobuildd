package gocache_test

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/yanang007/gocached/protocol/gocache"
)

func TestOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want gocache.Kind
	}{
		{"index", "go index v2\n\x00\x01rest", gocache.Index},
		{"index header only", "go index v2\n", gocache.Index},
		{"future index version", "go index v3\n\x00", gocache.Other},
		{"index without newline", "go index v2", gocache.Other},
		{"archive", "!<arch>\n__.PKGDEF ...", gocache.Archive},
		{"archive prefix cut short", "!<arch>", gocache.Other},
		{"test log", "# test log\ngetenv GOFLAGS\n", gocache.TestLog},
		{"test log lookalike", "# test logs\n", gocache.Other},
		{"empty", "", gocache.Empty},
		{"one byte", "!", gocache.Other},
		{"test output", "ok  \texample.com/x\t0.01s\n", gocache.Other},
	} {
		size := int64(len(tc.body))
		// Beside a TeeReader, fed one byte at a time to cross every boundary.
		h := gocache.NewHead(size)
		got, _ := io.ReadAll(io.TeeReader(iotest.OneByteReader(strings.NewReader(tc.body)), h))
		if string(got) != tc.body {
			t.Errorf("%s: tee read %q, want the content unchanged", tc.name, got)
		}
		if k := h.Kind(); k != tc.want {
			t.Errorf("%s: Kind after tee of %q = %q, want %q", tc.name, tc.body, k, tc.want)
		}
		// Filled ahead, then replayed with a MultiReader.
		r := iotest.HalfReader(strings.NewReader(tc.body))
		h = gocache.NewHead(size)
		if err := h.Fill(r); err != nil || h.Kind() != tc.want {
			t.Errorf("%s: Fill(%q): kind %q, err %v; want %q", tc.name, tc.body, h.Kind(), err, tc.want)
		}
		got, _ = io.ReadAll(io.MultiReader(bytes.NewReader(h.Bytes()), r))
		if string(got) != tc.body {
			t.Errorf("%s: replay after Fill %q, want %q", tc.name, got, tc.body)
		}
	}
}

func TestFillOfTruncatedContentFails(t *testing.T) {
	if err := gocache.NewHead(100).Fill(strings.NewReader("go in")); err == nil {
		t.Fatal("Fill of content shorter than its size and the head should fail")
	}
}

func TestSetOf(t *testing.T) {
	s := gocache.SetOf(gocache.TestLog, gocache.Index, "bogus")
	for _, k := range []gocache.Kind{gocache.Index, gocache.TestLog} {
		if !s.Has(k) {
			t.Errorf("SetOf lacks %s", k)
		}
	}
	for _, k := range []gocache.Kind{gocache.Archive, gocache.Empty, gocache.Other, "bogus"} {
		if s.Has(k) {
			t.Errorf("SetOf has %s", k)
		}
	}
}

func TestSetString(t *testing.T) {
	if got := gocache.SetOf(gocache.TestLog, gocache.Index).String(); got != "index,testlog" {
		t.Errorf("String() = %q", got)
	}
	if got := gocache.SetOf(gocache.All[:]...).String(); got != "index,archive,testlog,empty,other" {
		t.Errorf("all String() = %q", got)
	}
	if got := gocache.Set(0).String(); got != "none" {
		t.Errorf("empty String() = %q", got)
	}
}
