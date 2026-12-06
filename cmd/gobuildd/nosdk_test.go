package main

import (
	"os/exec"
	"strings"
	"testing"
)

// sdkPrefixes are the OpenTelemetry packages only the server may link: the
// SDK and the OTLP exporters built on it. The client records spans without
// the SDK and spools them for `gobuildd trace` to export (ADR 0007).
var sdkPrefixes = []string{
	"go.opentelemetry.io/otel/sdk",
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace",
}

func isSDK(pkg string) bool {
	for _, p := range sdkPrefixes {
		if pkg == p || strings.HasPrefix(pkg, p+"/") {
			return true
		}
	}
	return false
}

// deps returns the packages the package in dir depends on, itself included.
func deps(t *testing.T, dir string) []string {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", ".")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var stderr string
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("go list -deps in %s: %v\n%s", dir, err, stderr)
	}
	return strings.Fields(string(out))
}

func TestClientDoesNotLinkTheOTelSDK(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	for _, pkg := range deps(t, ".") {
		if isSDK(pkg) {
			t.Errorf("gobuildd links %s; only gobuildd-server may link the OTel SDK (ADR 0007)", pkg)
		}
	}

	// The server does link it, which shows the check above can fail.
	linked := false
	for _, pkg := range deps(t, "../gobuildd-server") {
		if isSDK(pkg) {
			linked = true
			break
		}
	}
	if !linked {
		t.Error("gobuildd-server links no OTel SDK package; the guard above checks nothing")
	}
}
