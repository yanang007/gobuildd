package client_test

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/yanang007/gobuildd/internal/client"
)

func BenchmarkToolexecSetup(b *testing.B) {
	// Keep the cost of scanning a typical build environment visible.
	env := []string{"TOOLEXEC_IMPORTPATH=example/p"}
	for i := range 80 {
		env = append(env, fmt.Sprintf("VAR_%d=value", i))
	}
	const (
		serial   = "GOBUILDD_SERIAL_PACKAGES=^example/"
		dispatch = "GOBUILDD_DISPATCH_PACKAGES=^remote/"
		trace    = "GOBUILDD_TRACE=1"
		rusage   = "GOBUILDD_TRACE_RUSAGE=1"
	)
	// Keep these scenarios aligned with the process runs in bench/client.
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{"Off", nil},
		{"Serial", []string{serial}},
		{"Dispatch", []string{dispatch}},
		{"Tracing", []string{trace}},
		{"All", []string{serial, dispatch, trace, rusage}},
		{"InvalidSerial", []string{"GOBUILDD_SERIAL_PACKAGES=["}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			// A fixed, non-nil environment avoids inherited settings and file I/O.
			// InvalidSerial formats a warning without a session.
			var stderr bytes.Buffer
			opts := client.ToolexecOptions{
				Env:    append(env, tc.env...),
				Stdout: io.Discard,
				Stderr: &stderr,
			}
			// Missing argv stops execution just after setup. A configuration
			// error would also exit 2, so verify the diagnostic before timing.
			if code := client.Toolexec(nil, opts); code != 2 || stderr.String() != "gobuildd toolexec: missing tool\n" {
				b.Fatalf("setup exited %d with %q", code, stderr.String())
			}
			opts.Stderr = io.Discard
			for b.Loop() {
				client.Toolexec(nil, opts)
			}
		})
	}
}
