// Package executor describes one content-addressed remote tool invocation.
package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// Digest identifies the SHA-256 and byte length of one blob.
type Digest struct {
	Hash string `json:"hash"`
	Size int64  `json:"sizeBytes"`
}

// WithContext checks cancellation between reads of a potentially large local file.
func WithContext(ctx context.Context, r io.Reader) io.Reader {
	return contextReader{ctx, r}
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Copy hashes the exact bytes copied to w.
func Copy(w io.Writer, r io.Reader) (Digest, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), r)
	return Digest{hex.EncodeToString(h.Sum(nil)), n}, err
}

func (d Digest) Valid() bool {
	if len(d.Hash) != 2*sha256.Size || d.Size < 0 || strings.ToLower(d.Hash) != d.Hash {
		return false
	}
	_, err := hex.DecodeString(d.Hash)
	return err == nil
}

// Verify copies a blob and checks its declared length and digest.
func (d Digest) Verify(w io.Writer, r io.Reader) error {
	if !d.Valid() {
		return fmt.Errorf("invalid digest")
	}
	limited := &io.LimitedReader{R: r, N: d.Size}
	got, err := Copy(w, limited)
	if err != nil {
		return err
	}
	var trailing [1]byte
	if _, err := io.ReadFull(r, trailing[:]); got != d || err != io.EOF {
		return fmt.Errorf("blob does not match digest %s", d.Hash)
	}
	return nil
}

// CompileOutput returns the staged path for a supported compiler output flag.
func CompileOutput(flag string) (string, bool) {
	switch flag {
	case "-o":
		return "out/pkg.a", true
	case "-asmhdr":
		return "out/asm.h", true
	default:
		return "", false
	}
}

type Command struct {
	Arguments   []string          `json:"arguments"`
	Environment map[string]string `json:"environment"`
}

// Action declares a compiler command and its complete input and output manifest.
type Action struct {
	ImportPath string            `json:"importPath,omitempty"`
	Command    Command           `json:"command"`
	Platform   map[string]string `json:"platform"`
	Inputs     map[string]Digest `json:"inputs"`
	Outputs    []string          `json:"outputs"`
	// LineDirectives maps each staged source's //line filenames
	// to the logical names produced by the recording compiler.
	LineDirectives map[string]map[string]string `json:"lineDirectives,omitempty"`
}

const (
	Tool    = "gobuildd.tool"
	Version = "gobuildd.version"
	Target  = "gobuildd.target"
)

var goRelease = regexp.MustCompile(`^go[1-9][0-9]*\.(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)|(beta|rc)[1-9][0-9]*)?$`)

// GoVersion extracts the release or prerelease from a full compiler probe
// for metrics and stats. It returns "" for malformed or overlong versions.
func GoVersion(probe string) string {
	rest, ok := strings.CutPrefix(probe, "compile version ")
	v, _, _ := strings.Cut(rest, " ")
	if !ok || len(v) > 32 || !goRelease.MatchString(v) {
		return ""
	}
	return v
}

// Result carries tool diagnostics and content addresses for completed outputs.
type Result struct {
	Status       string            `json:"status"`
	Fallback     bool              `json:"fallback"`
	Message      string            `json:"message,omitempty"`
	ExitCode     int               `json:"exitCode"`
	Stdout       []byte            `json:"stdout,omitempty"`
	Stderr       []byte            `json:"stderr,omitempty"`
	StdoutDigest *Digest           `json:"stdoutDigest,omitempty"`
	StderrDigest *Digest           `json:"stderrDigest,omitempty"`
	Outputs      map[string]Digest `json:"outputs,omitempty"`
	Missing      []Digest          `json:"missing,omitempty"`
}

const (
	OK                    = "ok"
	CompileError          = "compile_error"
	MissingInputs         = "missing_inputs"
	NoToolchain           = "no_toolchain"
	ExecFailed            = "exec_failed"
	InternalError         = "internal_error"
	RejectedResources     = "rejected_resources"
	QueueTimeout          = "queue_timeout"
	DiagnosticBlobsHeader = "X-Gobuildd-Diagnostic-Blobs"
	MaxDiagnosticBytes    = 1 << 20
	MaxMessageBytes       = 16 << 20
)

// Executor runs actions whose input blobs are already available.
type Executor interface {
	Execute(context.Context, Action) (Result, error)
}

type ExecuteRequest struct {
	Action   Action     `json:"action"`
	Deadline *time.Time `json:"deadline,omitempty"`
}

type FindMissingRequest struct {
	Digests []Digest `json:"digests"`
}

type FindMissingResponse struct {
	Missing []Digest `json:"missing"`
}
