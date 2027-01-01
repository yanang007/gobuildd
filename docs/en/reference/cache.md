English | [简体中文](../../zh-CN/reference/cache.md)

# Cache behavior and statistics

Look up counters for a single Go command, directory selection and filtering rules.

[Client summary](#client-summary) · [Entry kinds](#entry-kinds) · [Parent command filters](#skipping-the-remote-by-parent-command) · [How the cache works](../guides/remote-cache.md)

## Requirements and cross-machine hits

- **Go 1.24 or later** on the clients (`GOCACHEPROG` became generally available in Go 1.24).
- **Use the same Go version.** The action ID go uses as a cache key includes the Go version, GOOS/GOARCH, build flags and environment variables. Runners share hits with each other, and with the server host, only when these match.
- **Use `GOFLAGS=-trimpath`.** Without `-trimpath`, the compile cache key includes each package's source directory, so a checkout in a different directory misses. The standard library is unaffected, and dependencies hit only when the module cache path is the same. With `-trimpath`, the key contains no directory paths, so builds of the same module from different working directories share hits.
- **Use `GODEBUG=goindex=0` in CI.**[^goindex] The package index lets one machine skip re-parsing directories that did not change. CI checks the code out afresh, so these entries almost never hit. Turning it off does not change build results, compiled packages still come from the cache, and it saves one server lookup per index.
- **Use a fixed `-o` path.** go hashes the `-o` output path into an action ID, so `go build -o /tmp/job-1234/app` and `go build -o /tmp/job-5678/app` miss on that step. Use a stable path such as `-o bin/app` relative to the checkout.

[^goindex]: `goindex` is an undocumented setting: the source declares it as `godebug.New("#goindex")` ([go1.25.7](https://github.com/golang/go/blob/go1.25.7/src/cmd/go/internal/modindex/read.go#L37)), where the `#` prefix marks it as undocumented. A Go maintainer [says](https://github.com/golang/go/issues/69179#issuecomment-2361218222) in golang/go#69179 that turning the index off should not cause correctness problems. See [docs/research/go-cache-entry-kinds.md](https://github.com/yanang007/gobuildd/blob/master/docs/research/go-cache-entry-kinds.md).

## Client summary

At the end of each go command, `gobuildd prog` prints one line to stderr:

```
gobuildd: get=812 hit_local=3 hit_remote=790 miss=19 put=19 upload_ok=12 upload_fail=0 skip=7 rejected=0 drain=41ms upload_kinds(skipped/uploaded)=index:7/0,archive:0/6,empty:0/6
```

| Field | Scope |
| --- | --- |
| `get`, `put` | Lookups and writes requested by Go. |
| `hit_local`, `hit_remote` | Hits from local disk and the remote server, respectively. |
| `miss` | Lookups that returned no cached object. |
| `upload_ok`, `upload_fail` | Objects successfully uploaded and objects whose uploads failed. |
| `skip`, `rejected` | Skipped objects by kind and the subset refused by the server. |
| `drain` | Time spent waiting for pending uploads at command exit. |
| `dispatch`, `fallback` | Remote compiles and local retries when dispatch is enabled. |

`skip` counts objects stored locally but not uploaded because of their kind (see [Entry kinds](#entry-kinds)), and `rejected` the part of those the server refused.

`upload_kinds(skipped/uploaded)=` breaks uploads down by kind, as `<kind>:<skipped>/<uploaded>`; the field name spells out the order. In the example, 7 indexes were kept local and 6 archives and 6 empty objects were uploaded.

- `skipped`: objects of that kind not uploaded, because `GOBUILDD_SKIP_KINDS` lists the kind or the server refused it. Summed over kinds, this is `skip`.
- `uploaded`: objects of that kind uploaded successfully. Summed over kinds, this is `upload_ok`.

Failed uploads count in neither, only in `upload_fail`. Kinds with nothing skipped or uploaded are left out, and the field is `-` when there are none, for example without `GOBUILDD_URL`.

## Private setup (default)

By default, `gobuildd prog` uses a private local cache directory, `<user cache dir>/gobuildd`, created automatically if it does not exist. Nothing else is required on a fresh machine.

## Shared setup

Set `GOBUILDD_SHARE=1` to use the machine's own `GOCACHE` as the local cache directory. Builds through `gobuildd prog` and plain `go` builds on that machine then share one cache, so neither repeats the other's work.

The cache directory is resolved in this order:

1. `GOBUILDD_DIR`, if set.
2. `go env GOCACHE`, which also honours `go env -w` settings.
3. If the `go` command is missing or fails, go's own rule: `$GOCACHE`, otherwise `<user cache dir>/go-build`. gobuildd logs that it fell back.

The directory must already be a GOCACHE: gobuildd refuses to start unless it holds the `README` file go writes when it initializes a cache dir. To initialize a fresh directory:

::: code-group

```sh [Linux / macOS]
export GOCACHE=/path/to/cache
go build std
```

```powershell [Windows]
$env:GOCACHE = 'C:\path\to\cache'
go build std
```

:::

Set `GOBUILDD_DIR` to the directory you initialized and set `GOBUILDD_SHARE=1`.

When `gobuildd prog` runs as go's `GOCACHEPROG`, a fresh directory needs no such step: go creates its `GOCACHE` and writes the `README` (in `initDefaultCache`, `cmd/go/internal/cache/default.go`) before it starts `GOCACHEPROG`. gobuildd itself never writes the `README`.

`GOCACHE=off` is an error in shared mode.

All other client variables (`GOBUILDD_URL`, `GOBUILDD_TOKEN`, etc.) apply in both modes.

## Behavior when the server is slow or down

- **Lookups:** a remote get that fails, or whose response does not start within `GOBUILDD_TIMEOUT`, counts as a miss, and go compiles the object itself. After 3 consecutive remote failures, the client skips the server for the rest of that go command. The next go command starts a new client and tries again.
- **Verification:** downloads are checked against their sha256 output ID. A corrupted object counts as a miss.
- **Uploads:** objects go compiles are written to the local directory first and go continues at once. Uploads run in the background, batched so that a build's many small objects take few requests: a batch is sent once it holds `GOBUILDD_UPLOAD_BATCH_ITEMS` objects or `GOBUILDD_UPLOAD_BATCH_BYTES` bytes, or `GOBUILDD_UPLOAD_BATCH_DELAY` after its first object, and objects of at least `GOBUILDD_UPLOAD_SMALL_MAX` bytes go alone. At most `GOBUILDD_UPLOAD_CONCURRENCY` (4) batches run at a time, each limited to `GOBUILDD_UPLOAD_TIMEOUT` (30s). When more than `GOBUILDD_UPLOAD_BUFFER_BYTES` wait, go's next put waits for room. A failed upload is counted in `upload_fail` and never fails the build.
- **Refused kinds:** a server that does not accept a kind answers `skipped` for that object. The client counts it in `skip` and `rejected`, not in `upload_fail`, never trips the breaker on it, and stops uploading that kind for the rest of the go command.
- **End of the go command:** the client waits up to `GOBUILDD_DRAIN_TIMEOUT` (60s) for pending uploads (`drain=` in the stats line), then drops whatever is left.

## Entry kinds

gobuildd recognizes what each uploaded object is from its first bytes:

| Kind      | What it is |
| --------- | ---------- |
| `index`   | go's package or module index, a parsed summary of a source directory. Its key includes absolute paths and file modification times, so it almost never hits after a fresh checkout or on another machine. |
| `archive` | A compiled package. |
| `testlog` | The input log of a cached test result. |
| `empty`   | A zero-size object, mostly compile output that printed nothing. |
| `other`   | Everything else, such as test output and cgo or cover files. |

`GOBUILDD_SKIP_KINDS` takes a comma-separated list of kinds, `none` or `all`, and means the same on both sides: the client keeps those kinds local, and the server refuses them. The default `index` keeps package indexes off the server, since uploading them costs bandwidth and other machines cannot use them. They still hit locally. On the server, `all` stops cache uploads. Cache reads and executor input uploads still work. An unknown name makes `gobuildd` exit with an error at startup.

Only cache writes are classified. A `GOCACHEPROG` get carries only the action ID. See [docs/adr/0004-entry-kinds-recognized-on-put-index-skipped-by-default.md](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0004-entry-kinds-recognized-on-put-index-skipped-by-default.md) and [docs/research/go-cache-entry-kinds.md](https://github.com/yanang007/gobuildd/blob/master/docs/research/go-cache-entry-kinds.md).

## Skipping the remote by parent command

`GOBUILDD_SKIP_COMMANDS` addresses the other half of the index problem: the gets. A plain `go list` looks up index entries that no other machine can use, but the kind skip cannot stop those lookups because a get carries only the action ID. At session start, prog reads its parent process's command line and matches it against the rules. When a rule matches, the session bypasses the remote backend for both gets and puts; the local disk stays active, so repeated `go list` runs on the same machine still hit locally.

Rules are comma-separated RE2 regexes matched against the parent command as one line: the executable's base name, then its arguments, joined with single spaces. On Windows the base name is lowercased and a trailing `.exe` is stripped, so a rule written for `go` matches `GO.EXE`. A rule starting with `!` is negative: it matches but does not skip. The first matching rule decides, and no match means the remote is used as usual. `none` disables the feature; an invalid regex makes `gobuildd` exit at startup, naming the rule.

The default is `!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`. It skips a plain `go list`, whose entries never hit elsewhere, but not `go list -export` or `go list -compiled`, which compile packages and produce archive entries other machines can use. `go/packages` passes `-export=false` and `-compiled=false` explicitly, so metadata-only loads from gopls and staticcheck stay in the skip path.

Limitations:

- On platforms other than Linux, Windows and macOS the parent process cannot be read, so no command is ever skipped. Set `GOCACHEPROG=` to disable the cache program entirely there.
- A failure to read the parent process (it already exited, or the permission is missing) degrades silently to no skip. With tracing on, the session span records a `parentproc failed` event.
- The default rule does not match `go -C dir list`, because `-C` precedes the subcommand. Add a rule if you need it.
- A regex cannot contain a literal comma (write `\x2c`), nor `{}` quantifiers, and no rule can match an executable whose name starts with `!`.
- The default exclusion covers `-export`, `-export=true` and the same forms of `-compiled`, not the `=1` or `=t` spellings of a Go bool flag.
- An argument containing a space makes the joined line ambiguous.

A match sets `gobuildd.skip_command` on the `gocacheprog` session span to the text of the rule that matched. See [docs/adr/0009-skip-remote-by-parent-command.md](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0009-skip-remote-by-parent-command.md).
