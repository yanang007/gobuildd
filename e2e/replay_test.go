package e2e_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/execrecord"
)

// Round 2 of the dispatch tests (#75): actions recorded by round 1 on one
// OS run again on this host's executor, from an empty scratch CAS and an
// empty host GOCACHE, and must give the recorded output digests. That is
// what backs the claim that dispatch is cross compilation with
// byte-identical output (ADR 0010). Each action runs on its own fresh
// executor, so no action can lean on blobs another one uploaded.
//
// In CI, GOBUILDD_REPLAY_DIR holds one record dir per recording job, and
// GOBUILDD_REPLAY_WANT_OS lists the GOOS values that must be replayed (the
// other two OSes). Without it, the test replays this run's own recordings,
// and skips when there are none.
func TestReplayRecordings(t *testing.T) {
	dirs, want := replaySources(t)
	type replayed struct{ dir, os string }
	var all []replayed
	for _, d := range dirs {
		recs, err := execrecord.Read(d)
		if err != nil {
			t.Fatalf("%s: %v", d, err)
		}
		for _, r := range recs {
			all = append(all, replayed{d, r.Action.RecordedOS})
		}
	}
	if len(all) == 0 {
		t.Skip("no recorded actions to replay: run the dispatch tests first, or set GOBUILDD_REPLAY_DIR")
	}

	tools := execserver.NewToolchains()
	if err := tools.Register(filepath.Join(goToolDir(t), "compile"+exeSuffix())); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, d := range dirs {
		recs, _ := execrecord.Read(d)
		for _, rec := range recs {
			from := rec.Action.RecordedOS + "/" + rec.Action.RecordedArch
			if want != nil && rec.Action.RecordedOS == runtime.GOOS {
				continue // CI replays only the other OSes' recordings
			}
			name := fmt.Sprintf("%s on %s/%s: %s", from, runtime.GOOS, runtime.GOARCH, rec.Action.Package)
			// A fresh executor per action: an empty scratch CAS and no host
			// GOCACHE, so the recording alone must hold every input.
			got, err := execrecord.Replay(context.Background(), freshExecutor(t, tools), d, rec)
			if err != nil {
				t.Errorf("%s: replay failed: %v", name, err)
				continue
			}
			seen[rec.Action.RecordedOS]++
			if diff := replayDiff(rec.Result, got); diff != "" {
				t.Errorf("recorded on %s, replayed on %s/%s, package %s (%s):\n%s",
					from, runtime.GOOS, runtime.GOARCH, rec.Action.Package, filepath.Base(rec.Dir), diff)
			}
		}
	}
	for _, os := range want {
		if seen[os] == 0 {
			t.Errorf("no recordings from %s were replayed on %s", os, runtime.GOOS)
		}
	}
	t.Logf("replayed on %s/%s: %v", runtime.GOOS, runtime.GOARCH, seen)
}

// freshExecutor serves an executor with an empty scratch CAS and no host
// GOCACHE, in this process.
func freshExecutor(t *testing.T, tools *execserver.Toolchains) *remote.Client {
	t.Helper()
	cas, err := executor.OpenCAS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := execserver.NewBlobs(nil, cas)
	runner := execserver.NewRunner(blobs, tools, execserver.RunnerOptions{Root: t.TempDir()})
	srv := httptest.NewServer(execserver.NewHandler(runner, blobs, ""))
	t.Cleanup(srv.Close)
	return remote.New(srv.URL, "", nil)
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// replaySources returns the record dirs to replay and, in CI mode, the
// recording OSes that must appear.
func replaySources(t *testing.T) (dirs, wantOS []string) {
	t.Helper()
	root := os.Getenv("GOBUILDD_REPLAY_DIR")
	if root == "" {
		return []string{recordDir}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(root, e.Name()))
		}
	}
	sort.Strings(dirs)
	for _, o := range strings.Split(os.Getenv("GOBUILDD_REPLAY_WANT_OS"), ",") {
		if o = strings.TrimSpace(o); o != "" && o != runtime.GOOS {
			wantOS = append(wantOS, o)
		}
	}
	if wantOS == nil {
		wantOS = []string{} // CI mode: skip own-OS recordings even without a list
	}
	return dirs, wantOS
}

// replayDiff describes how got differs from the recorded result, naming the
// expected and actual digest of each output; "" when they match.
func replayDiff(want, got execrecord.Result) string {
	var b strings.Builder
	if want.Status != got.Status || want.ExitCode != got.ExitCode {
		fmt.Fprintf(&b, "  status %q exit %d, recorded %q exit %d\n", got.Status, got.ExitCode, want.Status, want.ExitCode)
	}
	gotBy := map[string]string{}
	for _, f := range got.Outputs {
		gotBy[f.Path] = f.Digest
	}
	for _, f := range want.Outputs {
		if g := gotBy[f.Path]; g != f.Digest {
			fmt.Fprintf(&b, "  %s: expected %s, actual %s\n", f.Path, f.Digest, orNone(g))
		}
		delete(gotBy, f.Path)
	}
	for p, g := range gotBy {
		fmt.Fprintf(&b, "  %s: not recorded, actual %s\n", p, g)
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
