package execserver

import (
	"go.opentelemetry.io/otel/trace"

	toolusage "github.com/yanang007/gobuildd/executor/rusage"
	toolspan "github.com/yanang007/gobuildd/executor/tracing"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// CompileHandler returns the Handler the server runs each compile through:
// the interceptor chain the client uses, tracing then rusage then
// toolexec.Exec. Spans are recorded through tp, so a compile's span has the
// client tool span's name and attributes plus CPU and peak memory. Neither
// interceptor writes to the compile's stdout or stderr, as
// RunnerOptions.Handler requires.
func CompileHandler(tp trace.TracerProvider) toolexec.Handler {
	return toolexec.Chain(toolexec.Exec,
		toolspan.Interceptor(tp, toolspan.Options{}),
		toolusage.Interceptor(),
	)
}
