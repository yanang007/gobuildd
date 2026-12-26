package execserver

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/cas"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

const cacheRef = "cache:"

// archiveID reads the build ID from the first member of a gc archive.
// Restrict rewriting to the standard 20-character action/content pair.
func archiveID(header []byte) string {
	lines := bytes.SplitN(header[:min(len(header), 1024)], []byte("\n"), 5)
	if len(lines) < 5 || string(lines[0]) != "!<arch>" || !bytes.HasPrefix(lines[1], []byte("__.PKGDEF")) || !bytes.HasPrefix(lines[2], []byte("go object ")) {
		return ""
	}
	line := string(lines[3])
	id, ok := strings.CutPrefix(line, "build id \"")
	if !ok || len(id) != 42 || id[20] != '/' || id[41] != '"' {
		return ""
	}
	for _, part := range []string{id[:20], id[21:41]} {
		if _, err := base64.RawURLEncoding.DecodeString(part); err != nil || strings.ContainsAny(part, "\r\n") {
			return ""
		}
	}
	return id[:41]
}

func placeholder(id string) string { return id[:20] + "/" + id[:20] }

// cacheArchive mirrors cmd/go's updateBuildID for complete Go packages.
// Packages with additional object files may be repacked before the cache put.
// Keep the raw bytes available for the ordinary CAS path if publication fails.
func (h *Handler) cacheArchive(req *http.Request, action executor.Action, rel string, data []byte) string {
	c, err := toolexec.ParseCompile(action.Command)
	if err != nil || c.Output != rel || !c.Complete || !c.Pack || c.Asmhdr != "" || c.Symabis != "" {
		return ""
	}
	id := archiveID(data)
	if id == "" || id != c.BuildID || id != placeholder(id) {
		return ""
	}
	old := []byte(id)
	var positions []int
	hash := sha256.New()
	var zero [41]byte
	for start := 0; ; {
		i := bytes.Index(data[start:], old)
		if i < 0 {
			hash.Write(data[start:])
			break
		}
		i += start
		positions = append(positions, i)
		hash.Write(data[start:i])
		hash.Write(zero[:])
		start = i + len(old)
	}
	final := id[:21] + base64.RawURLEncoding.EncodeToString(hash.Sum(nil)[:15])
	for _, i := range positions {
		copy(data[i:], final)
	}
	output := executor.ComputeDigest(data)
	if err := h.runner.store.Put(req.Context(), output, int64(len(data)), bytes.NewReader(data), cas.CacheArtifact); err != nil {
		if !errors.Is(err, cache.ErrRejected) && !errors.Is(err, cache.ErrTooLarge) {
			h.log.Printf("gobuildd-server: executor: store archive %x: %v%s", output, err, logSuffix(req))
		}
		for _, i := range positions {
			copy(data[i:], id)
		}
		return ""
	}
	return cacheRef + executor.EncodeDigest(output)
}

// serveArchive restores the compiler output expected by cmd/go. The requested
// digest still names the original bytes and the client verifies it as usual.
func (h *Handler) serveArchive(w http.ResponseWriter, req *http.Request, ref string) {
	key, ok := strings.CutPrefix(ref, cacheRef)
	dg, err := executor.DecodeDigest(key)
	if !ok || err != nil {
		http.Error(w, "bad archive reference", http.StatusBadRequest)
		return
	}
	f, err := h.runner.store.Open(req.Context(), dg, cas.CacheArtifact)
	if err != nil {
		if !errors.Is(err, cache.ErrMiss) {
			h.log.Printf("gobuildd-server: executor: open archive %x: %v%s", dg, err, logSuffix(req))
		}
		http.Error(w, "archive unavailable", http.StatusNotFound)
		return
	}
	defer f.Close()
	// Verify the finalized bytes as they stream in. Restoring the placeholder
	// can hide damage to the build ID from the client's raw digest check.
	hash := sha256.New()
	r := bufio.NewReaderSize(io.TeeReader(f, hash), 64<<10)
	header, _ := r.Peek(1024)
	id := archiveID(header)
	if id == "" || id == placeholder(id) {
		http.Error(w, "archive unavailable", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	if err := restoreArchive(w, r, []byte(id), []byte(placeholder(id))); err != nil || !bytes.Equal(hash.Sum(nil), dg) {
		panic(http.ErrAbortHandler)
	}
}

// Keep the trailing len(id)-1 bytes of each full window for matches that
// straddle a read boundary. Never modify the cache file itself.
func restoreArchive(w io.Writer, r *bufio.Reader, id, original []byte) error {
	for {
		window, err := r.Peek(r.Size())
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		n := len(window)
		if err == nil {
			n -= len(id) - 1
		}
		for start := 0; ; {
			i := bytes.Index(window[start:], id)
			if i < 0 {
				break
			}
			i += start
			copy(window[i:], original)
			start = i + len(id)
			n = max(n, start)
		}
		if _, err := w.Write(window[:n]); err != nil {
			return err
		}
		if err == io.EOF {
			return nil
		}
		if _, err := r.Discard(n); err != nil {
			return err
		}
	}
}
