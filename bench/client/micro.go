package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strconv"
	"strings"
)

const (
	repetitions = 10
	benchTime   = "100ms"
)

func microbenchmarks(dir string) []byte {
	var raw bytes.Buffer
	for _, pkg := range []string{"warnlog", "internal/client"} {
		// Run each binary directly with a fixed environment. Even explicit
		// configurations can incur the cost of reading os.Environ.
		bin := executable(dir, "micro.test")
		command("go", "test", "-c", "-o", bin, "./"+pkg)
		cmd := exec.Command(bin, "-test.run=^TestToolexecSetupOff$", "-test.bench=^Benchmark(Warning|ToolexecSetup)$",
			"-test.benchmem", "-test.cpu=1", "-test.count="+strconv.Itoa(repetitions), "-test.benchtime="+benchTime)
		cmd.Env = measurementEnv()
		cmd.Stdout, cmd.Stderr = &raw, &raw
		if err := cmd.Run(); err != nil {
			log.Fatalf("%s: %v\n%s", cmd, err, raw.Bytes())
		}
	}
	seen := map[string]int{"BenchmarkToolexecSetup/Off": 0, "BenchmarkWarning/FileAppend": 0}
	for line := range strings.Lines(raw.String()) {
		if strings.HasPrefix(line, "Benchmark") {
			fields := strings.Fields(line)
			seen[fields[0]]++
			if fields[0] == "BenchmarkToolexecSetup/Off" && (len(fields) != 8 || fields[6] != "0" || fields[7] != "allocs/op") {
				log.Fatalf("expected allocation-free setup: %s", line)
			}
		}
	}
	for name, n := range seen {
		if n != repetitions {
			log.Fatalf("%s: got %d samples, want %d", name, n, repetitions)
		}
	}
	return raw.Bytes()
}

// Benchstat CSV has a separate table for each metric, with durations in
// seconds. Recombine the medians and display the units for each layer.
func summarize(report io.Writer, data []byte) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	check(err)
	var names []string
	var unit string
	values := make(map[string]map[string]string)
	for _, row := range rows {
		if len(row) != 3 {
			continue
		}
		name := row[0]
		if row[2] == "CI" {
			unit = row[1]
		} else if strings.HasPrefix(name, "Warning/") || strings.HasPrefix(name, "ToolexecSetup/") {
			if values[name] == nil {
				values[name] = make(map[string]string)
				names = append(names, name)
			}
			values[name][unit] = row[1]
		}
	}
	fmt.Fprintln(report, "## Benchstat medians")
	for _, layer := range []string{"Warning", "ToolexecSetup"} {
		header, scale := "Warning | ns/op", 1e9
		if layer == "ToolexecSetup" {
			header, scale = "Setup | µs/op", 1e6
		}
		fmt.Fprintf(report, "\n| %s | B/op | allocs/op |\n|---|---:|---:|---:|\n", header)
		found := false
		for _, name := range names {
			if short, ok := strings.CutPrefix(name, layer+"/"); ok {
				v := values[name]
				seconds, err := strconv.ParseFloat(v["sec/op"], 64)
				if err != nil || v["B/op"] == "" || v["allocs/op"] == "" {
					log.Fatalf("incomplete benchstat metrics for %s: %v", name, v)
				}
				found = true
				fmt.Fprintf(report, "| %s | %.4g | %s | %s |\n", short, seconds*scale, v["B/op"], v["allocs/op"])
			}
		}
		if !found {
			log.Fatalf("benchstat reported no %s measurements", layer)
		}
	}
	fmt.Fprintln(report)
}
