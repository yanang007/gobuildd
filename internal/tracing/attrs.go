package tracing

import (
	"strconv"

	"github.com/yanang007/gobuildd/internal/rusage"
)

// Span attribute keys shared by the processes that write spans.
const (
	// ExitCodeAttr is the exit code of a command run by `trace exec`.
	ExitCodeAttr = "process.exit.code"

	// ActionIDAttr carries an action ID in go's build ID form, on both tool
	// spans and prog spans.
	ActionIDAttr = "gobuildd.action_id"

	// Tool span attributes.
	ToolAttr         = "gobuildd.tool"
	PackageAttr      = "gobuildd.package"
	OutputAttr       = "gobuildd.output"
	ToolExitCodeAttr = "gobuildd.exit_code"
	// DispatchAttr says where a compile ran when dispatch is on (ADR 0010):
	// "remote", "local" (not selected) or "fallback:<reason>".
	DispatchAttr = "gobuildd.dispatch"

	// Resource usage of a child process, with GOBUILDD_TRACE_RUSAGE: CPU
	// time in seconds (double) and peak memory in bytes (int).
	CPUUserAttr    = "gobuildd.cpu.user"
	CPUSystemAttr  = "gobuildd.cpu.system"
	MemoryPeakAttr = "gobuildd.memory.peak"
)

// ExitStatus is the status of a span around a process that ended with exit
// code code, or that could not run or be waited for (err): error when
// either is set, unset otherwise. The message is err's, or "exit status N".
func ExitStatus(code int, err error) Status {
	switch {
	case err != nil:
		return Status{Code: StatusError, Message: err.Error()}
	case code != 0:
		return Status{Code: StatusError, Message: "exit status " + strconv.Itoa(code)}
	}
	return Status{}
}

// UsageAttrs are the resource usage attributes of a child process: CPU
// user and system seconds, and peak memory when it is known.
func UsageAttrs(u rusage.Usage) []Attr {
	attrs := []Attr{
		{Key: CPUUserAttr, Value: Double(u.User.Seconds())},
		{Key: CPUSystemAttr, Value: Double(u.System.Seconds())},
	}
	if u.PeakMemory > 0 {
		attrs = append(attrs, Attr{Key: MemoryPeakAttr, Value: Int(u.PeakMemory)})
	}
	return attrs
}
