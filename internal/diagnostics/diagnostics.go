// Package diagnostics scopes the process logger to a client command.
package diagnostics

import (
	"io"
	"log"
	"log/slog"

	"github.com/yanang007/gobuildd/warnlog"
)

// Install routes runtime warnings to dst. Call once at command entry
// (never concurrently) and defer the returned function to restore both
// slog and the standard log bridge that slog.SetDefault replaces.
func Install(dst io.Writer, prefix string) func() {
	prev, writer, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(warnlog.NewHandler(dst, prefix)))
	return func() {
		slog.SetDefault(prev)
		log.SetOutput(writer)
		log.SetFlags(flags)
	}
}
