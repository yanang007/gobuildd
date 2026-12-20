package warnlog

import (
	"context"
	"io"
	"log/slog"
	"time"
)

// NewHandler returns a concurrent-safe handler for WARN and higher.
// Each record is one write to w: a fixed prefix (including any desired
// separator) followed by slog.TextHandler output without time or source.
// Use a trusted, single-line prefix. For example, a toolexec program can
// install slog.New(warnlog.NewHandler(warnlog.New(dir), "mytool: "))
// with slog.SetDefault before running its interceptors.
func NewHandler(w io.Writer, prefix string) slog.Handler {
	if prefix != "" {
		w = prefixed{w, prefix}
	}
	return handler{slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelWarn})}
}

type handler struct{ slog.Handler }

func (h handler) Handle(ctx context.Context, r slog.Record) error {
	// Omit just the built-in timestamp, retaining user attributes named time.
	r.Time = time.Time{}
	return h.Handler.Handle(ctx, r)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(attrs)}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{h.Handler.WithGroup(name)}
}

// TextHandler serializes writes across all derived loggers.
type prefixed struct {
	w      io.Writer
	prefix string
}

func (p prefixed) Write(b []byte) (int, error) {
	line := make([]byte, 0, len(p.prefix)+len(b))
	line = append(line, p.prefix...)
	n, err := p.w.Write(append(line, b...))
	return max(0, n-len(p.prefix)), err
}
