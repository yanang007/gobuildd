package e2e_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// gobuilddBin and serverBin are the paths to the client and server binaries
// built once for all e2e tests.
var gobuilddBin, serverBin string

// recordDir is GOBUILDD_EXEC_DEBUG_RECORD for every dispatched e2e build.
var recordDir string

// echoArgsEnv, when set, makes the test binary a fake tool that prints its
// arguments as a JSON array and exits.
const echoArgsEnv = "GOBUILDD_E2E_ECHO_ARGS"

func TestMain(m *testing.M) {
	if os.Getenv(echoArgsEnv) != "" {
		json.NewEncoder(os.Stdout).Encode(os.Args[1:])
		os.Exit(0)
	}
	dir, err := os.MkdirTemp("", "gobuildd-e2e-bin")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, b := range []struct {
		path *string
		name string
	}{{&gobuilddBin, "gobuildd"}, {&serverBin, "gobuildd-server"}} {
		*b.path = filepath.Join(dir, b.name)
		if runtime.GOOS == "windows" {
			*b.path += ".exe"
		}
		build := exec.Command("go", "build", "-o", *b.path, "github.com/yanang007/gobuildd/cmd/"+b.name)
		if out, err := build.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "building %s: %v\n%s", b.name, err, out)
			os.RemoveAll(dir)
			os.Exit(1)
		}
	}
	// Round-1 dispatch runs record their actions for the cross-platform
	// replay (#75). CI sets GOBUILDD_E2E_RECORD to keep them as an artifact.
	recordDir = os.Getenv("GOBUILDD_E2E_RECORD")
	if recordDir == "" {
		recordDir = filepath.Join(dir, "record")
	}
	// Keep server tests independent of the developer's configuration.
	if err := os.Setenv("GOBUILDD_ENV_FILE", filepath.Join(dir, "server.env")); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// stats holds the counters parsed from the prog stderr stats line.
type stats map[string]int

var statsLine = regexp.MustCompile(`(?m)^gobuildd: (.*)$`)
var statsField = regexp.MustCompile(`(\w+)=(\d+)`)

// parseStats extracts the counters from the single stats line in stderr.
func parseStats(t *testing.T, stderr string) stats {
	t.Helper()
	lines := statsLine.FindAllStringSubmatch(stderr, -1)
	if len(lines) != 1 {
		t.Fatalf("want exactly one stats line, got %d in stderr:\n%s", len(lines), stderr)
	}
	s := stats{}
	for _, f := range statsField.FindAllStringSubmatch(lines[0][1], -1) {
		n, _ := strconv.Atoi(f[2])
		s[f[1]] = n
	}
	return s
}

// goBuild runs `go build -trimpath` on the fixture module with GOCACHEPROG
// pointing at gobuildd prog, and returns stderr.
// out is the -o target. Builds that should share cache hits must use the same
// out: go hashes the output path into one action, so a different -o path
// causes one legitimate miss.
func goBuild(t *testing.T, cacheDir, out string, extraEnv ...string) string {
	t.Helper()
	fixture, err := filepath.Abs(filepath.Join("testdata", "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", out, ".")
	cmd.Dir = fixture
	cmd.Env = append(os.Environ(),
		`GOCACHEPROG="`+gobuilddBin+`" prog`,
		"GOCACHE="+t.TempDir(), // go still opens a DiskCache for non-build data
		"GOBUILDD_DIR="+cacheDir,
		"GOBUILDD_SHARE=",
		"GOBUILDD_QUIET=",
		"GOBUILDD_SKIP_KINDS=none", // upload everything unless a test says otherwise
		"GOFLAGS=",
		"GOWORK=off",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go build: %v\n%s", err, stderr.String())
	}
	return stderr.String()
}

// goBuildMayFail is goBuild for cases where the build is expected to fail,
// such as prog refusing to start. It returns stderr either way.
func goBuildMayFail(t *testing.T, cacheDir, out string, extraEnv ...string) string {
	t.Helper()
	fixture, err := filepath.Abs(filepath.Join("testdata", "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", out, ".")
	cmd.Dir = fixture
	cmd.Env = append(os.Environ(),
		`GOCACHEPROG="`+gobuilddBin+`" prog`,
		"GOCACHE="+t.TempDir(),
		"GOBUILDD_DIR="+cacheDir,
		"GOBUILDD_SHARE=",
		"GOBUILDD_QUIET=",
		"GOBUILDD_SKIP_KINDS=none",
		"GOFLAGS=",
		"GOWORK=off",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Run()
	return stderr.String()
}

func TestLocalDiskSecondBuildHitsEverything(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "does", "not", "exist", "yet")
	out := filepath.Join(t.TempDir(), "out")

	first := parseStats(t, goBuild(t, cacheDir, out))
	if first["miss"] == 0 || first["put"] == 0 {
		t.Fatalf("first build into an empty cache should miss and put, got %v", first)
	}

	second := parseStats(t, goBuild(t, cacheDir, out))
	if second["miss"] != 0 {
		t.Fatalf("second build should not miss, got %v", second)
	}
	if second["hit_local"] == 0 || second["hit_local"] != second["get"] {
		t.Fatalf("second build should hit locally on every get, got %v", second)
	}
}

// freshGOCACHE returns a fresh directory that serve accepts as a GOCACHE: it
// holds the README go writes when it initializes a cache dir.
func freshGOCACHE(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("test cache\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	return dir
}

// startServer runs gobuildd-server on a free port backed by a fresh cache
// dir and returns its base URL. The server is killed when the test ends.
func startServer(t *testing.T) string {
	t.Helper()
	return startServerAt(t, freshGOCACHE(t))
}

// startServerAt runs gobuildd-server over an existing GOCACHE dir.
func startServerAt(t *testing.T, dir string) string {
	t.Helper()
	url, _ := runServe(t, dir)
	return url
}

// runServe runs gobuildd-server over dir on a free port, without a token
// unless extraEnv sets one. It returns the base URL and the log lines printed
// up to and including the "listening on" line. The server is killed when the
// test ends.
func runServe(t *testing.T, dir string, extraEnv ...string) (url, startupLog string) {
	t.Helper()
	cmd := exec.Command(serverBin)
	cmd.Env = append(os.Environ(),
		"GOBUILDD_DIR="+dir,
		"GOBUILDD_SHARE=",
		"GOBUILDD_ADDR=127.0.0.1:0",
		"GOBUILDD_TOKEN=",
		"GOBUILDD_SKIP_KINDS=none", // store everything unless a test says otherwise
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	type result struct{ url, log string }
	ch := make(chan result, 1)
	go func() {
		listening := regexp.MustCompile(`listening on (http://\S+)`)
		var log strings.Builder
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			log.WriteString(sc.Text() + "\n")
			if m := listening.FindStringSubmatch(sc.Text()); m != nil {
				ch <- result{m[1], log.String()}
				break
			}
		}
		io.Copy(io.Discard, stderr) // keep draining so the server never blocks
	}()
	select {
	case r := <-ch:
		return r.url, r.log
	case <-time.After(10 * time.Second):
		t.Fatal("server did not report its listen address")
		return "", ""
	}
}

func TestSecondClientHitsRemoteEverything(t *testing.T) {
	url := startServer(t)
	out := filepath.Join(t.TempDir(), "out")

	a := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+url))
	if a["miss"] == 0 || a["put"] == 0 || a["upload_ok"] == 0 || a["upload_fail"] != 0 {
		t.Fatalf("client A should miss, put and upload, got %v", a)
	}

	b := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+url))
	if b["miss"] != 0 {
		t.Fatalf("client B should not miss, got %v", b)
	}
	if b["hit_remote"] == 0 || b["hit_local"]+b["hit_remote"] != b["get"] {
		t.Fatalf("client B should hit remote, got %v", b)
	}
}

// closedURL returns a URL on 127.0.0.1 where nothing listens any more.
func closedURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	ln.Close()
	return url
}

func TestUnreachableServerCostsAtMostThreeTimeouts(t *testing.T) {
	const timeout = time.Second
	out := filepath.Join(t.TempDir(), "out")

	start := time.Now()
	goBuild(t, t.TempDir(), out) // uncached, local only: the baseline
	baseline := time.Since(start)

	start = time.Now()
	s := parseStats(t, goBuild(t, t.TempDir(), out,
		"GOBUILDD_URL="+closedURL(t), "GOBUILDD_TIMEOUT="+timeout.String()))
	elapsed := time.Since(start)

	if s["hit_remote"] != 0 || s["miss"] == 0 {
		t.Fatalf("an unreachable server should only produce misses, got %v", s)
	}
	// Allow for build-time noise on top of "3 timeouts + an uncached build".
	limit := 3*timeout + baseline + baseline/2 + 2*time.Second
	if elapsed > limit {
		t.Fatalf("build took %v with the server down, want at most %v (uncached baseline %v)", elapsed, limit, baseline)
	}
}

// tamperingProxy forwards requests to upstream and flips one byte of every
// non-empty content part of a batch-get response, keeping headers and
// lengths intact. Empty parts cannot be tampered with; the returned counter
// reports how many such hits passed through untouched.
func tamperingProxy(t *testing.T, upstream string) (string, *atomic.Int64) {
	t.Helper()
	var untouched atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequestWithContext(r.Context(), r.Method, upstream+r.URL.Path, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header = r.Header.Clone()
		req.ContentLength = r.ContentLength
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		if r.URL.Path != "/cache/batch-get" || resp.StatusCode != http.StatusOK {
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
			return
		}
		_, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		mr := multipart.NewReader(resp.Body, params["boundary"])
		mw := multipart.NewWriter(w)
		mw.SetBoundary(params["boundary"])
		w.WriteHeader(resp.StatusCode)
		for first := true; ; first = false {
			p, err := mr.NextRawPart()
			if err != nil {
				break
			}
			body, _ := io.ReadAll(p)
			if !first { // the manifest stays intact
				if len(body) > 0 {
					body[len(body)/2] ^= 0xff
				} else {
					untouched.Add(1)
				}
			}
			pw, _ := mw.CreatePart(p.Header)
			pw.Write(body)
		}
		mw.Close()
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &untouched
}

func TestTamperedRemoteBodyIsAMiss(t *testing.T) {
	url := startServer(t)
	out := filepath.Join(t.TempDir(), "out")

	a := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+url))
	if a["upload_ok"] == 0 {
		t.Fatalf("client A should populate the server, got %v", a)
	}

	dirB := t.TempDir()
	proxy, untouched := tamperingProxy(t, url)
	b := parseStats(t, goBuild(t, dirB, out, "GOBUILDD_URL="+proxy))
	// Only empty outputs, which the proxy cannot corrupt, may still hit.
	if b["hit_remote"] != int(untouched.Load()) || b["miss"] == 0 {
		t.Fatalf("tampered downloads should be misses (untouched empty hits: %d), got %v", untouched.Load(), b)
	}
	filepath.WalkDir(dirB, func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".tmp-") {
			t.Errorf("tampered download left a temp file: %s", path)
		}
		return nil
	})
}

func TestWithoutURLStaysLocal(t *testing.T) {
	s := parseStats(t, goBuild(t, t.TempDir(), filepath.Join(t.TempDir(), "out")))
	if s["hit_remote"] != 0 || s["upload_ok"] != 0 || s["upload_fail"] != 0 {
		t.Fatalf("without GOBUILDD_URL nothing should touch remote, got %v", s)
	}
}

func TestQuietSilencesStatsLine(t *testing.T) {
	stderr := goBuild(t, t.TempDir(), filepath.Join(t.TempDir(), "out"), "GOBUILDD_QUIET=1")
	if statsLine.MatchString(stderr) {
		t.Fatalf("GOBUILDD_QUIET=1 should silence the stats line, got:\n%s", stderr)
	}
}

// putProxy starts an in-process proxy in front of the gobuildd server at
// target. Every PUT goes to onPut, which may forward it through next or
// answer itself; everything else is forwarded unchanged.
func putProxy(t *testing.T, target string, onPut func(w http.ResponseWriter, r *http.Request, next http.Handler)) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	next := httputil.NewSingleHostReverseProxy(u)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			onPut(w, r, next)
			return
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestSlowUploadsDoNotBlockPutsAndDrainOnClose(t *testing.T) {
	const delay = 300 * time.Millisecond
	server := startServer(t)
	var batches atomic.Int64
	slow := putProxy(t, server, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		batches.Add(1)
		time.Sleep(delay)
		next.ServeHTTP(w, r)
	})
	out := filepath.Join(t.TempDir(), "out")

	start := time.Now()
	a := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+slow))
	elapsed := time.Since(start)
	t.Logf("build %v, drain %dms, %d puts in %d upload batches", elapsed, a["drain"], a["put"], batches.Load())
	// Close drains: every upload reached the server before prog exited.
	if a["put"] == 0 || a["upload_ok"] != a["put"] || a["upload_fail"] != 0 {
		t.Fatalf("client A should finish every upload before exiting, got %v", a)
	}
	// Small puts share batches.
	if n := batches.Load(); n == 0 || n >= int64(a["put"]) {
		t.Fatalf("%d puts took %d upload requests, want fewer", a["put"], n)
	}
	// The last puts return before their slow uploads finish, so close has
	// uploads left to wait for.
	if a["drain"] == 0 {
		t.Fatalf("close had no pending uploads to drain; puts look blocked on uploads, got %v", a)
	}

	b := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+server))
	if b["miss"] != 0 || b["hit_remote"] == 0 {
		t.Fatalf("client B should hit everything client A uploaded, got %v", b)
	}
}

func TestHungUploadsAreDroppedAfterDrainTimeout(t *testing.T) {
	release := make(chan struct{})
	// Every upload hangs; the batches still in flight at close are dropped.
	stuck := putProxy(t, startServer(t), func(w http.ResponseWriter, r *http.Request, _ http.Handler) {
		select { // hold until the client gives up on the request
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) }) // runs before the proxy shuts down

	start := time.Now()
	s := parseStats(t, goBuild(t, t.TempDir(), filepath.Join(t.TempDir(), "out"),
		"GOBUILDD_URL="+stuck, "GOBUILDD_DRAIN_TIMEOUT=1s"))
	elapsed := time.Since(start)
	if elapsed > 40*time.Second { // whole go build; slow Windows runners need headroom
		t.Fatalf("build took %v; hung uploads should neither block puts nor outlast the drain timeout", elapsed)
	}
	if s["put"] == 0 || s["upload_fail"] != s["put"] || s["upload_ok"] != 0 {
		t.Fatalf("every hung upload should be dropped and counted as failed, got %v", s)
	}
	if d := s["drain"]; d < 1000 || d > 5000 {
		t.Fatalf("drain should stop at about the 1s timeout, got %dms", d)
	}
}

func TestFailingUploadsDoNotFailTheBuild(t *testing.T) {
	broken := putProxy(t, startServer(t), func(w http.ResponseWriter, r *http.Request, _ http.Handler) {
		http.Error(w, "disk full", http.StatusInternalServerError)
	})
	s := parseStats(t, goBuild(t, t.TempDir(), filepath.Join(t.TempDir(), "out"), "GOBUILDD_URL="+broken))
	if s["put"] == 0 || s["upload_fail"] != s["put"] || s["upload_ok"] != 0 {
		t.Fatalf("every upload should fail and be counted, got %v", s)
	}
}

// plainGoBuild runs `go build -trimpath` on the fixture with GOCACHE=gocache
// and no GOCACHEPROG, i.e. the host's own go, and returns its stderr.
func plainGoBuild(t *testing.T, gocache, out string, flags ...string) string {
	t.Helper()
	fixture, err := filepath.Abs(filepath.Join("testdata", "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"build", "-trimpath", "-o", out}, flags...)
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = fixture
	cmd.Env = append(os.Environ(), "GOCACHE="+gocache, "GOCACHEPROG=", "GOFLAGS=", "GOWORK=off")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("plain go build: %v\n%s", err, stderr.String())
	}
	return stderr.String()
}

func TestClientHitsCacheWarmedByHostGo(t *testing.T) {
	hostCache := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	plainGoBuild(t, hostCache, out)
	url := startServerAt(t, hostCache)

	s := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+url))
	if s["miss"] != 0 || s["hit_remote"] == 0 {
		t.Fatalf("client should hit the host-warmed cache entirely, got %v", s)
	}
}

func TestHostGoHitsObjectsUploadedByClient(t *testing.T) {
	hostCache := freshGOCACHE(t)
	url := startServerAt(t, hostCache)
	out := filepath.Join(t.TempDir(), "out")

	s := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+url))
	if s["upload_ok"] == 0 || s["upload_fail"] != 0 {
		t.Fatalf("client should upload its objects, got %v", s)
	}

	// -x prints every tool go runs; a full cache hit runs no compile.
	trace := plainGoBuild(t, hostCache, out, "-x")
	if regexp.MustCompile(`(?m)[/\\]compile(\.exe)?["\s]`).MatchString(trace) {
		t.Fatalf("host go recompiled despite uploaded objects:\n%s", trace)
	}
}

// runFailing runs gobuildd with args and env, expecting it to exit with an
// error within 10s, and returns its combined output. args[0] is the binary.
func runFailing(t *testing.T, args []string, env ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader("") // prog would otherwise wait on stdin
	var out []byte
	var err error
	done := make(chan struct{})
	go func() { out, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatalf("%v kept running", args)
	}
	if err == nil {
		t.Fatalf("%v succeeded, want a startup failure; output:\n%s", args, out)
	}
	return string(out)
}

func TestInvalidDurationsFailFast(t *testing.T) {
	for _, tc := range []struct {
		args []string
		env  []string
		name string
	}{
		{[]string{gobuilddBin, "prog"}, []string{"GOBUILDD_DIR=" + t.TempDir(), "GOBUILDD_URL=http://127.0.0.1:1", "GOBUILDD_TIMEOUT=soon"}, "GOBUILDD_TIMEOUT"},
		{[]string{gobuilddBin, "prog"}, []string{"GOBUILDD_DIR=" + t.TempDir(), "GOBUILDD_DRAIN_TIMEOUT=-1s"}, "GOBUILDD_DRAIN_TIMEOUT"},
		{[]string{serverBin}, []string{"GOBUILDD_DIR=" + freshGOCACHE(t), "GOBUILDD_ADDR=127.0.0.1:0", "GOBUILDD_PUSH_INTERVAL=0"}, "GOBUILDD_PUSH_INTERVAL"},
		{[]string{gobuilddBin, "prog"}, []string{"GOBUILDD_DIR=" + t.TempDir(), "GOBUILDD_UPLOAD_BATCH_BYTES=4MiB"}, "GOBUILDD_UPLOAD_BATCH_BYTES"},
		{[]string{gobuilddBin, "prog"}, []string{"GOBUILDD_DIR=" + t.TempDir(), "GOBUILDD_UPLOAD_CONCURRENCY=0"}, "GOBUILDD_UPLOAD_CONCURRENCY"},
		{[]string{gobuilddBin, "prog"}, []string{"GOBUILDD_DIR=" + t.TempDir(), "GOBUILDD_UPLOAD_BATCH_DELAY=never"}, "GOBUILDD_UPLOAD_BATCH_DELAY"},
		{[]string{serverBin}, []string{"GOBUILDD_DIR=" + freshGOCACHE(t), "GOBUILDD_ADDR=127.0.0.1:0", "GOBUILDD_UPLOAD_BATCH_ITEMS=-3"}, "GOBUILDD_UPLOAD_BATCH_ITEMS"},
	} {
		if out := runFailing(t, tc.args, tc.env...); !strings.Contains(out, tc.name) {
			t.Errorf("gobuildd %v with a bad %s: output does not name it:\n%s", tc.args, tc.name, out)
		}
	}
}

func TestServerEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.env")
	if err := os.WriteFile(path, []byte("GOBUILDD_PUSH_INTERVAL=invalid\nOTEL_TRACES_EXPORTER=unknown\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), serverBin, "--env-file", path)
	cmd.Env = append(os.Environ(), "GOBUILDD_PUSH_INTERVAL=1m", "GOBUILDD_ADDR=invalid", "GOBUILDD_DIR="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "OTEL_TRACES_EXPORTER") || !strings.Contains(string(out), path) {
		t.Fatalf("expected exporter error from file with process interval override: %s, %v", out, err)
	}
}

func TestServiceCLI(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"service", "--help"}, 0, "--user-service"},
		{[]string{"service", "install", "--user", "example", "--user-service"}, 2, "--user"},
		{[]string{"service", "unknown"}, 2, "status"},
	} {
		cmd := exec.Command(serverBin, tc.args...)
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(string(out), tc.want) {
			t.Errorf("%v: %v %s", tc.args, cmd.ProcessState, out)
		}
	}
}
