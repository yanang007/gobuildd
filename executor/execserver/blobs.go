// Package execserver is the server side of remote compile dispatch
// (ADR 0010): a blob store that reads the host GOCACHE and a scratch CAS, a
// toolchain registry keyed by `compile -V=full`, an action runner that
// stages each action in its own directory, and the HTTP handler that ties
// them together behind the executor protocol.
//
// The API is unstable: it may change in any release.
package execserver

import (
	"io"
	"os"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/internal/legacycache"
	"github.com/yanang007/gobuildd/internal/legacycache/disk"
)

// Blobs resolves input blobs by digest. A lookup first checks the host
// GOCACHE output files, which are named by their sha256 and read only, and
// then the scratch CAS that holds every upload (ADR 0010). Uploaded inputs go
// only to the scratch CAS. The handler may publish finalized outputs in
// the cache independently.
type Blobs struct {
	host     outputFiles
	archives archiveStore
	cas      *executor.CAS
}

// Host-built inputs have no executor action ID. A local backend may also
// expose its content paths for read-only input lookups.
type outputFiles interface {
	OutputFile([]byte) string
}

// NewBlobs shares the cache server's local backend. A standalone executor
// with no backend opens the configured cache directory once at startup.
func NewBlobs(local cache.Backend, cas *executor.CAS) (*Blobs, error) {
	// Callers of the former *disk.Cache API may pass an unset disk pointer.
	if local == nil || local == (*disk.Cache)(nil) {
		var cfg conf.CacheDirEnv
		if err := envx.ParseEnviron(&cfg, os.Environ()); err != nil {
			return nil, err
		}
		if err := cfg.Resolve(); err != nil {
			return nil, err
		}
		d, err := disk.New(cfg.Dir)
		if err != nil {
			return nil, err
		}
		local = d
	}
	host, _ := local.(outputFiles)
	return &Blobs{host: host, archives: archiveStore{local}, cas: cas}, nil
}

// Where a blob was found, for the input bytes metric.
const (
	SourceGOCACHE = "gocache"
	SourceCAS     = "cas"
	SourceUpload  = "upload"
)

// Path returns the absolute path of the blob with digest dg and whether it
// was found, checking the host GOCACHE first and then the scratch CAS.
func (b *Blobs) Path(dg executor.Digest) (string, bool) {
	p, _, ok := b.PathSource(dg)
	return p, ok
}

// PathSource is Path that also reports where the blob was found:
// SourceGOCACHE or SourceCAS.
func (b *Blobs) PathSource(dg executor.Digest) (path, source string, ok bool) {
	if b.host != nil {
		p := b.host.OutputFile(dg)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, SourceGOCACHE, true
		}
	}
	path, ok = b.cas.Path(dg)
	return path, SourceCAS, ok
}

// Has reports whether a blob with digest dg is available.
func (b *Blobs) Has(dg executor.Digest) bool {
	_, ok := b.Path(dg)
	return ok
}

// Put stores a blob in the scratch CAS under dg, verifying its content.
func (b *Blobs) Put(dg executor.Digest, r io.Reader) error {
	return b.cas.Put(dg, r)
}

// Open opens the blob with digest dg for reading.
func (b *Blobs) Open(dg executor.Digest) (io.ReadCloser, error) {
	p, ok := b.Path(dg)
	if !ok {
		return nil, os.ErrNotExist
	}
	return os.Open(p)
}
