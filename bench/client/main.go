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
	name        string
	description string
	wrapper     string // empty for Direct
	env         []string
	span        bool
	warning     bool
}

func processes(report io.Writer, dir string) {
	const warmup, samples = 30, 300
	const direct, minimal, padded, off = "Direct", "Mini", "MiniSame", "Off"
	client := executable(dir, "gobuildd")
	info, err := os.Stat(client)
	check(err)
	mini := executable(dir, "mini")
	miniSame := executable(dir, "mini-same")
	// Keep Mini's executable image intact. Only the on-disk length changes.
	image, err := os.ReadFile(mini)
	check(err)
	padding := info.Size() - int64(len(image))
	if padding <= 0 {
		log.Fatal("expected mini to be smaller than gobuildd")
	}
	check(os.WriteFile(miniSame, append(image, make([]byte, padding)...), 0o755))
	cases := []scenario{
		{name: direct, description: "Run the no-op compiler alone."},
		{name: minimal, wrapper: mini, description: "Start the compiler and wait in a minimal Go wrapper."},
		{name: padded, wrapper: miniSame, description: "Run Mini padded with trailing zeros to match gobuildd's file size."},
		// Keep the gobuildd scenarios aligned with BenchmarkToolexecSetup in internal/client.
		{name: off, wrapper: client, description: "Run gobuildd with all interceptors disabled."},
		{name: "Serial", wrapper: client, env: []string{serial}, description: "Acquire and release an uncontended compile lock."},
		{name: "Dispatch", wrapper: client, env: []string{dispatch}, description: "Check remote dispatch rules and compile locally."},
		{name: "Tracing", wrapper: client, env: []string{trace}, span: true, description: "Write one tool span to the local session."},
		{name: "All", wrapper: client, env: []string{serial, dispatch, trace, rusage}, span: true, description: "Combine serial, dispatch, tracing and resource usage."},
		{name: "InvalidSerial", wrapper: client, env: []string{"GOBUILDD_SERIAL_PACKAGES=["}, warning: true, description: "Log one invalid-rule warning and run without a lock."},
	}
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
			path, args := s.wrapper, wrappedArgs
			if path == "" {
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
		"client_bytes": info.Size(), "mini_bytes": len(image), "mini_same_bytes": info.Size(),
		"warmup": warmup, "samples": samples, "durations_ns": times,
	}, "", "  ")
	check(err)
	write("process.json", data)

	fmt.Fprintf(report, "## Toolexec processes\n\nMini is %d bytes. MiniSame and gobuildd are each %d bytes. %d warm-ups and %d samples per scenario in rotating order.\n\n",
		len(image), info.Size(), warmup, samples)
	fmt.Fprintln(report, "Parentheses show the difference in milliseconds from Direct at the same percentile.")
	fmt.Fprintln(report)
	fmt.Fprintln(report, "| Scenario | Description | p50 (ms) | p95 (ms) |")
	fmt.Fprintln(report, "|---|---|---:|---:|")
	for _, t := range times {
		slices.Sort(t)
	}
	// Nearest-rank percentiles, converting from nanoseconds.
	ms := func(t []time.Duration, p int) float64 {
		return float64(t[(len(t)*p-1)/100]) / float64(time.Millisecond)
	}
	cell := func(name string, p int) string {
		value := ms(times[name], p)
		if name == direct {
			return fmt.Sprintf("%.3f", value)
		}
		return fmt.Sprintf("%.3f (%+.3f)", value, value-ms(times[direct], p))
	}
	for _, s := range cases {
		fmt.Fprintf(report, "| %s | %s | %s | %s |\n", s.name, s.description, cell(s.name, 50), cell(s.name, 95))
	}
	p50 := func(name string) float64 { return ms(times[name], 50) }
	fmt.Fprintln(report, "\n| p50 comparison | Difference (ms) |")
	fmt.Fprintln(report, "|---|---:|")
	fmt.Fprintf(report, "| Mini − Direct (extra wrapper process) | %.3f |\n", p50(minimal)-p50(direct))
	fmt.Fprintf(report, "| MiniSame − Mini (file padding) | %.3f |\n", p50(padded)-p50(minimal))
	fmt.Fprintf(report, "| Off − MiniSame (gobuildd at equal file size) | %.3f |\n", p50(off)-p50(padded))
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
