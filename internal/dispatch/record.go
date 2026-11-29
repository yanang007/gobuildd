package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/tracing"
	"github.com/yanang007/gobuildd/protocol/gocache/fsx"
)

func (p *prepared) record(dir string, result executor.Result, dispatchErr error) {
	if result.Status == "" && dispatchErr != nil {
		result = executor.Result{Status: "client_error", Fallback: true, Message: dispatchErr.Error()}
	}
	if err := p.writeRecord(dir, result); err != nil {
		fmt.Fprintf(tracing.WarnLog(dir), "record compile %s: %v\n", p.action.ImportPath, err)
	}
}

func (p *prepared) writeRecord(dir string, result executor.Result) error {
	action, err := json.Marshal(p.action)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(action)
	final := filepath.Join(dir, hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	// Publish only after every declared blob has been copied and verified.
	// Go's working files can disappear as soon as this wrapper exits.
	tmp, err := os.MkdirTemp(dir, ".record-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := os.Mkdir(filepath.Join(tmp, "blobs"), 0700); err != nil {
		return err
	}
	for digest, input := range p.blobs {
		if err := copyRecorded(p.ctx, filepath.Join(tmp, "blobs", digest.Hash), input, digest); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, "action.json"), action, 0600); err != nil {
		return err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	resultFile := filepath.Join(tmp, "result.json")
	if err := os.WriteFile(resultFile, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		// Concurrent or repeated invocations share immutable input bytes.
		// Keep the most recent response for the same action.
		if info, statErr := os.Lstat(final); statErr != nil || !info.IsDir() {
			return err
		}
		return fsx.Rename(resultFile, filepath.Join(final, "result.json"))
	}
	return nil
}

func copyRecorded(ctx context.Context, name string, input blob, digest executor.Digest) error {
	r, err := input.open()
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = digest.Verify(f, executor.WithContext(ctx, r))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
