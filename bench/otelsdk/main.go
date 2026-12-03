// Command otelsdk is the #139 benchmark: the wall time of one traced
// `gobuildd toolexec` run of a no-op tool with the current in-house spans
// and with the OpenTelemetry SDK (cmd/gobuildd-otelsdk), plus a tracing-off
// baseline of each binary, and the size of both binaries. See
// docs/research/otel-sdk-toolexec.md. Run it from this directory:
//
//	go run . -n 1000 -warmup 50
//
// It lives in its own module so the SDK stays out of the main go.mod.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/internal/tracing"
)

// The parent span every traced run gets in TRACEPARENT, and its package.
const (
	traceID    = "4bf92f3577b34da6a3ce929d0e0e4736"
	parentID   = "00f067aa0ba902b7"
	importPath = "example.com/bench"
)

type variant struct {
	name    string
	bin     string
	env     []string
	traced  bool // a traced run must spool exactly one span
	checked bool // the first span was verified
	times   []time.Duration
	p50     time.Duration
}

func main() {
	n := flag.Int("n", 1000, "measured runs per variant")
	warmup := flag.Int("warmup", 50, "unmeasured warm-up runs per variant")
	repo := flag.String("repo", "../..", "root of the gobuildd checkout")
	flag.Parse()

	root, err := filepath.Abs(*repo)
	check(err)
	here, err := os.Getwd()
	check(err)
	tmp, err := os.MkdirTemp("", "otelsdk-bench-")
	check(err)
	defer os.RemoveAll(tmp)

	custom, sdk, tool := exe(tmp, "gobuildd"), exe(tmp, "gobuildd-otelsdk"), exe(tmp, "compile")
	build(root, custom, "./cmd/gobuildd")
	build(here, sdk, "./cmd/gobuildd-otelsdk")
	build(here, tool, "./cmd/nooptool")
	customS, sdkS := exe(tmp, "gobuildd-s"), exe(tmp, "gobuildd-otelsdk-s")
	build(root, customS, "./cmd/gobuildd", "-ldflags=-s -w")
	build(here, sdkS, "./cmd/gobuildd-otelsdk", "-ldflags=-s -w")

	session := filepath.Join(tmp, "session")
	common := slices.Concat(cleanEnv(os.Environ()), []string{
		"TOOLEXEC_IMPORTPATH=" + importPath,
		"TRACEPARENT=00-" + traceID + "-" + parentID + "-01",
		"GOBUILDD_TRACE_SESSION_DIR=" + session,
	})
	traced := slices.Concat(common, []string{"GOBUILDD_TRACE=1"})
	args := []string{"toolexec", tool,
		"-o", filepath.Join(tmp, "_pkg_.a"), "-p", importPath,
		"-buildid", "benchbenchbenchbench/benchbenchbenchbench",
		"-goversion", runtime.Version(), "-pack", "-complete",
		filepath.Join(tmp, "bench.go")}
	tracedCustom := &variant{name: "custom", bin: custom, env: traced, traced: true}
	tracedSDK := &variant{name: "sdk", bin: sdk, env: traced, traced: true}
	vs := []*variant{
		{name: "off", bin: custom, env: common},
		tracedCustom,
		tracedSDK,
		{name: "sdk-off", bin: sdk, env: common},
	}

	for range *warmup {
		for _, v := range vs {
			v.run(args, session)
		}
	}
	// Interleave the variants, rotating the order, so drift spreads evenly.
	for i := range *n {
		for j := range vs {
			v := vs[(i+j)%len(vs)]
			v.times = append(v.times, v.run(args, session))
		}
	}

	fmt.Printf("%s %s/%s, %d logical CPUs; %d measured runs per variant after %d warm-up runs, interleaved\n\n",
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), *n, *warmup)
	fmt.Println("| Variant | p50 | p90 | p99 | min | mean |")
	fmt.Println("|---|---|---|---|---|---|")
	for _, v := range vs {
		s := slices.Sorted(slices.Values(v.times))
		var sum time.Duration
		for _, d := range s {
			sum += d
		}
		v.p50 = pct(s, .50)
		fmt.Printf("| %s | %s | %s | %s | %s | %s |\n", v.name,
			ms(pct(s, .50)), ms(pct(s, .90)), ms(pct(s, .99)), ms(s[0]), ms(sum/time.Duration(len(s))))
	}

	fmt.Println("\n| Binary | Default build | -ldflags=\"-s -w\" |")
	fmt.Println("|---|---|---|")
	customSize, customStripped := size(custom), size(customS)
	sdkSize, sdkStripped := size(sdk), size(sdkS)
	fmt.Printf("| gobuildd | %d | %d |\n", customSize, customStripped)
	fmt.Printf("| gobuildd-otelsdk | %d | %d |\n", sdkSize, sdkStripped)
	fmt.Printf("| delta | %+d (%+.1f%%) | %+d (%+.1f%%) |\n",
		sdkSize-customSize, pctOf(sdkSize-customSize, customSize),
		sdkStripped-customStripped, pctOf(sdkStripped-customStripped, customStripped))

	d := tracedSDK.p50 - tracedCustom.p50
	rel := float64(d) / float64(tracedCustom.p50)
	verdict := "FAIL"
	if d <= time.Millisecond && rel <= 0.10 {
		verdict = "PASS"
	}
	fmt.Printf("\nSDK p50 increase over custom: %s (%+.1f%%); pass line <= 1 ms and <= 10%%: %s\n", ms(d), rel*100, verdict)
}

// run runs the variant once and returns its wall time. The wrapper must
// write nothing to the tool's stdout or stderr and must exit 0.
func (v *variant) run(args []string, session string) time.Duration {
	cmd := exec.Command(v.bin, args...)
	cmd.Env = v.env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	start := time.Now()
	err := cmd.Run()
	end := time.Now()
	if err != nil || out.Len() > 0 {
		fatalf("%s: %v: %q", v.name, err, out.String())
	}
	v.checkSpool(session, start, end)
	return end.Sub(start)
}

// checkSpool checks that a traced run left exactly one span file and an
// untraced one nothing, verifies the first span against the run's wall-clock
// bounds, and empties the session.
func (v *variant) checkSpool(session string, start, end time.Time) {
	entries, err := os.ReadDir(session)
	if err != nil && !os.IsNotExist(err) {
		fatalf("%s: %v", v.name, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := 0
	if v.traced {
		want = 1
	}
	if len(names) != want || (want == 1 && !strings.HasSuffix(names[0], ".json")) {
		fatalf("%s: session holds %v, want %d span file", v.name, names, want)
	}
	if want == 1 && !v.checked {
		v.checkSpan(filepath.Join(session, names[0]), start, end)
		v.checked = true
	}
	check(os.RemoveAll(session))
}

// spanFacts is what both variants' spans must share beyond the fixed
// expectations checkSpan tests directly.
type spanFacts struct {
	service string
	kind    tracing.SpanKind
	attrs   map[string]string
}

// ref holds the facts of the first verified span; every later one must match.
var ref *spanFacts

// checkSpan checks that the span is the expected tool span, timed within
// the wrapper run [start, end], and that both variants spool the same span:
// name, parent, service, kind and attributes.
func (v *variant) checkSpan(path string, start, end time.Time) {
	f, err := os.Open(path)
	check(err)
	defer f.Close()
	spans, err := tracing.ReadOTLP(f)
	check(err)
	if len(spans) != 1 {
		fatalf("%s: %d spans, want 1", v.name, len(spans))
	}
	s := spans[0]
	got := map[string]string{}
	for _, a := range s.Attrs {
		got[a.Key] = a.Value.String()
	}
	if s.Name != "compile "+importPath || s.TraceID.String() != traceID || s.ParentSpanID.String() != parentID ||
		got[tracing.ToolAttr] != "compile" || got[tracing.PackageAttr] != importPath ||
		got[tracing.ToolExitCodeAttr] != "0" {
		fatalf("%s: unexpected span %+v", v.name, s)
	}
	if s.Start.Before(start) || s.End.Before(s.Start) || s.End.After(end) {
		fatalf("%s: span [%v, %v] outside run [%v, %v]", v.name, s.Start, s.End, start, end)
	}
	facts := &spanFacts{service: s.Service, kind: s.Kind, attrs: got}
	if ref == nil {
		ref = facts
		return
	}
	if facts.service != ref.service || facts.kind != ref.kind || !maps.Equal(facts.attrs, ref.attrs) {
		fatalf("%s: span %+v differs from the first variant's %+v", v.name, *facts, *ref)
	}
}

// pct is the nearest-rank percentile p of sorted.
func pct(sorted []time.Duration, p float64) time.Duration {
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return sorted[max(i, 0)]
}

func ms(d time.Duration) string {
	return fmt.Sprintf("%.2f ms", float64(d)/float64(time.Millisecond))
}

func pctOf(d, base int64) float64 { return float64(d) / float64(base) * 100 }

func size(path string) int64 {
	fi, err := os.Stat(path)
	check(err)
	return fi.Size()
}

func exe(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func build(dir, out, pkg string, flags ...string) {
	args := slices.Concat([]string{"build", "-trimpath"}, flags, []string{"-o", out, pkg})
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		fatalf("go %s in %s: %v", strings.Join(args, " "), dir, err)
	}
}

// cleanEnv drops the variables the benchmark sets itself, so the caller's
// tracing or toolexec settings cannot leak into a run.
func cleanEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		if strings.HasPrefix(k, "GOBUILDD_") || strings.HasPrefix(k, "OTEL_") || strings.HasPrefix(k, "TOOLEXEC_") ||
			k == "TRACEPARENT" || k == "TRACESTATE" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func check(err error) {
	if err != nil {
		fatalf("%v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "otelsdk: "+format+"\n", args...)
	os.Exit(1)
}
