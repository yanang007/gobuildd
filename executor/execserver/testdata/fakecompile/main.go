// Command fakecompile stands in for compile in executor tests.
//
// It answers -V=full with $FAKECOMPILE_VERSION, or a fake version. Run
// otherwise, it does what $FAKECOMPILE says, or else what the file
// "<executable>.mode" says, since the executor runs compile with only an
// allowlisted environment: "kill" kills itself with SIGKILL, "sleep" sleeps
// until it is killed, "crash" exits with status 3 and no output, anything
// else prints a compile error and exits with status 3.
package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-V=full" {
		v := os.Getenv("FAKECOMPILE_VERSION")
		if v == "" {
			v = "compile version go0.0.0-fake"
		}
		fmt.Println(v)
		return
	}
	switch mode() {
	case "kill":
		killSelf()
	case "sleep":
		time.Sleep(time.Hour)
	case "crash":
		os.Exit(3) // no diagnostic, as a crash or a kill leaves it
	}
	fmt.Println("p.go:1:1: fake compile error") // compile reports errors on stdout
	os.Exit(3)
}

func mode() string {
	if m := os.Getenv("FAKECOMPILE"); m != "" {
		return m
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	b, _ := os.ReadFile(exe + ".mode")
	return strings.TrimSpace(string(b))
}
