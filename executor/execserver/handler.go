// Package execserver runs remote compile actions with an injected CAS,
// a registry of installed toolchains and a private directory per action.
// It serves the executor protocol over HTTP (ADR 0010).
//
// The API is unstable and may change in any release.
package execserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/cas"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/reqtrace"
)

// maxRequestJSON bounds the JSON body of a missing or execute request.
const maxRequestJSON = 16 << 20

// Handler serves the executor protocol over a Runner and its CAS.
type Handler struct {
	runner       *Runner
	mux          *http.ServeMux
	log          *log.Logger
	warned       sync.Map // -V=full -> struct{}: no_toolchain already logged
	obs          Observer
	skipArchives bool
}

// ActionEvent describes one finished execute request, for metrics.
type ActionEvent struct {
	Tool      string // the gobuildd.tool property
	GoVersion string // the version in the gobuildd.version property, e.g. "go1.25.12"
	GOOS      string
	GOARCH    string
	Result    string // "ok", or the failure status
	Timing    Timing
	TraceID   string // trace ID of the request span in hex, empty without a trace
}

// Observer receives what the handler did, with the request it served, so a
// caller can label by the request's node tag.
type Observer interface {
	Action(r *http.Request, ev ActionEvent)
	InputBytes(r *http.Request, source string, n int64)
}

// WithSkipArchives keeps compiled archives in scratch storage only when skip is true.
func WithSkipArchives(skip bool) HandlerOption { return func(h *Handler) { h.skipArchives = skip } }

// WithObserver sends the handler's events to o.
func WithObserver(o Observer) HandlerOption { return func(h *Handler) { h.obs = o } }

// HandlerOption configures NewHandler.
type HandlerOption func(*Handler)

// WithLogger sends the handler's log lines to l instead of the standard
// logger.
func WithLogger(l *log.Logger) HandlerOption { return func(h *Handler) { h.log = l } }

// NewHandler returns the HTTP handler for the executor routes. A non-empty
// token is required on every route, as on /cache/*.
func NewHandler(runner *Runner, token string, opts ...HandlerOption) *Handler {
	h := &Handler{runner: runner, mux: http.NewServeMux(), log: log.Default()}
	for _, o := range opts {
		o(h)
	}
	reqtrace.Handle(h.mux, executor.RouteMissing, wire.RequireToken(token, http.HandlerFunc(h.missing)))
	reqtrace.Handle(h.mux, executor.RouteBlob, wire.RequireToken(token, http.HandlerFunc(h.putBlob)))
	reqtrace.Handle(h.mux, executor.RouteGetBlob, wire.RequireToken(token, http.HandlerFunc(h.getBlob)))
	reqtrace.Handle(h.mux, executor.RouteExecute, wire.RequireToken(token, http.HandlerFunc(h.execute)))
	reqtrace.Handle(h.mux, executor.RouteStatus, wire.RequireToken(token, http.HandlerFunc(h.status)))
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

func (h *Handler) missing(w http.ResponseWriter, r *http.Request) {
	var req executor.MissingRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	digests := make([]cas.Digest, 0, len(req.Digests))
	for _, s := range req.Digests {
		dg, err := executor.DecodeDigest(s)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		digests = append(digests, dg)
	}
	missing, err := h.runner.store.Missing(r.Context(), digests, cas.Input)
	if err != nil {
		http.Error(w, "input lookup failed", http.StatusInternalServerError)
		return
	}
	resp := executor.MissingResponse{Missing: make([]string, len(missing))}
	for i, dg := range missing {
		resp.Missing[i] = executor.EncodeDigest(dg)
	}
	writeJSON(w, resp)
}

func (h *Handler) putBlob(w http.ResponseWriter, r *http.Request) {
	dg, err := executor.DecodeDigest(r.PathValue("digest"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.ContentLength < 0 {
		http.Error(w, "upload requires Content-Length", http.StatusLengthRequired)
		return
	}
	body := &countingReader{r: r.Body}
	if err := h.runner.store.Put(r.Context(), dg, r.ContentLength, body, cas.Input); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Put verifies new content, but a deduplicating store may not read
	// the body at all. Verify that upload here and count it just once.
	if body.n == 0 {
		got, n, err := executor.DigestReader(r.Body)
		if err != nil || !bytes.Equal(got, dg) {
			http.Error(w, "upload digest mismatch", http.StatusBadRequest)
			return
		}
		body.n = n
	}
	if body.n != r.ContentLength {
		http.Error(w, "upload size mismatch", http.StatusBadRequest)
		return
	}
	if h.obs != nil {
		h.obs.InputBytes(r, "upload", body.n)
	}
	w.WriteHeader(http.StatusOK)
}

func (h *Handler) getBlob(w http.ResponseWriter, r *http.Request) {
	dg, err := executor.DecodeDigest(r.PathValue("digest"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["ref"]) > 1 {
		http.Error(w, "bad archive query", http.StatusBadRequest)
		return
	}
	if query.Has("ref") {
		h.serveArchive(w, r, query.Get("ref"))
		return
	}
	f, err := h.runner.store.Open(r.Context(), dg, cas.Output)
	if err != nil {
		http.Error(w, "blob not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	io.Copy(w, f)
}

func (h *Handler) execute(w http.ResponseWriter, r *http.Request) {
	var req executor.ExecuteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// The server runs only tools it has registered; in v1 that is compile.
	if tool := req.Platform[executor.PropTool]; tool != executor.ToolCompile {
		http.Error(w, fmt.Sprintf("unsupported tool %q", tool), http.StatusBadRequest)
		return
	}
	action := executor.Action{
		Command:      req.Command,
		Env:          executor.FilterEnv(req.Env),
		Outputs:      req.Outputs,
		Toolchain:    req.Toolchain,
		Platform:     req.Platform,
		Timeout:      time.Duration(req.TimeoutMillis) * time.Millisecond,
		QueueTimeout: time.Duration(req.QueueTimeoutNanos),
	}
	for _, f := range req.Inputs {
		dg, err := executor.DecodeDigest(f.Digest)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		action.Inputs = append(action.Inputs, executor.File{Path: f.Path, Digest: dg, Size: f.Size})
	}

	res, tm, err := h.runner.RunTimed(r.Context(), action)
	if err != nil {
		res = executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}
	}
	if h.obs != nil {
		result := res.Status
		if result == "" {
			result = "ok"
		}
		h.obs.Action(r, ActionEvent{
			Tool:      req.Platform[executor.PropTool],
			GoVersion: executor.GoVersion(req.Toolchain),
			GOOS:      req.Platform[executor.PropGOOS],
			GOARCH:    req.Platform[executor.PropGOARCH],
			Result:    result,
			Timing:    tm,
			TraceID:   reqtrace.TraceID(r.Context()),
		})
	}
	if res.Status == executor.StatusNoToolchain {
		// One line per version: every compile of a build would repeat it.
		if _, dup := h.warned.LoadOrStore(req.Toolchain, struct{}{}); !dup {
			h.log.Printf("gobuildd-server: WARNING: executor: no toolchain for %q%s; install that Go version on this host",
				req.Toolchain, logSuffix(r))
		}
	}
	resp := executor.ExecuteResponse{
		Status:   res.Status,
		Fallback: res.Fallback,
		Message:  res.Message,
		ExitCode: res.ExitCode,
		Stdout:   res.Stdout,
		Stderr:   res.Stderr,
	}
	for _, rel := range req.Outputs {
		data, ok := res.Outputs[rel]
		if !ok {
			continue
		}
		dg := executor.ComputeDigest(data)
		out := executor.WireOutput{WireFile: executor.WireFile{
			Path: rel, Digest: executor.EncodeDigest(dg), Size: int64(len(data)),
		}}
		if req.AcceptCacheRef && !h.skipArchives {
			if ref := h.cacheArchive(r, action, rel, data); ref != "" {
				out.Queries = []executor.Query{{Key: "ref", Value: ref}}
			}
		}
		if len(out.Queries) == 0 {
			if err := h.runner.store.Put(r.Context(), dg, int64(len(data)), bytes.NewReader(data), cas.Output); err != nil {
				resp = executor.ExecuteResponse{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}
				break
			}
		}
		resp.Outputs = append(resp.Outputs, out)
	}
	writeJSON(w, resp)
}

func (h *Handler) status(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.runner.Status())
}

// logSuffix names, for a log line about r, the node tag r carries and the
// trace of its request span, when present: " (node_tag=x trace_id=y)". The
// server's request-span middleware puts the span in r's context; the
// handler never parses traceparent itself. Every log line the handler
// emits while serving a request ends with it.
func logSuffix(r *http.Request) string {
	return reqtrace.LogSuffix(r.Context(), wire.NodeTagOf(r))
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxRequestJSON)).Decode(v); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
