package client

import (
	"io"
	"sync"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/warnlog"
)

// toolWarnings defers session lookup until a tool actually warns. Serial
// and dispatch can report problems without a tracing interceptor.
type toolWarnings struct {
	env  []string
	once sync.Once
	dst  io.Writer
}

func (w *toolWarnings) Write(p []byte) (int, error) {
	w.once.Do(func() { w.dst = warnlog.New(warningDir(w.env)) })
	return w.dst.Write(p)
}

func warningDir(env []string) string {
	var session conf.SessionEnv
	if err := envx.ParseEnviron(&session, env); err != nil {
		return ""
	}
	var id [16]byte
	if session.SessionDir == "" && session.Key == "" {
		parent, _ := tracectx.FromEnviron(env)
		if !parent.IsValid() {
			return ""
		}
		id = parent.TraceID()
	}
	return session.DirFor(id)
}
