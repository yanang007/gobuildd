package executor

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// HTTP routes of the executor protocol, as net/http ServeMux patterns. The
// messages mirror REAPI fields (ADR 0010); blobs travel as raw bytes on
// their own endpoints. The protocol is unversioned because client and server
// ship together (ADR 0008).
const (
	RouteMissing = "POST /exec/missing"      // find missing blobs
	RouteBlob    = "PUT /exec/blob/{digest}" // upload one blob
	RouteGetBlob = "GET /exec/blob/{digest}" // download one blob
	RouteExecute = "POST /exec/execute"      // run an action
	RouteStatus  = "GET /exec/status"        // resources in use and queue length
)

// Platform properties carried in an action. Custom properties use the
// "gobuildd." prefix (ADR 0010).
const (
	PropTool    = "gobuildd.tool"    // the tool to run; v1 accepts only ToolCompile
	PropVersion = "gobuildd.version" // the client's `<tool> -V=full` output
	PropGOOS    = "gobuildd.goos"    // target GOOS
	PropGOARCH  = "gobuildd.goarch"  // target GOARCH
	PropPackage = "gobuildd.package" // import path as toolexec.MatchImportPath returns it, for the resource rules
	// PropImportPath is TOOLEXEC_IMPORTPATH as the client got it, with a
	// test variant's " [p.test]" suffix, so the remote tool span has the
	// client tool span's name and gobuildd.package.
	PropImportPath = "gobuildd.import_path"
)

// ToolCompile is the only tool v1 dispatches.
const ToolCompile = "compile"

// EnvAllowlist names the only environment variables a dispatched compile
// gets: the target platform settings compile reads. The executor never
// inherits its own environment (ADR 0010).
var EnvAllowlist = []string{
	"GOOS", "GOARCH", "GOAMD64", "GOARM", "GOARM64", "GO386", "GOMIPS",
	"GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM", "GOEXPERIMENT", "GOFIPS140",
}

// FilterEnv returns the entries of env whose names are in EnvAllowlist.
func FilterEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && slices.Contains(EnvAllowlist, k) {
			out = append(out, kv)
		}
	}
	return out
}

// WireFile is one input or output file in a wire message.
type WireFile struct {
	Path   string `json:"path"`
	Digest string `json:"digest"` // lowercase hex sha256
	Size   int64  `json:"size"`
}

// WireOutput adds download parameters to an execute response only.
type WireOutput struct {
	WireFile
	Queries []Query `json:"queries,omitempty"`
}

// Query is one unescaped query parameter for a blob download.
type Query struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// MissingRequest asks which of digests the executor does not have.
type MissingRequest struct {
	Digests []string `json:"digests"` // lowercase hex
}

// MissingResponse lists the digests the executor is missing, a subset of the
// request in the same order.
type MissingResponse struct {
	Missing []string `json:"missing"`
}

// ExecuteRequest is a compile action to run. Its fields mirror REAPI Command,
// input files and Platform.
type ExecuteRequest struct {
	AcceptCacheRef bool              `json:"acceptCacheRef,omitempty"` // client can download through a cache reference
	Command        []string          `json:"command"`
	Env            []string          `json:"env"`
	Inputs         []WireFile        `json:"inputs"`
	Outputs        []string          `json:"outputs"`
	Toolchain      string            `json:"toolchain"`
	Platform       map[string]string `json:"platform,omitempty"`
	// TimeoutMillis is how long the client waits for queueing and
	// execution together; the server answers queue_timeout before then.
	TimeoutMillis int64 `json:"timeoutMillis,omitempty"`
	// QueueTimeoutNanos limits the resource wait when positive.
	QueueTimeoutNanos int64 `json:"queueTimeoutNanos,omitempty"`
}

// StatusResponse reports the executor's admission state.
type StatusResponse struct {
	Capacity map[string]int64 `json:"capacity"`
	InUse    map[string]int64 `json:"inUse"`
	Queue    int              `json:"queue"`
	Actions  int              `json:"actions"` // action directories present
}

// ExecuteResponse is how an action ended. It mirrors REAPI ExecuteResponse
// with gobuildd's status and fallback. Outputs name the blobs the client
// downloads; stdout and stderr come inline.
type ExecuteResponse struct {
	Status   string       `json:"status"`
	Fallback bool         `json:"fallback"`
	Message  string       `json:"message,omitempty"`
	ExitCode int          `json:"exitCode"`
	Stdout   []byte       `json:"stdout,omitempty"`
	Stderr   []byte       `json:"stderr,omitempty"`
	Outputs  []WireOutput `json:"outputs,omitempty"`
}

// EncodeDigest returns the lowercase hex form of a digest.
func EncodeDigest(d Digest) string { return hex.EncodeToString(d) }

// DecodeDigest parses a lowercase hex digest and checks its length.
func DecodeDigest(s string) (Digest, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("bad digest %q: %w", s, err)
	}
	if len(b) != DigestLen {
		return nil, fmt.Errorf("bad digest %q: want %d bytes, got %d", s, DigestLen, len(b))
	}
	return b, nil
}

// DigestLen is the length of a sha256 digest in bytes.
const DigestLen = 32

// goVersionRE is what GoVersion accepts as a metric label: a Go version and
// an optional experiment suffix, at most 64 bytes.
var goVersionRE = regexp.MustCompile(`^go[0-9][0-9A-Za-z.+_-]{0,40}( X:[0-9A-Za-z,_-]{1,20})?$`)

// GoVersion returns the version in a `compile -V=full` string ("compile
// version go1.25.12" -> "go1.25.12"). The string comes from the client, so
// anything that does not look like a Go version is "invalid", which keeps
// metric label values few and short.
func GoVersion(versionFull string) string {
	v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(versionFull), "compile version "))
	if goVersionRE.MatchString(v) {
		return v
	}
	return "invalid"
}
