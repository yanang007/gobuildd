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

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
)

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
	var inputs []executor.Digest
	for _, d := range action.Inputs {
		inputs = append(inputs, d)
	}
	missing, err := client.FindMissing(ctx, inputs)
	if err != nil {
		return err
	}
	for _, d := range missing {
		if !d.Valid() {
			return fmt.Errorf("invalid requested digest")
		}
		f, err := os.Open(filepath.Join(dir, "blobs", d.Hash))
		if err != nil {
			return err
		}
		err = client.Upload(ctx, d, f)
		f.Close()
		if err != nil {
			return err
		}
	}
	got, err := client.Execute(ctx, action)
	if err != nil {
		return err
	}
	if got.Status != want.Status || got.ExitCode != want.ExitCode || !maps.Equal(got.Outputs, want.Outputs) {
		return fmt.Errorf("%s target %s: expected %s exit %d outputs %v, got %s exit %d outputs %v (%s)", action.ImportPath, action.Platform[executor.Target], want.Status, want.ExitCode, want.Outputs, got.Status, got.ExitCode, got.Outputs, got.Message)
	}
	if want.Status == executor.CompileError && (!bytes.Equal(got.Stdout, want.Stdout) || !bytes.Equal(got.Stderr, want.Stderr)) {
		return fmt.Errorf("%s: replay diagnostics differ", action.ImportPath)
	}
	return nil
}
