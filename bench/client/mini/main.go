// Command mini accepts the same "toolexec <tool> [args...]" invocation as
// gobuildd and only starts the benchmark tool and waits for it.
package main

import (
	"os"
	"os/exec"
)

func main() {
	if len(os.Args) < 3 || os.Args[1] != "toolexec" {
		os.Exit(2)
	}
	cmd := exec.Command(os.Args[2], os.Args[3:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Exit(1)
	}
}
