package toolexec

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
)

// Outcome is how a tool run ended, classified for reporting. Everything
// that reports a Result to people (a tool span, the wrapper's stderr) reports
// its Outcome, so they all say the same thing.
type Outcome struct {
	// Exited reports whether the tool exited by itself. ExitCode is then its
	// exit code, including 0. A tool that could not start, was killed by a
	// signal or could not be waited for did not exit by itself, and has no
	// exit code to report.
	Exited   bool
	ExitCode int

	// Err is why the run failed, nil when the tool exited 0: ExitStatus for
	// a non-zero exit, Result.Err for a tool that could not start or be
	// waited for, and for a signal the signal joined (errors.Join) with
	// Result.Err when that is a separate failure.
	Err error
}

// Classify classifies how a tool run ended:
//   - Killed by a signal: not exited; Err is "signal: <name>", joined with
//     res.Err unless res.Err is only the *exec.ExitError of the same signal
//     kill, which would say the same thing twice.
//   - res.Err set without a signal (start or wait failure): not exited; Err
//     is res.Err.
//   - Otherwise the tool exited with res.ExitCode; Err is ExitStatus when
//     that is not 0.
func Classify(res Result) Outcome {
	return Event{}.Classify(res)
}

// Classify adds the tool name and optional import path to a signal diagnostic.
func (ev Event) Classify(res Result) Outcome {
	switch {
	case res.Signal != nil:
		message := "signal: " + res.Signal.String()
		if ev.Tool != "" {
			tool := ev.Tool
			if ev.ImportPath != "" {
				tool += " [" + ev.ImportPath + "]"
			}
			message += " (" + tool + ")"
		}
		extra := res.Err
		if ownExitError(extra, res.Signal) {
			extra = nil
		}
		return Outcome{Err: errors.Join(errors.New(message), extra)}
	case res.Err != nil:
		return Outcome{Err: res.Err}
	case res.ExitCode != 0:
		return Outcome{Exited: true, ExitCode: res.ExitCode, Err: ExitStatus(res.ExitCode)}
	}
	return Outcome{Exited: true}
}

// ExitStatus is the error of a tool that exited by itself with code, which
// is not 0: "exit status N", as os/exec words it.
func ExitStatus(code int) error {
	return errors.New("exit status " + strconv.Itoa(code))
}

// ownExitError reports whether err is only the *exec.ExitError of a
// process that sig killed: it is or wraps one whose ProcessState ended by
// sig, and adds no text of its own.
func ownExitError(err error, sig os.Signal) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ProcessState == nil || err.Error() != exitErr.Error() {
		return false
	}
	s, _, ok := signaled(exitErr.ProcessState)
	return ok && s == sig
}
