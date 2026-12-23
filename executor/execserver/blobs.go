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

	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
)

// Blobs resolves input blobs by digest. A lookup first checks the host
// GOCACHE output files, which are named by their sha256 and read only, and
// then the scratch CAS that holds every upload (ADR 0010). Uploaded inputs go
// only to the scratch CAS. The handler may publish finalized outputs in
// the cache independently.
type Blobs struct {
	host *disk.Cache // may be nil when no host GOCACHE is configured
	cas  *executor.CAS
}

// NewBlobs returns a Blobs over the host GOCACHE (nil for none) and the
// scratch CAS.
func NewBlobs(host *disk.Cache, cas *executor.CAS) *Blobs {
	return &Blobs{host: host, cas: cas}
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
