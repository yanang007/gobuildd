// Package execrecord writes dispatched actions to GOBUILDD_EXEC_DEBUG_RECORD
// and replays them against an executor (ADR 0010). A recording holds the
// rewritten action, every input blob and the result, which is enough to run
// the action again on an empty server and compare output digests.
//
// Layout of a record dir:
//
//	blobs/<digest>        every input blob, shared by all actions
//	actions/<digest>/     one action, named by the digest of action.json
//	  action.json         the action as sent, plus where it was recorded
//	  result.json         status, exit code and output digests
package execrecord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/yanang007/gobuildd/executor"
)

// Action is a recorded action.
type Action struct {
	RecordedOS   string                  `json:"recordedOS"`   // GOOS of the client that recorded it
	RecordedArch string                  `json:"recordedArch"` // GOARCH of that client
	Package      string                  `json:"package"`
	Request      executor.ExecuteRequest `json:"request"`
}

// Result is a recorded result.
type Result struct {
	Status   string              `json:"status"`
	ExitCode int                 `json:"exitCode"`
	Outputs  []executor.WireFile `json:"outputs"`
}

// Blob is where to read one input of the action being recorded.
type Blob struct {
	Digest executor.Digest
	Open   func() (io.ReadCloser, error)
}

// Write records one action under dir. It writes the blobs first and
// result.json last, so a reader skips a partial recording.
func Write(dir string, action executor.Action, blobs []Blob, res executor.Result) error {
	rec := Action{
		RecordedOS:   runtime.GOOS,
		RecordedArch: runtime.GOARCH,
		Package:      action.Platform[executor.PropPackage],
		Request:      request(action),
	}
	data, err := json.MarshalIndent(rec, "", "\t")
	if err != nil {
		return err
	}
	actionDir := filepath.Join(dir, "actions", executor.EncodeDigest(executor.ComputeDigest(data)))
	if err := os.MkdirAll(actionDir, 0o777); err != nil {
		return err
	}
	blobDir := filepath.Join(dir, "blobs")
	if err := os.MkdirAll(blobDir, 0o777); err != nil {
		return err
	}
	for _, b := range blobs {
		if err := writeBlob(blobDir, b); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(actionDir, "action.json"), data, 0o666); err != nil {
		return err
	}
	out := Result{Status: res.Status, ExitCode: res.ExitCode, Outputs: OutputDigests(res.Outputs)}
	data, err = json.MarshalIndent(out, "", "\t")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(actionDir, "result.json"), data, 0o666)
}

// OutputDigests returns the digest of each output, in path order.
func OutputDigests(outputs map[string][]byte) []executor.WireFile {
	files := make([]executor.WireFile, 0, len(outputs))
	for p, b := range outputs {
		files = append(files, executor.WireFile{Path: p, Digest: executor.EncodeDigest(executor.ComputeDigest(b)), Size: int64(len(b))})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files
}

func request(a executor.Action) executor.ExecuteRequest {
	req := executor.ExecuteRequest{
		Command: a.Command, Env: a.Env, Outputs: a.Outputs, Toolchain: a.Toolchain, Platform: a.Platform,
	}
	for _, f := range a.Inputs {
		req.Inputs = append(req.Inputs, executor.WireFile{Path: f.Path, Digest: executor.EncodeDigest(f.Digest), Size: f.Size})
	}
	return req
}

func writeBlob(dir string, b Blob) error {
	dest := filepath.Join(dir, executor.EncodeDigest(b.Digest))
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	r, err := b.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	tmp, err := os.CreateTemp(dir, ".blob-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	got, _, err := executor.DigestReader(io.TeeReader(r, tmp))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(got, b.Digest) {
		return fmt.Errorf("blob %s changed while recording", executor.EncodeDigest(b.Digest))
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		if _, serr := os.Stat(dest); serr == nil {
			return nil // another process recorded the same blob
		}
		return err
	}
	return nil
}

// Recording is one recorded action read back.
type Recording struct {
	Dir    string
	Action Action
	Result Result
}

// Read returns every complete recording under dir, in directory order.
func Read(dir string) ([]Recording, error) {
	entries, err := os.ReadDir(filepath.Join(dir, "actions"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []Recording
	for _, e := range entries {
		d := filepath.Join(dir, "actions", e.Name())
		var r Recording
		r.Dir = d
		if err := readJSON(filepath.Join(d, "result.json"), &r.Result); errors.Is(err, os.ErrNotExist) {
			continue // incomplete
		} else if err != nil {
			return nil, err
		}
		if err := readJSON(filepath.Join(d, "action.json"), &r.Action); err != nil {
			return nil, err
		}
		recs = append(recs, r)
	}
	return recs, nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Replay uploads every input of rec from the blobs of its record dir and
// executes the action on e. It returns the result's output digests.
func Replay(ctx context.Context, e executor.Executor, recordDir string, rec Recording) (Result, error) {
	var action executor.Action
	req := rec.Action.Request
	action.Command, action.Env, action.Outputs = req.Command, req.Env, req.Outputs
	action.Toolchain, action.Platform = req.Toolchain, req.Platform
	var digests []executor.Digest
	sizes := make(map[string]int64, len(req.Inputs))
	for _, f := range req.Inputs {
		dg, err := executor.DecodeDigest(f.Digest)
		if err != nil {
			return Result{}, err
		}
		action.Inputs = append(action.Inputs, executor.File{Path: f.Path, Digest: dg, Size: f.Size})
		digests = append(digests, dg)
		sizes[string(dg)] = f.Size
	}
	missing, err := e.Missing(ctx, digests)
	if err != nil {
		return Result{}, err
	}
	for _, dg := range missing {
		size, ok := sizes[string(dg)]
		if !ok {
			return Result{}, fmt.Errorf("server asked for unknown blob %s", executor.EncodeDigest(dg))
		}
		f, err := os.Open(filepath.Join(recordDir, "blobs", executor.EncodeDigest(dg)))
		if err != nil {
			return Result{}, fmt.Errorf("recording lacks blob: %w", err)
		}
		err = e.Upload(ctx, dg, size, f)
		f.Close()
		if err != nil {
			return Result{}, err
		}
	}
	res, err := e.Execute(ctx, action)
	if err != nil {
		return Result{}, err
	}
	return Result{Status: res.Status, ExitCode: res.ExitCode, Outputs: OutputDigests(res.Outputs)}, nil
}
