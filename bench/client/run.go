package main

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	out       = "dist/client-bench"
	benchstat = "golang.org/x/perf/cmd/benchstat@v0.0.0-20260211190930-8161c38c6cdc"
)

func main() {
	log.SetFlags(0)
	if runtime.Version() != "go1.25.12" {
		log.Fatalf("use Go 1.25.12, got %s", runtime.Version())
	}
	configureBuild()
	if runtime.GOOS == "linux" {
		checkMounts()
	}
	check(os.MkdirAll(out, 0o755))
	dir, err := os.MkdirTemp("", "client-bench-")
	check(err)
	defer os.RemoveAll(dir)

	// Match release stripping without embedding a release tag or VCS metadata.
	flags := []string{"-trimpath", "-buildvcs=false", "-ldflags=-s -w"}
	build := func(name, pkg string) {
		args := append([]string{"build"}, flags...)
		command("go", append(args, "-o", executable(dir, name), pkg)...)
	}
	build("gobuildd", "./cmd/gobuildd")
	build("compile", "./bench/client/compile")
	build("mini", "./bench/client/mini")

	raw := microbenchmarks(dir)
	write("micro.txt", raw)
	csv := command("go", "run", benchstat, "-format", "csv", filepath.Join(out, "micro.txt"))
	write("benchstat.csv", csv)
	env := environment(raw, flags)
	write("environment.txt", []byte(env))
	var report bytes.Buffer
	fmt.Fprintf(&report, "# Client benchmarks\n\n```text\n%s```\n\n", env)
	summarize(&report, csv)
	log.Print("Measuring toolexec processes...")
	processes(&report, dir)
	write("report.md", report.Bytes())
	fmt.Print(report.String())
}

func write(name string, data []byte) {
	check(os.WriteFile(filepath.Join(out, name), data, 0o644))
}

func executable(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func command(name string, args ...string) []byte {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		log.Fatalf("%s: %v", cmd, err)
	}
	return data
}

// Keep proxy and cache paths for the build tools. Measured binaries get
// their own, much smaller environment below.
func configureBuild() {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		k := strings.ToUpper(key)
		if strings.HasPrefix(k, "GOBUILDD_") || strings.HasPrefix(k, "OTEL_") || strings.HasPrefix(k, "TOOLEXEC_") {
			check(os.Unsetenv(key))
		}
	}
	for _, key := range strings.Fields("TRACEPARENT TRACESTATE BAGGAGE GOFLAGS GOCACHEPROG GOEXPERIMENT GODEBUG GOGC GOMEMLIMIT GOMAXPROCS GOTMPDIR GOAMD64 GOARM64") {
		check(os.Unsetenv(key))
	}
	check(os.Setenv("GOENV", "off"))
	check(os.Setenv("GOWORK", "off"))
	check(os.Setenv("GOTOOLCHAIN", "local"))
	check(os.Setenv("CGO_ENABLED", "0"))
	check(os.Setenv("GOOS", runtime.GOOS))
	check(os.Setenv("GOARCH", runtime.GOARCH))
	if got := output("go", "env", "GOVERSION"); got != runtime.Version() {
		log.Fatalf("expected Go 1.25.12 on PATH, got %s", got)
	}
}

func measurementEnv() []string {
	if runtime.GOOS == "windows" {
		return []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.TempDir(), "TMP=" + os.TempDir()}
	}
	return []string{"TMPDIR=" + os.TempDir()}
}

// WSL Windows mounts distort startup and file timings. New caches may
// only have a parent directory on disk.
func checkMounts() {
	root, err := os.Getwd()
	check(err)
	for _, path := range []string{root, os.TempDir(), output("go", "env", "GOCACHE"), output("go", "env", "GOMODCACHE")} {
		dir := path
		for {
			_, err := os.Stat(dir)
			if !os.IsNotExist(err) || filepath.Dir(dir) == dir {
				break
			}
			dir = filepath.Dir(dir)
		}
		fs := output("findmnt", "-n", "-o", "FSTYPE", "-T", dir)
		if fs == "9p" || fs == "drvfs" || strings.HasPrefix(fs, "ntfs") {
			log.Fatalf("use a native Linux filesystem for %s (found %s)", path, fs)
		}
	}
}

func output(name string, args ...string) string {
	return strings.TrimSpace(string(command(name, args...)))
}

func environment(raw []byte, flags []string) string {
	rev := output("git", "rev-parse", "HEAD")
	if output("git", "status", "--porcelain") != "" {
		rev += " (dirty)"
	}
	var system, kernel string
	switch runtime.GOOS {
	case "linux":
		system = output("sh", "-c", `. /etc/os-release && echo "$PRETTY_NAME"`)
		kernel = output("uname", "-r")
	case "darwin":
		system = "macOS " + output("sw_vers", "-productVersion")
		kernel = output("uname", "-r")
	case "windows":
		kernel = output("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[Environment]::OSVersion.Version.ToString()")
		system = "Windows"
	}
	cpu := runtime.GOARCH
	for line := range strings.Lines(string(raw)) {
		if name, ok := strings.CutPrefix(line, "cpu: "); ok && strings.TrimSpace(name) != "" {
			cpu = strings.TrimSpace(name)
			break
		}
	}
	if cpu == runtime.GOARCH && runtime.GOOS == "darwin" {
		cpu = output("sysctl", "-n", "machdep.cpu.brand_string")
	}
	return fmt.Sprintf(`Revision: %s
CPU: %s (%d logical CPUs)
OS: %s, kernel %s
Toolchain: %s %s/%s CGO_ENABLED=0
Build flags: %s
Microbenchmarks: %d repetitions, %s per sample, one logical processor
Summary: %s
Reproduce: go run ./bench/client
`, rev, cpu, runtime.NumCPU(), system, kernel, runtime.Version(), runtime.GOOS, runtime.GOARCH,
		strings.Join(flags, " "), repetitions, benchTime, benchstat)
}
