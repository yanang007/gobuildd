package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
)

// Locally, point GOBUILDD_EXEC_DEBUG_RECORD at recordings from this host.
// In CI each downloaded artifact has a go-version file and an actions directory.
func TestReplayRecordings(t *testing.T) {
	root := os.Getenv("GOBUILDD_E2E_REPLAY_ROOT")
	if root == "" {
		dir := os.Getenv("GOBUILDD_EXEC_DEBUG_RECORD")
		if dir == "" {
			t.Skip("no local recordings supplied via GOBUILDD_EXEC_DEBUG_RECORD")
		}
		replayDirectory(t, runtime.GOOS, dir, false)
		return
	}
	for _, source := range []string{"darwin", "linux", "windows"} {
		if source != runtime.GOOS {
			t.Run(source+"-to-"+runtime.GOOS, func(t *testing.T) {
				replayDirectory(t, source, filepath.Join(root, source, "actions"), true)
			})
		}
	}
}

func replayDirectory(t *testing.T, source, dir string, required bool) {
	t.Helper()
	names, err := recordedActions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		if !required {
			t.Skipf("no %s recordings in %s", source, dir)
		}
		t.Fatalf("no %s recordings in %s", source, dir)
	}
	url, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXECUTOR=1",
		"GOBUILDD_EXEC_GOROOTS="+runtime.GOROOT(), "GOBUILDD_EXEC_DIR="+t.TempDir())
	client := remote.New(url, nil)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			if err := replayRecording(t.Context(), client, filepath.Join(dir, name)); err != nil {
				t.Fatalf("recorded on %s, replayed on %s: %v", source, runtime.GOOS, err)
			}
		})
	}
}

// The recorder also writes warnings.log and can have in-flight .record-* directories.
func recordedActions(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		digest := executor.Digest{Hash: entry.Name()}
		if entry.IsDir() && digest.Valid() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// replayRecording uploads the inputs requested by an empty (or warmed)
// executor and compares its output manifest with the original execution.
func replayRecording(ctx context.Context, client *remote.Client, dir string) error {
	actionJSON, err := os.ReadFile(filepath.Join(dir, "action.json"))
	if err != nil {
		return err
	}
	hash := sha256.Sum256(actionJSON)
	if filepath.Base(dir) != hex.EncodeToString(hash[:]) {
		return fmt.Errorf("action digest mismatch for %s", dir)
	}
	var action executor.Action
	if err := json.Unmarshal(actionJSON, &action); err != nil {
		return err
	}
	resultJSON, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil {
		return err
	}
	var want executor.Result
	if err := json.Unmarshal(resultJSON, &want); err != nil {
		return err
	}
	got, err := executeRecording(ctx, client, dir, action)
	if err != nil {
		return fmt.Errorf("%s target %s: expected outputs %v, no replay outputs: %w", action.ImportPath, action.Platform[executor.Target], want.Outputs, err)
	}
	if got.Status != want.Status || got.ExitCode != want.ExitCode || !maps.Equal(got.Outputs, want.Outputs) {
		return fmt.Errorf("%s target %s: expected %s exit %d outputs %v, got %s exit %d outputs %v (%s %s)", action.ImportPath, action.Platform[executor.Target], want.Status, want.ExitCode, want.Outputs, got.Status, got.ExitCode, got.Outputs, got.Message, got.Stderr)
	}
	if want.Status == executor.CompileError && (!bytes.Equal(got.Stdout, want.Stdout) || !bytes.Equal(got.Stderr, want.Stderr) || !reflect.DeepEqual(got.StdoutDigest, want.StdoutDigest) || !reflect.DeepEqual(got.StderrDigest, want.StderrDigest)) {
		return fmt.Errorf("%s: replay diagnostics differ", action.ImportPath)
	}
	return nil
}

func executeRecording(ctx context.Context, client *remote.Client, dir string, action executor.Action) (executor.Result, error) {
	var inputs []executor.Digest
	for _, d := range action.Inputs {
		inputs = append(inputs, d)
	}
	missing, err := client.FindMissing(ctx, inputs)
	if err != nil {
		return executor.Result{}, err
	}
	for _, d := range missing {
		if !d.Valid() {
			return executor.Result{}, fmt.Errorf("invalid requested digest")
		}
		f, err := os.Open(filepath.Join(dir, "blobs", d.Hash))
		if err != nil {
			return executor.Result{}, err
		}
		err = client.Upload(ctx, d, f)
		f.Close()
		if err != nil {
			return executor.Result{}, err
		}
	}
	return client.Execute(ctx, action)
}
