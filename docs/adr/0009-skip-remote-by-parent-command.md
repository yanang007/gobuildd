# Skip the remote backend when the parent command matches a rule

`go list` queries package metadata and writes index entries keyed on absolute paths and file mtimes. Those entries never hit on another machine, but every `go list` still sends a remote get for each of them. The kind-skip (ADR 0004) only fires on put, so it cannot stop the get flood.

gobuildd reads the parent process command line at session start and matches it against `GOBUILDD_SKIP_COMMANDS`, a comma-separated list of RE2 regexes. A match replaces the chain with a local-only one: every get and put bypasses the remote backend, and local disk stays active. A `!`-prefixed rule is negative (un-skip); the first matching rule decides. `none` disables the feature.

The default value is:

```
!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)
```

It skips a plain `go list` (metadata only, no cross-machine value) but passes through `go list -export` and `go list -compiled` (real compilation, archive entries that other machines can use). `go/packages` always passes `-export=false -compiled=false` explicitly, so the `(=true)?` guard keeps those calls in the skip path.

The rules are compiled when the client reads its environment, not when the first request arrives. An invalid regex makes `gobuildd` exit at startup and names `GOBUILDD_SKIP_COMMANDS` and the failing rule, the same way an unknown `GOBUILDD_SKIP_KINDS` name does. The parent process is read by `internal/procx`. It exposes two layers: `Parent()` returns the raw executable path and argv (platform-specific), and `Process.Command(goos)` normalises the exe basename and returns `[exe, argv[1:]...]` as a pure function. The match input is `Command(runtime.GOOS)` joined with single spaces. `Parent()` fails silently on unsupported platforms (FreeBSD and others return `errors.ErrUnsupported`) and on any read error; the session continues without skipping and records a `parentproc failed` event on the session span. A match sets `gobuildd.skip_command` on the session span. Get and put spans of a session without a remote carry a separate `gobuildd.local_only` marker, so their result attributes keep describing the cache outcome.

We rejected an environment-variable hint (`GOBUILDD_MODE=list`) because it requires every caller to cooperate. We rejected matching only the executable name because `go build` and `go list` share the same binary. We rejected negative lookahead in the default regex because Go's standard library uses RE2, which does not support it; a second negative rule achieves the same result without a new dependency.

Known limitations: `go -C dir list` is not matched by the default rule (`-C` precedes the subcommand); regex patterns cannot contain a literal comma (use `\x2c`); `{}` quantifiers are not supported; an executable whose name starts with `!` cannot be expressed; bool flag values `=1` and `=t` are not covered by the default exclusion; arguments containing spaces cause join ambiguity. On unsupported platforms, set `GOCACHEPROG=` to disable caching entirely.

The user-facing description lives in `README.md` and `README.zh-CN.md`, next to the other environment variables. This repo has no separate configuration page under `docs/en/` or `docs/zh-CN/`; those directories hold examples only.
