package e2e_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A package without imports makes the output of a single dispatched compile
// observable without having to identify which tool built the standard library.
func TestDispatchArchiveReuse(t *testing.T) {
	dir := t.TempDir()
	// Keep both builds past Go's two-second module index cutoff. Otherwise
	// the cold client can miss an index the first build never requested.
	old := time.Now().Add(-time.Hour)
	for name, content := range map[string]string{"go.mod": "module example.com/reuse\n\ngo 1.25\n", "p.go": "package reuse\nfunc Add(x int) int { return x+1 }\n"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "result.a")
	build := func(t *testing.T, env ...string) ([]byte, string) {
		t.Helper()
		code, stderr := goWith(t, dir, t.TempDir(), []string{"build", "-trimpath", "-o", out, "."}, env...)
		if code != 0 {
			t.Fatalf("build failed: %s", stderr)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(out); err != nil {
			t.Fatal(err)
		}
		return b, stderr
	}
	want, _ := build(t)
	id := fmt.Sprintf("%x", sha256.Sum256(want))
	for _, tc := range []struct {
		name                     string
		otherURL, separate, trim bool
		uploads                  int32
	}{
		{"same server", false, false, false, 0},
		{"shared directory", true, false, false, 0},
		{"independent caches", true, true, false, 1},
		{"trimmed before put", false, false, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := freshGOCACHE(t)
			executorURL := startExecutor(t, cache)
			var downloads, refs, uploads atomic.Int32
			proxy := func(upstream string) string {
				target, err := url.Parse(upstream)
				if err != nil {
					t.Fatal(err)
				}
				next := httputil.NewSingleHostReverseProxy(target)
				next.ModifyResponse = func(resp *http.Response) error {
					if resp.Request.URL.Path != "/exec/execute" {
						return nil
					}
					body, err := io.ReadAll(resp.Body)
					resp.Body.Close()
					if err != nil {
						return err
					}
					resp.Body = io.NopCloser(bytes.NewReader(body))
					var result struct {
						Outputs []struct {
							Ref     json.RawMessage
							Queries []struct{ Key, Value string }
						}
					}
					if err := json.Unmarshal(body, &result); err != nil {
						return err
					}
					if len(result.Outputs) != 1 || result.Outputs[0].Ref != nil {
						t.Errorf("unexpected execute response: %s", body)
					} else if q := result.Outputs[0].Queries; len(q) != 1 || q[0].Key != "ref" || q[0].Value != "cache:"+id {
						t.Errorf("unexpected archive queries: %v", q)
					}
					return nil
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet && r.URL.Query().Get("ref") == "cache:"+id {
						if r.URL.RawQuery != "ref=cache%3A"+id {
							t.Errorf("archive GET query = %q", r.URL.RawQuery)
						}
						downloads.Add(1)
					}
					if r.Method == http.MethodPut && (r.URL.Path == "/cache/batch-ref" || r.URL.Path == "/cache/batch") {
						body, err := io.ReadAll(r.Body)
						r.Body.Close()
						if err != nil {
							t.Error(err)
							w.WriteHeader(500)
							return
						}
						r.Body = io.NopCloser(bytes.NewReader(body))
						switch r.URL.Path {
						case "/cache/batch-ref":
							if bytes.Contains(body, []byte(id)) {
								refs.Add(1)
								if tc.trim {
									if err := os.Remove(filepath.Join(cache, id[:2], id+"-d")); err != nil {
										t.Errorf("trim: %v", err)
									}
								}
							}
						case "/cache/batch":
							if bytes.Contains(body, want) {
								uploads.Add(1)
							}
						}
					}
					next.ServeHTTP(w, r)
				}))
				t.Cleanup(srv.Close)
				return srv.URL
			}
			execURL := proxy(executorURL)
			cacheURL := execURL
			if tc.otherURL {
				if tc.separate {
					cache = freshGOCACHE(t)
				}
				cacheURL = proxy(startServerAt(t, cache))
			}
			run := func() stats {
				env := append(dispatchEnv(execURL, `^example\.com/reuse$`), "GOBUILDD_URL="+cacheURL, `GOCACHEPROG="`+gobuilddBin+`" prog`, "GOBUILDD_DIR="+t.TempDir(), "GOBUILDD_SHARE=", "GOBUILDD_SKIP_KINDS=none", "GOBUILDD_QUIET=")
				got, stderr := build(t, env...)
				if !bytes.Equal(got, want) {
					t.Fatalf("archive differs from local build: %s", stderr)
				}
				return parseStats(t, stderr)
			}
			if s := run(); s["dispatch"] != 1 || s["upload_fail"] != 0 {
				t.Fatalf("first build: %v", s)
			}
			if s := run(); s["dispatch"] != 0 || s["hit_remote"] == 0 || s["miss"] != 0 {
				t.Fatalf("cold client: %v", s)
			}
			if downloads.Load() != 1 || refs.Load() != 1 || uploads.Load() != tc.uploads {
				t.Fatalf("archive downloads=%d refs=%d uploads=%d, want 1, 1, %d", downloads.Load(), refs.Load(), uploads.Load(), tc.uploads)
			}
		})
	}
}
