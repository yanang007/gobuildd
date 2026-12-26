# gobuildd

A self-hosted Go build cache for intranet CI: a client that `go` talks to through `GOCACHEPROG`, and a server that shares its host's own Go build cache with those clients.

ADRs describe current gobuildd behaviour. Research notes written before v0.7.0 use the project's former name, gocached; CHANGELOG lists every renamed identifier.

## Language

**Action ID**:
The 32-byte key `go` computes for a build step. An action entry maps this key to one output ID.

**Output ID**:
The SHA-256 hash of the output bytes. Content can exist before any action refers to it, and several actions can share it. Action IDs and output IDs have separate namespaces.

**Object**:
Output content and its metadata. The timestamp comes from the action entry for an action lookup or the output file for a direct disk lookup.

**Kind**:
What sort of entry an object is, such as a package index or a compiled package, recognized from the first bytes of its content when it is stored. It decides whether an object is worth sharing with other machines.

**Protocol package**:
A public package under `protocol/` that implements an interface defined by the Go toolchain, not by gobuildd: the GOCACHEPROG protocol, the `-toolexec` arguments, or the GOCACHE disk format and its entry kinds. It may also hold the generic runtime every user of that interface needs, such as the interceptor chain in `protocol/toolexec`. Protocol packages import nothing else from gobuildd, and their API is unstable.

**Cache backend**:
One place objects can be stored and looked up, such as the local disk or a remote server. `cache.Backend` has two batch methods, `Get` and `Put`. A `cache.Digest` pairs an output ID with the exact byte count.

**Reference commit**:
Binding an action ID to content the cache already holds by output ID, without sending the body again.

**Chain**:
An ordered list of cache backends consulted in turn (`cache/chain`). The first cache backend is always the local disk, because `go` needs every hit as a file on disk. Not the interceptor chain.

**Invocation**:
One tool run as `go` passed it to a `-toolexec` program: the parsed event, environment, directory and stdio. Interceptors can read it but not change it.

**Interceptor**:
One step of the interceptor chain. It runs code around the next step, or returns its own result without running it. It never rewrites or drops the tool's output.

**Interceptor chain**:
The interceptors one invocation runs through, around the pass-through `Exec`, composed with `toolexec.Chain`. Not the cache chain.

**Batch**:
An ordered group of items in one cache backend call or HTTP cache request. A single item is a batch of one.

**Upload queue**:
The client's collection of objects stored locally but not yet uploaded. It groups them into batches by count, size and delay, and slows go's puts down when too much is waiting.

**Node tag**:
An operator-chosen name for a client machine or repository, sent with every request so that the server's metrics and logs can tell clients apart.

**Hit**:
The first cache backend in a chain that holds the requested object, together with that object. An action whose output is gone is a miss.

**Fill**:
Copying a hit back into the cache backends ahead of it in the chain, so the next lookup finds it sooner.

**Host GOCACHE**:
The server machine's own Go build cache, which the server uses in shared mode.

**Cache dir**:
The directory that holds the local cache backend, used by both client and server. It is private to gobuildd by default.

**Shared mode**:
Running with the host GOCACHE as the cache dir, so that `go` and gobuildd read and write the same cache. In this mode the dir must already have been initialized by `go`.

**Tool span**:
One run of a tool by `go` through `-toolexec`, such as compiling one package, recorded with its tool name, package, action ID, duration and, when the tool exited by itself, its exit code.

**Trace session**:
The spans of one trace collected on one machine, from the first `gobuildd trace begin` (or `trace exec`) until they are exported. Each session has its own directory.

**Spool**:
The files in a trace session's directory, one per process, holding finished spans until they are exported.

**Executor**:
A component that executes a toolexec invocation. On the client these are the interceptors under `executor/` (`executor/tracing`, `executor/rusage`, and `executor/sigforward` for `gobuildd trace exec`) around the pass-through `Exec`; the remote executor, built into `gobuildd-server`, executes a dispatched invocation on behalf of a client machine and in v1 runs only `compile`.

**Action**:
One tool run sent to the remote executor: the command arguments, an allowlisted environment, the platform (tool, `-V=full`, target), the input files by digest under the input root, and the expected outputs. Not to be confused with the build step an action ID names.

**Dispatch**:
Sending a compile to the remote executor instead of running it on the client machine. Selected per package by `GOBUILDD_DISPATCH_PACKAGES`.

**Fallback**:
Compiling locally after a dispatch failed. The remote executor decides whether a failure allows it; a compile error does not.

**Input root**:
The directory the remote executor runs one action in. Every path in a dispatched action is relative to it, with `/` separators; only `-trimpath` prefixes name it, through the `${INPUT_ROOT}` placeholder.

**Content-addressed store (CAS)**:
The remote executor's interface for checking, reading and storing blobs by SHA-256 digest (`executor/cas`). A hint describes how the blob is used, so a router can choose a store.

**Scratch CAS**:
The executor's private store for uploaded inputs and raw outputs, with a soft byte limit and least-recently-used eviction. A standalone executor can use it for all blobs. In `gobuildd-server` the executor also reads inputs from the server cache and publishes eligible finalized archives there by output ID.

**Toolchain**:
An installed Go distribution on the remote executor's host, identified by the exact `-V=full` output of its `compile`. A dispatched action runs only on a toolchain whose `-V=full` equals the client's.
