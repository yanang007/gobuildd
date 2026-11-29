// Package native serves content-addressed compiler actions on the local machine.
package native

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

type server struct {
	admission *admission
	host      *gocache.Dir
	scratch   string
	compilers map[string]string // exact -V=full -> trusted native executable
}

type options struct{ capacity, defaultDemand, demandRules string }
type Option func(*options)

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
	var o options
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
	if err := os.MkdirAll(filepath.Join(scratch, "blobs"), 0700); err != nil {
		return nil, err
	}
	// The compiler resolves relative sources from its physical working directory.
	// A configured alias (including /var on macOS) must use that same prefix.
	scratch, err = filepath.EvalSymlinks(scratch)
	if err != nil {
		return nil, err
	}
	s := &server{admission: admission, host: cache, scratch: scratch, compilers: make(map[string]string)}
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			return nil, fmt.Errorf("executor GOROOT must be absolute: %q", root)
		}
		name := "compile"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		binary := filepath.Join(root, "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, name)
		version, err := probe(context.Background(), binary, []string{})
		if err != nil {
			return nil, fmt.Errorf("probe %s: %w", binary, err)
		}
		s.compilers[version] = binary
	}
	if len(s.compilers) == 0 {
		return nil, fmt.Errorf("executor needs a configured GOROOT")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /exec/find-missing", s.findMissing)
	mux.HandleFunc("GET /exec/blobs/{hash}/{size}", s.blob)
	mux.HandleFunc("PUT /exec/blobs/{hash}/{size}", s.blob)
	mux.HandleFunc("POST /exec/execute", s.execute)
	return &Handler{mux, admission}, nil
}

func probe(ctx context.Context, binary string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, binary, "-V=full")
	cmd.Env = env
	v, err := cmd.Output()
	return strings.TrimSpace(string(v)), err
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
func (s *server) open(d executor.Digest) (*os.File, error) {
	if !d.Valid() {
		return nil, fmt.Errorf("invalid blob digest")
	}
	id, _ := hex.DecodeString(d.Hash)
	for _, name := range []string{s.host.OutputFile(id), filepath.Join(s.scratch, "blobs", d.Hash)} {
		f, err := os.Open(name)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		fi, err := f.Stat()
		if err == nil && fi.Mode().IsRegular() && fi.Size() == d.Size {
			return f, nil
		}
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	return nil, os.ErrNotExist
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
		f, err := s.open(d)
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
		_, err = s.store(r.Body, &d)
		if err != nil {
			http.Error(w, "blob upload failed", 400)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	f, err := s.open(d)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Length", strconv.FormatInt(d.Size, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	io.Copy(w, f)
}

func (s *server) store(r io.Reader, want *executor.Digest) (executor.Digest, error) {
	dir := filepath.Join(s.scratch, "blobs")
	f, err := os.CreateTemp(dir, "upload-")
	if err != nil {
		return executor.Digest{}, err
	}
	defer os.Remove(f.Name())
	var d executor.Digest
	if want != nil {
		d = *want
		err = d.Verify(f, r)
	} else {
		d, err = executor.Copy(f, r)
	}
	closeErr := f.Close()
	if err != nil {
		return d, err
	}
	if closeErr != nil {
		return d, closeErr
	}
	return d, os.Rename(f.Name(), filepath.Join(dir, d.Hash))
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
	res := s.run(ctx, req.Action)
	if res.Fallback {
		log.Printf("executor: %s: %s (node_tag=%s)", res.Status, res.Message, wire.NodeTagOf(r))
	}
	reply(w, res)
}
