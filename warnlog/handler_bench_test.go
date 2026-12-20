package warnlog_test

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/yanang007/gobuildd/warnlog"
)

func BenchmarkWarning(b *testing.B) {
	logger := func(w io.Writer) *slog.Logger {
		return slog.New(warnlog.NewHandler(w, "gobuildd toolexec: "))
	}
	discard := logger(io.Discard)
	b.Run("Disabled", func(b *testing.B) {
		for b.Loop() {
			discard.Info("skipped")
		}
	})
	b.Run("NoSession", func(b *testing.B) {
		log := logger(warnlog.New(""))
		for b.Loop() {
			log.Warn("fallback")
		}
	})
	b.Run("Plain", func(b *testing.B) {
		for b.Loop() {
			discard.Warn("fallback")
		}
	})
	b.Run("Structured", func(b *testing.B) {
		for b.Loop() {
			discard.Warn("fallback", "tool", "compile", "group", 1)
		}
	})
	b.Run("Grouped", func(b *testing.B) {
		job := discard.WithGroup("job")
		for b.Loop() {
			job.Warn("fallback", "tool", "compile", "group", 1)
		}
	})
	b.Run("FileAppend", func(b *testing.B) {
		dir := b.TempDir()
		log := logger(warnlog.New(dir))
		path := filepath.Join(dir, "warnings.log")
		// Check and reset in batches, well below the 64 KiB cap.
		const line = "gobuildd toolexec: level=WARN msg=fallback\n"
		check := func(n int) {
			info, err := os.Stat(path)
			if err != nil {
				b.Fatal(err)
			}
			if info.Size() != int64(n*len(line)) {
				b.Fatalf("expected %d appends, got %d bytes", n, info.Size())
			}
		}
		n := 0
		for b.Loop() {
			if n == 1024 {
				b.StopTimer()
				check(n)
				if err := os.Truncate(path, 0); err != nil {
					b.Fatal(err)
				}
				n = 0
				b.StartTimer()
			}
			log.Warn("fallback")
			n++
		}
		check(n)
	})
	b.Run("FileFull", func(b *testing.B) {
		dir := b.TempDir()
		log := logger(warnlog.New(dir))
		path := filepath.Join(dir, "warnings.log")
		if err := os.WriteFile(path, make([]byte, 64<<10), 0o600); err != nil {
			b.Fatal(err)
		}
		log.Warn("fallback") // Write the single truncation notice before timing.
		for b.Loop() {
			log.Warn("fallback")
		}
		info, err := os.Stat(path)
		if err != nil {
			b.Fatal(err)
		}
		if info.Size() != 64<<10+int64(len("gobuildd trace: further warnings dropped\n")) {
			b.Fatalf("unexpected full log size %d", info.Size())
		}
	})
}
