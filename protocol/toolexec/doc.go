// Package toolexec parses the arguments go passes to a -toolexec program
// (see `go help build`) into an Event: the tool, its import path, the files
// it writes and its action ID. It also runs tools through a chain of
// interceptors (ADR 0011): Run parses the arguments once into an
// Invocation, Chain composes Interceptors around a terminal Handler, and
// Exec is the pass-through terminal that runs the tool unchanged.
//
// # Interceptor contract
//
// An Interceptor must follow these rules, because go hashes a tool's
// -V=full output into every action ID and replays a compile's or link's
// output on every cache hit:
//
//   - It never rewrites or drops the tool's stdout or stderr. Teeing them
//     is allowed; adding to them is not.
//   - It keeps its warnings off the Invocation's Stdout and Stderr. When
//     using gobuildd interceptors, the program must install a default slog
//     handler that keeps diagnostics off both streams before running the chain.
//   - The Invocation is read-only. To run something other than the tool
//     (for example to dispatch it elsewhere), it returns its own Result
//     instead of calling next.
//   - It observes the tool process through a ProcessHook registered with
//     Invocation.AddProcessHook, not by starting a process itself. A
//     BeforeStart hook may set process attributes such as SysProcAttr on
//     the command, but must not change its Path, Args, Env, Dir or stdio.
//     The package does not enforce this.
//   - Chain does not recover panics: an interceptor that may panic recovers
//     itself.
//
// The package imports only the standard library.
//
// The API is unstable: it may change in any release, and the package may
// move to its own module.
package toolexec
