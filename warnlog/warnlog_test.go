package warnlog_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/warnlog"
)

func TestWarnLogAppendsToWarningsFileInSessionDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "session")
	fmt.Fprintln(warnlog.New(dir), "first")
	fmt.Fprintln(warnlog.New(dir), "second") // another process
	got, err := os.ReadFile(filepath.Join(dir, "warnings.log"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "first\nsecond\n" {
		t.Errorf("warnings.log = %q, want both lines in order", got)
	}
}

func TestWarnLogStopsAt64KiBWithOneDroppedLine(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("w", 99) + "\n"
	for range 1000 { // 100 KB
		io.WriteString(warnlog.New(dir), line)
	}
	got, err := os.ReadFile(filepath.Join(dir, "warnings.log"))
	if err != nil {
		t.Fatal(err)
	}
	body, dropped, ok := strings.Cut(string(got), "gobuildd trace: further warnings dropped")
	if !ok || strings.Contains(dropped, "dropped") {
		t.Fatalf("want exactly one dropped line, got %d", strings.Count(string(got), "dropped"))
	}
	if len(body) > 64<<10 || len(body) < 64<<10-len(line) || strings.Trim(body, "w\n") != "" {
		t.Errorf("kept %d bytes of whole warning lines before the dropped line, want just under 64 KiB", len(body))
	}
	if strings.TrimSpace(dropped) != "" {
		t.Errorf("text after the dropped line: %q", dropped)
	}
}

func TestWarnLogWithoutSessionDirDropsSilently(t *testing.T) {
	if n, err := io.WriteString(warnlog.New(""), "lost\n"); err != nil || n != 5 {
		t.Errorf("Write = %d, %v; want 5, nil", n, err)
	}
}

func TestUnwritableSessionDropsSilently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := io.WriteString(warnlog.New(path), "lost\n"); err != nil || n != 5 {
		t.Errorf("Write = %d, %v; want 5, nil", n, err)
	}
}

func TestDrainBoundsReadAndRemovesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "warnings.log")
	if err := os.WriteFile(path, make([]byte, 128<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	warnlog.Drain(dir, &out)
	if want := 64<<10 + len("gobuildd trace: further warnings dropped\n"); out.Len() != want {
		t.Errorf("drained %d bytes, want %d", out.Len(), want)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("stat after Drain: %v", err)
	}
}
