// Package native serves content-addressed compiler actions on the local machine.
package native

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

type server struct {
	metrics    *execMetrics
	admission  *admission
	host       *gocache.Dir
	actions    string
	cas        *scratchCAS
	candidates []string
	compilers  map[string]string // exact -V=full -> trusted native executable
}

type options struct {
	registry                             *prometheus.Registry
	scratchLimit                         int64
	capacity, defaultDemand, demandRules string
}

// Option configures a native executor.
type Option func(*options)

// WithMetrics registers executor instrumentation with the server's registry.
// A nil registry disables collection.
func WithMetrics(reg *prometheus.Registry) Option {
	return func(o *options) { o.registry = reg }
}

// WithScratchLimit sets the total bytes available to the scratch CAS.
func WithScratchLimit(bytes int64) Option {
	return func(o *options) { o.scratchLimit = bytes }
}

// WithAdmission configures capacity and demand with comma-separated name=units
// assignments. Rules are a JSON array of {match,demand} objects in priority order.
func WithAdmission(capacity, defaultDemand, demandRules string) Option {
	return func(o *options) { o.capacity, o.defaultDemand, o.demandRules = capacity, defaultDemand, demandRules }
}

// Handler serves executor requests and exposes their current resource usage.
type Handler struct {
	http.Handler
	admission *admission
}

// Resources returns a consistent snapshot of all admission dimensions.
func (h *Handler) Resources() ResourceSnapshot { return h.admission.snapshot() }

// New opens the host cache, scratch CAS and configured compiler registry.
func New(host, scratch string, roots []string, opts ...Option) (*Handler, error) {
	o := options{scratchLimit: DefaultScratchLimit}
	for _, opt := range opts {
		opt(&o)
	}
	admission, err := newAdmission(o.capacity, o.defaultDemand, o.demandRules)
	if err != nil {
		return nil, err
	}
	cache, err := gocache.Open(host)
	if err != nil {
		return nil, err
	}
	scratch, err = filepath.Abs(scratch)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(scratch, 0700); err != nil {
		return nil, err
	}
	// The compiler resolves relative sources from its physical working directory.
	// A configured alias (including /var on macOS) must use that same prefix.
	scratch, err = filepath.EvalSymlinks(scratch)
	if err != nil {
		return nil, err
	}
	blobs, err := scratchDir(scratch, "blobs")
	if err != nil {
		return nil, err
	}
	actions, err := scratchDir(scratch, "actions")
	if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(actions)
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		if dir.IsDir() && strings.HasPrefix(dir.Name(), "action-") {
			if err := os.RemoveAll(filepath.Join(actions, dir.Name())); err != nil {
				return nil, err
			}
		}
	}
	cas, err := openScratch(blobs, o.scratchLimit)
	if err != nil {
		return nil, err
	}
	registry, err := discover(roots)
	if err != nil {
		return nil, err
	}
	s := &server{admission: admission, host: cache, cas: cas, actions: actions, compilers: registry}
	if o.registry != nil {
		s.metrics = newExecMetrics(o.registry, admission)
	}
	log.Printf("executor: registered %d toolchains", len(registry))
	for _, version := range slices.Sorted(maps.Keys(registry)) {
		log.Printf("executor: %s at %s", version, registry[version])
		s.candidates = append(s.candidates, registry[version])
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /exec/find-missing", s.findMissing)
	mux.HandleFunc("GET /exec/blobs/{hash}/{size}", s.blob)
	mux.HandleFunc("PUT /exec/blobs/{hash}/{size}", s.blob)
	mux.HandleFunc("POST /exec/execute", s.execute)
	return &Handler{mux, admission}, nil
}

// scratchDir rejects symlinked subdirectories before cleanup or eviction.
func scratchDir(root, name string) (string, error) {
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("executor scratch directory %s must be a directory", dir)
	}
	return dir, nil
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, executor.MaxMessageBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid request", 400)
		return false
	}
	return true
}

func reply(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

// open pins a regular file until the caller finishes streaming it.
func (s *server) open(d executor.Digest) (io.ReadCloser, string, error) {
	if !d.Valid() {
		return nil, "", fmt.Errorf("invalid blob digest")
	}
	id, _ := hex.DecodeString(d.Hash)
	f, err := os.Open(s.host.OutputFile(id))
	if err == nil {
		info, err := f.Stat()
		if err == nil && info.Mode().IsRegular() && info.Size() == d.Size {
			return f, "gocache", nil
		}
		f.Close()
		if err != nil {
			return nil, "", err
		}
	} else if !os.IsNotExist(err) {
		return nil, "", err
	}
	blob, err := s.cas.open(d)
	return blob, "cas", err
}

func (s *server) findMissing(w http.ResponseWriter, r *http.Request) {
	var req executor.FindMissingRequest
	if !decode(w, r, &req) {
		return
	}
	var res executor.FindMissingResponse
	for _, d := range req.Digests {
		if !d.Valid() {
			http.Error(w, "invalid digest", 400)
			return
		}
		f, _, err := s.open(d)
		if os.IsNotExist(err) {
			res.Missing = append(res.Missing, d)
			continue
		}
		if err != nil {
			http.Error(w, "CAS unavailable", 500)
			return
		}
		f.Close()
	}
	reply(w, res)
}

func (s *server) blob(w http.ResponseWriter, r *http.Request) {
	size, err := strconv.ParseInt(r.PathValue("size"), 10, 64)
	d := executor.Digest{Hash: r.PathValue("hash"), Size: size}
	if err != nil || !d.Valid() {
		http.Error(w, "invalid digest", 400)
		return
	}
	if r.Method == "PUT" {
		if r.ContentLength >= 0 && r.ContentLength != d.Size {
			http.Error(w, "incorrect length", 400)
			return
		}
		err = s.cas.upload(d, r.Body)
		if err != nil {
			http.Error(w, "blob upload failed", 400)
			return
		}
		if s.metrics != nil {
			s.metrics.inputBytes.WithLabelValues("upload", wire.NodeTagOf(r)).Add(float64(d.Size))
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	f, _, err := s.open(d)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Length", strconv.FormatInt(d.Size, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	io.Copy(w, f)
}

func fail(status string, err error) executor.Result {
	return executor.Result{Status: status, Fallback: true, Message: err.Error()}
}

func (s *server) execute(w http.ResponseWriter, r *http.Request) {
	var req executor.ExecuteRequest
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.Deadline != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, *req.Deadline)
		defer cancel()
	}
	tag := wire.NodeTagOf(r)
	res := s.run(ctx, req.Action, tag, r.Header.Get(executor.DiagnosticBlobsHeader) == "1")
	if s.metrics != nil {
		s.metrics.action(req.Action, tag, res.Status)
	}
	if res.Fallback {
		log.Printf("executor: WARNING: %s: %s (node_tag=%s)", res.Status, res.Message, tag)
	}
	reply(w, res)
}
