package tracing_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/tracing"
	"github.com/yanang007/gobuildd/warnlog"
)

func TestExportPrintsAndRemovesWarningsLog(t *testing.T) {
	for _, withSpans := range []bool{true, false} {
		base := t.TempDir()
		dir := filepath.Join(base, "session")
		fmt.Fprintln(warnlog.New(dir), "gobuildd toolexec: after hook: disk full")
		exp := &memExporter{}
		var warn strings.Builder
		cfg := tracing.Config{BaseDir: base, Exporters: []tracing.Exporter{exp}, Report: &warn}
		if withSpans {
			if err := tracing.WriteSpool(dir, []tracing.Span{{TraceID: [16]byte{1}, SpanID: [8]byte{1}, Name: "build"}}); err != nil {
				t.Fatal(err)
			}
		}
		if err := cfg.Export(dir); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(warn.String(), "gobuildd toolexec: after hook: disk full\n") {
			t.Errorf("spans=%v: export printed %q, want the logged warning", withSpans, warn.String())
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("spans=%v: session dir still there after export: %v", withSpans, err)
		}
	}
}

func TestExportDrainsWarningsBeforeFailedExport(t *testing.T) {
	dir := t.TempDir()
	if err := tracing.WriteSpool(dir, []tracing.Span{{TraceID: [16]byte{1}, SpanID: [8]byte{1}, Name: "build"}}); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(warnlog.New(dir), "once")
	var out strings.Builder
	// A directory cannot be opened for appending the exported spans.
	cfg := tracing.Config{Report: &out, Exporters: []tracing.Exporter{tracing.FileExporter{Path: t.TempDir()}}}
	if err := cfg.Export(dir); err == nil || out.String() != "once\n" {
		t.Fatalf("first export = %q, %v", out.String(), err)
	}
	out.Reset()
	cfg.Exporters = []tracing.Exporter{&memExporter{}}
	if err := cfg.Export(dir); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Contains(got, "once") || !strings.Contains(got, "exported 1 spans") {
		t.Errorf("warnings after retry = %q", got)
	}
}
