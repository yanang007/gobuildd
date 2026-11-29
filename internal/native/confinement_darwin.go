package native

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

const sandboxLauncher = "--gobuildd-sandbox-exec"
const writePolicy = `(version 1)
(allow default)
(deny file-write*)
(allow file-write* (subpath (param "OUT")))`

// sandbox-exec reports both launch errors and compiler diagnostics as ordinary
// nonzero exits. A close-on-exec pipe distinguishes successful exec from an
// unavailable sandbox or compiler, without reserving compiler exit codes.
func init() {
	if len(os.Args) < 3 || os.Args[1] != sandboxLauncher {
		return
	}
	status := os.NewFile(3, "launch-status")
	unix.CloseOnExec(3)
	if _, err := status.WriteString("R"); err != nil {
		os.Exit(1)
	}
	err := unix.Exec(os.Args[2], os.Args[2:], os.Environ())
	fmt.Fprint(status, err)
	os.Exit(1)
}

func runCompiler(ctx context.Context, cmd *exec.Cmd, out string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	read, write, err := os.Pipe()
	if err != nil {
		return err
	}
	defer read.Close()
	args := []string{"-D", "OUT=" + out, "-p", writePolicy, self, sandboxLauncher, cmd.Path}
	args = append(args, cmd.Args[1:]...)
	child := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", args...)
	child.Dir, child.Env = cmd.Dir, cmd.Env
	child.Stdin, child.Stdout, child.Stderr = cmd.Stdin, cmd.Stdout, cmd.Stderr
	child.ExtraFiles = []*os.File{write}
	err = child.Start()
	write.Close()
	if err != nil {
		return err
	}
	status, readErr := io.ReadAll(io.LimitReader(read, 4096))
	err = child.Wait()
	if readErr != nil {
		return readErr
	}
	if string(status) != "R" {
		return fmt.Errorf("sandboxed compiler launch failed (%v): %s", err, status)
	}
	return err
}
