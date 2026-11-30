package executor

import (
	"crypto/sha256"
	"io"
	"os"
)

// ComputeDigest returns the sha256 of b.
func ComputeDigest(b []byte) Digest {
	sum := sha256.Sum256(b)
	return sum[:]
}

// DigestReader returns the sha256 of everything read from r and the number
// of bytes read.
func DigestReader(r io.Reader) (Digest, int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return nil, n, err
	}
	return h.Sum(nil), n, nil
}

// DigestFile returns the sha256 of the file at path and its size.
func DigestFile(path string) (Digest, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	return DigestReader(f)
}
