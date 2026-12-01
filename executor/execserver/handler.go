package execserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/wire"
)

// maxRequestJSON bounds the JSON body of a missing or execute request.
const maxRequestJSON = 16 << 20

// Handler serves the executor protocol over a Runner and its Blobs.
type Handler struct {
	runner *Runner
	blobs  *Blobs
	mux    *http.ServeMux
	log    *log.Logger
	warned sync.Map // -V=full -> struct{}: no_toolchain already logged
	obs    Observer
	tracer trace.Tracer
}

// ActionEvent describes one finished execute request, for metrics.
type ActionEvent struct {
	Tool      string // the gobuildd.tool property
	GoVersion string // the version in the gobuildd.version property, e.g. "go1.25.12"
	GOOS      string
	GOARCH    string
	Result    string // "ok", or the failure status
	Timing    Timing
}

// Observer receives what the handler did, with the request it served, so a
// caller can label by the request's node tag.
type Observer interface {
	Action(r *http.Request, ev ActionEvent)
	InputBytes(r *http.Request, source string, n int64)
}

// WithObserver sends the handler's events to o.
func WithObserver(o Observer) HandlerOption { return func(h *Handler) { h.obs = o } }

// WithTracer records remote Execute attempts with the server's tracer.
func WithTracer(tracer trace.Tracer) HandlerOption {
	return func(h *Handler) { h.tracer = tracer }
}

// HandlerOption configures NewHandler.
type HandlerOption func(*Handler)

// WithLogger sends the handler's log lines to l instead of the standard
// logger.
func WithLogger(l *log.Logger) HandlerOption { return func(h *Handler) { h.log = l } }

// NewHandler returns the HTTP handler for the executor routes. A non-empty
// token is required on every route, as on /cache/*.
func NewHandler(runner *Runner, blobs *Blobs, token string, opts ...HandlerOption) *Handler {
	h := &Handler{runner: runner, blobs: blobs, mux: http.NewServeMux(), log: log.Default()}
	for _, o := range opts {
		o(h)
	}
	h.mux.Handle(executor.RouteMissing, wire.RequireToken(token, http.HandlerFunc(h.missing)))
	h.mux.Handle(executor.RouteBlob, wire.RequireToken(token, http.HandlerFunc(h.putBlob)))
	h.mux.Handle(executor.RouteGetBlob, wire.RequireToken(token, http.HandlerFunc(h.getBlob)))
	h.mux.Handle(executor.RouteExecute, wire.RequireToken(token, http.HandlerFunc(h.execute)))
	h.mux.Handle(executor.RouteStatus, wire.RequireToken(token, http.HandlerFunc(h.status)))
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, tracectx.ExtractHTTP(r))
}

func (h *Handler) missing(w http.ResponseWriter, r *http.Request) {
	var req executor.MissingRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	resp := executor.MissingResponse{Missing: []string{}}
	for _, s := range req.Digests {
		dg, err := executor.DecodeDigest(s)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !h.blobs.Has(dg) {
			resp.Missing = append(resp.Missing, s)
		}
	}
	writeJSON(w, resp)
}

func (h *Handler) putBlob(w http.ResponseWriter, r *http.Request) {
	dg, err := executor.DecodeDigest(r.PathValue("digest"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body := &countingReader{r: r.Body}
	if err := h.blobs.Put(dg, body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if h.obs != nil {
		h.obs.InputBytes(r, SourceUpload, body.n)
	}
	w.WriteHeader(http.StatusOK)
}

func (h *Handler) getBlob(w http.ResponseWriter, r *http.Request) {
	dg, err := executor.DecodeDigest(r.PathValue("digest"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f, err := h.blobs.Open(dg)
	if err != nil {
		http.Error(w, "blob not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	io.Copy(w, f)
}

func (h *Handler) execute(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var span trace.Span
	result := "invalid_request"
	if parent := trace.SpanContextFromContext(ctx); h.tracer != nil && parent.IsValid() && parent.IsRemote() && parent.IsSampled() {
		ctx, span = h.tracer.Start(ctx, "remote compile", trace.WithSpanKind(trace.SpanKindServer))
		defer func() {
			span.SetAttributes(attribute.String("gobuildd.exec.result", result))
			span.End()
		}()
	}
	var req executor.ExecuteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if pkg := req.Platform[executor.PropPackage]; span != nil && pkg != "" {
		span.SetName("remote compile " + pkg)
	}
	// The server runs only tools it has registered; in v1 that is compile.
	if tool := req.Platform[executor.PropTool]; tool != executor.ToolCompile {
		http.Error(w, fmt.Sprintf("unsupported tool %q", tool), http.StatusBadRequest)
		return
	}
	action := executor.Action{
		Command:   req.Command,
		Env:       executor.FilterEnv(req.Env),
		Outputs:   req.Outputs,
		Toolchain: req.Toolchain,
		Platform:  req.Platform,
		Timeout:   time.Duration(req.TimeoutMillis) * time.Millisecond,
	}
	for _, f := range req.Inputs {
		dg, err := executor.DecodeDigest(f.Digest)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		action.Inputs = append(action.Inputs, executor.File{Path: f.Path, Digest: dg, Size: f.Size})
	}

	res, tm, err := h.runner.RunTimed(ctx, action)
	if err != nil {
		res = executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}
	}
	if res.Status == executor.StatusNoToolchain {
		// One line per version: every compile of a build would repeat it.
		if _, dup := h.warned.LoadOrStore(req.Toolchain, struct{}{}); !dup {
			h.log.Printf("gobuildd-server: WARNING: executor: no toolchain for %q%s; install that Go version on this host",
				req.Toolchain, nodeTagSuffix(r))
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
		if err := h.blobs.Put(dg, bytes.NewReader(data)); err != nil {
			resp = executor.ExecuteResponse{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}
			break
		}
		resp.Outputs = append(resp.Outputs, executor.WireFile{Path: rel, Digest: executor.EncodeDigest(dg), Size: int64(len(data))})
	}
	result = resp.Status
	if result == "" {
		result = "ok"
	}
	if span != nil && span.IsRecording() {
		if tm.Queued {
			span.SetAttributes(attribute.Int64("gobuildd.exec.queue_ns", tm.Queue.Nanoseconds()))
		}
		if tm.Staged {
			span.SetAttributes(attribute.Int64("gobuildd.exec.stage_ns", tm.Stage.Nanoseconds()))
		}
		if tm.Ran {
			span.SetAttributes(attribute.Int64("gobuildd.exec.run_ns", tm.Run.Nanoseconds()))
		}
	}
	if h.obs != nil {
		h.obs.Action(r, ActionEvent{
			Tool:      req.Platform[executor.PropTool],
			GoVersion: executor.GoVersion(req.Toolchain),
			GOOS:      req.Platform[executor.PropGOOS],
			GOARCH:    req.Platform[executor.PropGOARCH],
			Result:    result,
			Timing:    tm,
		})
		for source, n := range tm.Inputs {
			h.obs.InputBytes(r, source, n)
		}
	}
	writeJSON(w, resp)
}

func (h *Handler) status(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.runner.Status())
}

func nodeTagSuffix(r *http.Request) string {
	if tag := wire.NodeTagOf(r); tag != "" {
		return " (node_tag=" + tag + ")"
	}
	return ""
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
