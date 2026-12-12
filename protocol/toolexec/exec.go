package toolexec

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// waitDelay bounds how long Exec waits for the tool's stdio to close after
// the tool exits, or after it is killed once ctx is done (a grandchild may
// hold stdio open).
const waitDelay = 5 * time.Second

// Exec is the pass-through terminal Handler: it runs the tool unchanged with
// the invocation's environment, directory and stdio, calling the
// invocation's process hooks around it. When ctx is done the tool is killed,
// and Result.Err wraps ctx's error.
//
// After every BeforeStart hook has run and before Start, Exec decides as
// cmd/go does whether the final command needs a response file
// (NeedsResponseFile on cmd.Path and cmd.Args). If it does, cmd.Args becomes
// {cmd.Args[0], "@" + file} for a file written by WriteResponseFile, which
// is removed once Exec is done with the tool: after Wait, and also when
// Start fails. A failed write returns Result{ExitCode: 1, Err} without
// running the tool. The Event, the hooks and every interceptor see the full
// argv; only the started process sees "@file".
func Exec(ctx context.Context, inv *Invocation) Result {
	ev := inv.event
	cmd := exec.CommandContext(ctx, ev.Path, ev.Args...)
	cmd.WaitDelay = waitDelay
	cmd.Env = inv.Env() // a copy, so a hook that breaks the contract cannot change inv
	cmd.Dir = inv.dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inv.stdin, inv.stdout, inv.stderr
	for _, h := range inv.hooks {
		if err := h.BeforeStart(cmd); err != nil {
			return Result{ExitCode: 1, Err: err}
		}
	}
	if cmdNeedsResponseFile(cmd) {
		args, cleanup, err := WriteResponseFile(cmd.Args)
		if err != nil {
			return Result{ExitCode: 1, Err: err}
		}
		// Deferred, so the file goes on every return below: after Wait,
		// after a Start failure and after a kill. The tool has exited by
		// then, so nothing holds the file open, even on Windows.
		defer cleanup()
		cmd.Args = args
	}
	if err := cmd.Start(); err != nil {
		return Result{ExitCode: startExitCode(err), Err: err}
	}
	for _, h := range inv.hooks {
		h.AfterStart(cmd.Process)
	}
	err := cmd.Wait()
	for _, h := range inv.hooks {
		h.AfterWait(cmd.ProcessState, err)
	}
	res := waitResult(cmd, err)
	// A kill shows up as the killed process's exit status, not as ctx's
	// error. A tool that exited 0 succeeded even if ctx was done by the time
	// Wait returned.
	if ctxErr := ctx.Err(); ctxErr != nil && res.Err == nil && res.ExitCode != 0 {
		res.Err = fmt.Errorf("tool stopped: %w", ctxErr)
	}
	return res
}

// cmdNeedsResponseFile reports whether cmd's final command needs a response
// file. cmd/go always spells the suffix ".exe" (cfg.ToolExeSuffix), and so
// do executor discovery and os/exec.LookPath, which lowercases PATHEXT. But
// the executor's toolchain registry accepts a compile path such as
// `C:\go\pkg\tool\windows_amd64\compile.EXE`, since Windows names are
// case-insensitive: its isCompile and Event.Tool both drop the suffix
// case-insensitively and read it as "compile". Respelling the suffix here
// keeps this decision consistent with them, while NeedsResponseFile stays
// as case-sensitive as cmd/go. All three compare the base name
// case-sensitively, so COMPILE.EXE is not compile to any of them.
func cmdNeedsResponseFile(cmd *exec.Cmd) bool {
	path := cmd.Path
	if ext := filepath.Ext(path); ext != ".exe" && strings.EqualFold(ext, ".exe") {
		path = path[:len(path)-len(ext)] + ".exe"
	}
	return NeedsResponseFile(path, cmd.Args)
}

// waitResult maps how a started tool ended to a Result: its own exit code,
// 128+N when killed by signal N, or 1 with Err when Wait itself failed.
func waitResult(cmd *exec.Cmd, err error) Result {
	if ps := cmd.ProcessState; ps != nil {
		if sig, n, ok := signaled(ps); ok {
			return Result{ExitCode: exitSignal + n, Signal: sig}
		}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return Result{ExitCode: exitErr.ExitCode()}
	}
	if err != nil {
		code := 1
		if ps := cmd.ProcessState; ps != nil && ps.ExitCode() > 0 {
			code = ps.ExitCode() // e.g. exec.ErrWaitDelay after a normal exit
		}
		return Result{ExitCode: code, Err: err}
	}
	return Result{}
}

// Exit codes for a tool that did not exit by itself, as in sh.
const (
	exitNotExecutable = 126
	exitNotFound      = 127
	exitSignal        = 128 // plus the signal number
)

// startExitCode maps a Start error to an exit code: 127 when the tool does
// not exist, 126 when it may not or cannot be executed, and 1 otherwise.
func startExitCode(err error) int {
	switch {
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return exitNotFound
	case errors.Is(err, fs.ErrPermission), badExecFormat(err):
		return exitNotExecutable
	}
	return 1
}
