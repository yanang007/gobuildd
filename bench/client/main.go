// Command client measures warning logging, setup and toolexec startup.
// Run go run ./bench/client from the repository root.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/internal/tracing"
)

const (
	pkg      = "example/p"
	traceID  = "4bf92f3577b34da6a3ce929d0e0e4736"
	parentID = "00f067aa0ba902b7"
	parent   = "00-" + traceID + "-" + parentID + "-01"
	serial   = "GOBUILDD_SERIAL_PACKAGES=^example/"
	dispatch = "GOBUILDD_DISPATCH_PACKAGES=^remote/"
	trace    = "GOBUILDD_TRACE=1"
	rusage   = "GOBUILDD_TRACE_RUSAGE=1"
)

type scenario struct {
	name    string
	env     []string
	span    bool
	warning bool
}

func processes(report io.Writer, dir string) {
	const warmup, samples = 30, 300
	const direct = "Direct"
	cases := []scenario{
		{name: direct},
		// Keep the wrapped scenarios aligned with BenchmarkToolexecSetup in internal/client.
		{name: "Off"},
		{name: "Serial", env: []string{serial}},
		{name: "Dispatch", env: []string{dispatch}},
		{name: "Tracing", env: []string{trace}, span: true},
		{name: "All", env: []string{serial, dispatch, trace, rusage}, span: true},
		{name: "InvalidSerial", env: []string{"GOBUILDD_SERIAL_PACKAGES=["}, warning: true},
	}
	client := executable(dir, "gobuildd")
	info, err := os.Stat(client)
	check(err)
	work, err := os.MkdirTemp(dir, "go-build")
	check(err)
	session := filepath.Join(dir, "session")
	check(os.Mkdir(session, 0o700))
	compiler := executable(dir, "compile")
	compilerArgs := []string{"-o", filepath.Join(work, "b001", "_pkg_.a"), "-p", pkg,
		"-buildid", "benchbenchbenchbench/benchbenchbenchbench", "p.go"}
	wrappedArgs := append([]string{"toolexec", compiler}, compilerArgs...)
	env := append(measurementEnv(), "TOOLEXEC_IMPORTPATH="+pkg, "TRACEPARENT="+parent, "GOBUILDD_TRACE_SESSION_DIR="+session)
	for i := range 80 {
		env = append(env, fmt.Sprintf("VAR_%d=value", i))
	}
	times := make(map[string][]time.Duration)
	// Rotate the first scenario every round to distribute drift evenly.
	for i := range warmup + samples {
		for j := range cases {
			s := cases[(i+j)%len(cases)]
			path, args := client, wrappedArgs
			if s.name == direct {
				path, args = compiler, compilerArgs
			}
			cmd := exec.Command(path, args...)
			cmd.Env = append(env, s.env...)
			d := s.run(cmd, session)
			if i >= warmup {
				times[s.name] = append(times[s.name], d)
			}
		}
	}
	data, err := json.MarshalIndent(map[string]any{
		"client_bytes": info.Size(), "warmup": warmup, "samples": samples, "durations_ns": times,
	}, "", "  ")
	check(err)
	write("process.json", data)

	fmt.Fprintf(report, "## Toolexec processes\n\nClient size %d bytes. %d warm-ups and %d samples per scenario in rotating order.\n\n",
		info.Size(), warmup, samples)
	fmt.Fprintln(report, "Direct runs the no-op compiler alone. Off runs it through gobuildd with all interceptors disabled.")
	fmt.Fprintln(report)
	fmt.Fprintln(report, "| Scenario | p50 (ms) | p95 (ms) | p50 − Direct p50 (ms) |")
	fmt.Fprintln(report, "|---|---:|---:|---:|")
	for _, t := range times {
		slices.Sort(t)
	}
	// Nearest-rank percentiles, converting from nanoseconds.
	ms := func(t []time.Duration, p int) float64 {
		return float64(t[(len(t)*p-1)/100]) / float64(time.Millisecond)
	}
	baseline := ms(times[direct], 50)
	for _, s := range cases {
		t := times[s.name]
		p50 := ms(t, 50)
		fmt.Fprintf(report, "| %s | %.3f | %.3f | %.3f |\n", s.name, p50, ms(t, 95), p50-baseline)
	}
}

func (s scenario) run(cmd *exec.Cmd, session string) time.Duration {
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	if err != nil || out.String() != "compiler stdout\n" || stderr.String() != "compiler stderr\n" {
		log.Fatalf("%s: %v, stdout %q, stderr %q", s.name, err, out.String(), stderr.String())
	}

	entries, err := os.ReadDir(session)
	check(err)
	var span, warning bool
	for _, e := range entries {
		path := filepath.Join(session, e.Name())
		data, err := os.ReadFile(path)
		check(err)
		switch {
		case e.Name() == "warnings.log":
			if !bytes.HasPrefix(data, []byte(`gobuildd toolexec: level=WARN msg="serial disabled"`)) ||
				!bytes.Contains(data, []byte("GOBUILDD_SERIAL_PACKAGES")) || bytes.Count(data, []byte("\n")) != 1 {
				log.Fatalf("%s: unexpected warning %q", s.name, data)
			}
			warning = true
		case strings.HasSuffix(e.Name(), ".json") && !span:
			spans, err := tracing.ReadOTLP(bytes.NewReader(data))
			check(err)
			if len(spans) != 1 || spans[0].Name != "compile "+pkg ||
				spans[0].TraceID.String() != traceID || spans[0].ParentSpanID.String() != parentID {
				log.Fatalf("%s: unexpected spans %+v", s.name, spans)
			}
			span = true
		default:
			log.Fatalf("%s: unexpected session file %q", s.name, path)
		}
		check(os.Remove(path))
	}
	if span != s.span || warning != s.warning {
		log.Fatalf("%s: span=%t warning=%t, want span=%t warning=%t", s.name, span, warning, s.span, s.warning)
	}
	return elapsed
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
