package executor

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// CAS is a content-addressed blob store on disk: a blob lives at a path
// derived from its digest, so an upload of the same content is idempotent.
// It is the server's scratch store for inputs that are not in the host
// GOCACHE (ADR 0010). It is safe for concurrent use.
//
// A blob with hex digest "ab…" lives at "<dir>/<digest>". The store is flat:
// scratch holds one build's inputs, not a whole cache, so sharding is not
// worth the eager directories it would leave behind.
type CAS struct {
	dir string
}

// OpenCAS opens or creates a scratch CAS rooted at dir.
func OpenCAS(dir string) (*CAS, error) {
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, err
	}
	return &CAS{dir: dir}, nil
}

// Dir returns the CAS root.
func (c *CAS) Dir() string { return c.dir }

// Path returns the absolute path of the blob with digest dg and whether it
// exists.
func (c *CAS) Path(dg Digest) (string, bool) {
	p := c.blobPath(dg)
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

// Has reports whether the CAS holds a blob with digest dg.
func (c *CAS) Has(dg Digest) bool {
	_, ok := c.Path(dg)
	return ok
}

// Put stores the blob read from r under dg. It verifies the content hashes
// to dg: a mismatch stores nothing and returns an error. A blob already
// present is left as is.
func (c *CAS) Put(dg Digest, r io.Reader) error {
	if c.Has(dg) {
		_, _ = io.Copy(io.Discard, r)
		return nil
	}
	dest := c.blobPath(dg)
	if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), "put-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	got, _, err := teeDigest(tmp, r)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if !equalDigest(got, dg) {
		return fmt.Errorf("cas: content digest %s does not match %s", EncodeDigest(got), EncodeDigest(dg))
	}
	if err := os.Rename(tmpName, dest); err != nil {
		// Lost a race with another Put of the same blob: that is fine.
		if c.Has(dg) {
			return nil
		}
		return err
	}
	return nil
}

// blobPath returns the on-disk path for digest dg.
func (c *CAS) blobPath(dg Digest) string {
	return filepath.Join(c.dir, EncodeDigest(dg))
}

// teeDigest copies r to w while computing r's sha256.
func teeDigest(w io.Writer, r io.Reader) (Digest, int64, error) {
	return DigestReader(io.TeeReader(r, w))
}

// equalDigest reports whether two digests are equal.
func equalDigest(a, b Digest) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
