# Tools run through a protocol-level interceptor chain

Tracing, remote dispatch and resource usage grew as special cases inside `internal/toolexec.Run`: read-only hooks, a `Dispatch` callback and an rusage call, each with its own error handling. `gobuildd trace exec` has its own copy of the exit and signal handling, and the executor server will need the same pieces (#136). They now become interceptors in a chain defined by the public, standard-library-only package `protocol/toolexec`. This supersedes [ADR 0006](0006-toolexec-observes-only.md), whose cache-key and stderr rules it keeps, and amends [ADR 0008](0008-toolchain-protocols-public-two-binaries-flag-cli.md): `protocol/toolexec` now also holds the generic runtime that runs a tool through the chain, because the client, `gobuildd trace exec` and the executor share it, and a toolexec program outside this repo should not need gobuildd's internals to run a tool correctly. It still imports only the standard library. gobuildd's own interceptors (tracing, dispatch, rusage) and the client wrapper stay outside `protocol/`.

**Shapes.** The chain follows gRPC's unary interceptors:

```go
type Handler func(ctx context.Context, inv *Invocation) Result
type Interceptor func(ctx context.Context, inv *Invocation, next Handler) Result
func Chain(terminal Handler, interceptors ...Interceptor) Handler // first is outermost

type ProcessHook interface {
    BeforeStart(cmd *exec.Cmd) error
    AfterStart(p *os.Process)
    AfterWait(ps *os.ProcessState, err error)
}

type Result struct {
    ExitCode int
    Signal   os.Signal
    Err      error
}
```

`Exec` is the pass-through terminal handler and `Run` is a toolexec program's main: it parses argv and `TOOLEXEC_IMPORTPATH` once, runs the handler with the process's environment and stdio, prints `Result.Err` and returns `Result.ExitCode`. State travels only through `context.Context` and the `Invocation`; there is no key-value bag. Handlers return one `Result` whose `Err` carries the start or wait failure, rather than `(*Result, error)`, so there is a single way to say that a tool did not run, and a plain non-zero exit is not an error.

**Exit status.** `Exec` uses the shell's conventions: the child's own code; 128+N with `Signal` set when signal N killed it (decoded behind build tags, absent on platforms without signals); 127 when the tool is not found; 126 when it is not executable; 1 for any other start failure. `Exec` kills the tool when ctx is done and waits a bounded delay for its stdio to close.

**Read-only invocation.** The `Event`, environment, directory and stdio are read through accessors, and the event's slices are copies, so an interceptor cannot change what `Exec` runs or what another interceptor sees. To run something else (dispatch), an interceptor returns its own `Result` instead of calling `next`. Interceptors that need the process itself (rusage) register a `ProcessHook` on the invocation with `AddProcessHook`; `Exec` calls `BeforeStart` before starting (an error aborts the run, and the hooks that already ran get no further call), `AfterStart` only when the tool started, and `AfterWait` after waiting for it. `BeforeStart` receives the `*exec.Cmd` so that it can set process attributes such as `SysProcAttr`. It must not change `Path`, `Args`, `Env`, `Dir` or the stdio, because that would change the tool's output and with it the action IDs. This rule is part of the interceptor contract; the package does not enforce it.

**Fixed order, no registry.** The client assembles the chain at startup in a fixed order: tracing, dispatch, rusage, `Exec`. Tracing is outermost so its span covers a dispatched compile; rusage sits inside dispatch so it measures only a local tool. There is no public plugin registry: other programs compose their own chain from the package.

**Error isolation.** Interceptors never rewrite or drop the tool's stdout or stderr (teeing is allowed), because go hashes `-V=full` output into action IDs and replays a compile's stderr on every cache hit. They report warnings through `slog.Warn` and call `next` on their own runtime failures. Before running the chain, the command must configure the process-wide default handler to keep diagnostics off both tool streams. This applies to external users of the interceptors too. The public `warnlog.NewHandler` wraps `slog.TextHandler` for this purpose (#172). `Chain` does not recover panics: an interceptor that can panic recovers itself.

**Spans.** Interceptors depend only on the OpenTelemetry API. Dispatch and rusage write their attributes to `trace.SpanFromContext(ctx)`, a no-op span when tracing is off; the tracing interceptor owns the `TracerProvider`. `protocol/toolexec` itself imports only the standard library, which a test enforces.

**Migration.** `internal/toolexec`, `gobuildd trace exec` and the executor move onto the chain in later tickets; until then their behaviour is unchanged.

_Amended by #140: the tracing interceptor does not own the `TracerProvider`. The program that builds the chain (the client's toolexec setup) creates the provider, injects it into the tracing interceptor and shuts it down after the tool has run; the interceptor only starts and ends its span. `internal/toolexec` now runs on the chain, with the interceptors in `executor/tracing` and `executor/rusage`. A tool span sets `gobuildd.exit_code` only when the tool exited by itself; a start failure or a signal is recorded as an error status instead._

_Amended by #142: `gobuildd trace exec` now runs its command through `Exec` with two interceptors, `executor/sigforward` (outermost), which forwards interrupt and terminate signals to the command through a `ProcessHook` so that trace exec survives them to close its span, and `executor/rusage`, which writes to a recording span that trace exec adds to its command span. Its exit code is `Result.ExitCode`. `gobuildd toolexec` does not install `executor/sigforward`._

_Amended by #141: remote dispatch is the interceptor in `executor/dispatch`. It returns the remote compile's `Result` when the remote run is kept and calls `next` to fall back. It plans from the compile view cached on the `Event` and writes its decision, including the fallback reason, to the `gobuildd.dispatch` attribute of the span in ctx; `Result` carries no dispatch field. To import no `internal/` package, it receives the executor client, the package selection, the recorder for `GOBUILDD_EXEC_DEBUG_RECORD` and an outcome reporter from the program that builds the chain. `gobuildd toolexec` builds the dispatcher once, at chain assembly, and its reporter writes the dispatch spool for statistics. The interceptor itself logs each outcome error once (#172). The unused `executor.ErrFallback` is gone._

_Amended by #144: error isolation covers the interceptors' runtime failures, not their configuration. The program that builds the chain parses every interceptor's config at assembly, and an invalid value is an error naming the variable: `gobuildd toolexec` then builds no chain, runs no tool and exits 2. An interceptor never receives a partly valid config, so it has no configuration fallback of its own._

_Amended by #170. The optional serial interceptor runs inside dispatch and outside rusage. This puts local fallbacks under the same per-build group lock as other local compiles and includes waiting in the tool span. Serialization is a best-effort memory safeguard. As an exception to #144, invalid serial settings disable only serialization and send a warning to the session. If the work directory cannot be identified, coordination fails or the group goes too long without a lock handoff, the local compile proceeds unlocked._

_Amended by #161 and #165: `Exec` no longer passes `Args` through unchanged in every case. When cmd/go would pass the final command line in a response file (`NeedsResponseFile`: the tool's base name is in the format's list and the summed argument length exceeds `ExecArgLengthLimit`), `Exec` writes one with `WriteResponseFile` and starts the tool with `{Args[0], "@" + file}`, removing the file after `Wait`, or when `Start` fails. The format is that of the Go version the tool binary was built with, read with `debug/buildinfo` and cached by absolute path, size and mtime: GCC-style quoting for Go 1.27 and later, which also passes `pack` in response files, and one argument per line before that. If the version cannot be read, `Exec` starts the tool with the full argv; if the file cannot be written, it returns `Result{ExitCode: 1, Err}` without running the tool. The `Event`, the process hooks and every interceptor still see the full argv. `Exec` changes how the arguments are passed, not what they are, so the rule that `BeforeStart` must not change `Args` stands._
