// Package executor dispatches compile actions to a remote executor and
// returns their results (ADR 0010).
//
// An Executor runs one compile action: the caller supplies the command, the
// input files by digest and the outputs it wants back, and the executor
// returns the outputs, the exit code and the tool's stdout and stderr.
//
// The API is unstable: it may change in any release, and the package may
// move to its own module.
package executor

import (
	"context"
	"io"
	"time"

	"github.com/yanang007/gobuildd/executor/cas"
)

// Digest is the sha256 of a blob, 32 bytes.
type Digest = cas.Digest

// File is one input of an action, addressed by its digest.
type File struct {
	Path   string // relative path under the input root, with "/" separators
	Digest Digest
	Size   int64
}

// Action is one compile to run remotely.
type Action struct {
	// Command is the compile command line, with every path rewritten to a
	// relative path under the input root.
	Command []string
	// Env is the allowlisted environment, as "KEY=value".
	Env []string
	// Inputs are the files the compile reads, including the rewritten
	// importcfg and embedcfg.
	Inputs []File
	// Outputs are the relative paths of the files the compile writes.
	Outputs []string
	// Toolchain is the exact `compile -V=full` output, the match key.
	Toolchain string
	// Platform holds the gobuildd.-prefixed properties: tool, version,
	// target and package.
	Platform map[string]string
	// Timeout bounds queueing and execution; zero means none.
	Timeout time.Duration
	// QueueTimeout optionally limits how long the action waits for resources.
	QueueTimeout time.Duration
}

// Result is how an action ended.
type Result struct {
	// Status is the failure class. Empty means the compile ran and exited
	// zero.
	Status string
	// Fallback reports whether the caller may compile locally instead.
	Fallback bool
	// Message is a human-readable reason, for the fallback attribute.
	Message string

	// ExitCode is the compile's exit code when it ran.
	ExitCode int
	// Stdout and Stderr are the compile's output, returned inline.
	Stdout, Stderr []byte
	// Outputs are the files the compile wrote, keyed by relative path.
	Outputs map[string][]byte
}

// Failure classes, as returned in Result.Status.
const (
	StatusCompileError      = "compile_error"
	StatusMissingInputs     = "missing_inputs"
	StatusExecFailed        = "exec_failed"
	StatusNoToolchain       = "no_toolchain"
	StatusRejectedResources = "rejected_resources"
	StatusQueueTimeout      = "queue_timeout"
	StatusInternalError     = "internal_error"
)

// Executor runs compile actions.
type Executor interface {
	// Execute runs action and returns its result. A network or protocol
	// error is returned as an error, which the caller treats as a fallback.
	Execute(ctx context.Context, action Action) (Result, error)
	// Missing reports which of the given digests the executor does not have,
	// so the caller uploads only those.
	Missing(ctx context.Context, digests []Digest) ([]Digest, error)
	// Upload stores exactly size bytes under digest. The caller owns r.
	Upload(ctx context.Context, digest Digest, size int64, r io.Reader) error
}
