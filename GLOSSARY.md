# gobuildd

A self-hosted Go build cache for intranet CI: a client that `go` talks to through `GOCACHEPROG`, and a server that shares its host's own Go build cache with those clients.

ADRs describe current gobuildd behaviour. Research notes written before v0.7.0 use the project's former name, gocached; CHANGELOG lists every renamed identifier.

## Language

**Action ID**:
The key `go` computes for one build step. Every cache lookup and store is addressed by an action ID.

**Output ID**:
The content hash of the output a build step produced. It lets anyone holding the content check that it is what the cache claims.

**Object**:
What the cache stores for one action ID: the output content plus its output ID, size, and the time it entered the cache.

**Kind**:
What sort of entry an object is, such as a package index or a compiled package, recognized from the first bytes of its content when it is stored. It decides whether an object is worth sharing with other machines.

**Protocol package**:
A public package under `protocol/` that implements an interface defined by the Go toolchain, not by gobuildd: the GOCACHEPROG protocol, the `-toolexec` arguments, or the GOCACHE disk format and its entry kinds. Protocol packages import nothing else from gobuildd, and their API is unstable.

**Cache backend**:
One place objects can be stored and looked up, such as the local disk or a remote server.

**Chain**:
An ordered list of cache backends consulted in turn. The first is always the local disk, because `go` needs every hit as a file on disk.

**Batch**:
A set of objects carried by one request, in either direction. Every cache backend call and every cache request on the wire carries a batch, even for a single object.

**Upload queue**:
The client's collection of objects stored locally but not yet uploaded. It groups them into batches by count, size and delay, and slows go's puts down when too much is waiting.

**Node tag**:
An operator-chosen name for a client machine or repository, sent with every request so that the server's metrics and logs can tell clients apart.

**Hit**:
The first cache backend in a chain that holds the requested action ID, together with the object it holds.

**Fill**:
Copying a hit back into the cache backends ahead of it in the chain, so the next lookup finds it sooner.

**Host GOCACHE**:
The server machine's own Go build cache, which the server shares with clients instead of keeping a separate store.

**Cache dir**:
The directory that holds the local cache backend, used by both client and server. It is private to gobuildd by default.

**Shared mode**:
Running with the host GOCACHE as the cache dir, so that `go` and gobuildd read and write the same cache. In this mode the dir must already have been initialized by `go`.

**Tool span**:
One run of a tool by `go` through `-toolexec`, such as compiling one package, recorded with its tool name, package, action ID, duration and exit code.

**Trace session**:
The spans of one trace collected on one machine, from the first `gobuildd trace begin` (or `trace exec`) until they are exported. Each session has its own directory.

**Spool**:
The files in a trace session's directory, one per process, holding finished spans until they are exported.

**Executor**:
The service that runs a tool on the client's behalf and returns its result.

**Action**:
One requested tool invocation, including its command, target platform, inputs and expected outputs.

**Dispatch**:
Sending a selected tool invocation to an executor to run.

**Fallback**:
Running the original tool invocation locally after a dispatch attempt fails in a way that permits a local run.

**Input root**:
The root directory under which the executor stages an action's inputs at the relative paths named by the client.

**Scratch CAS**:
The executor's bounded content-addressed store for uploaded input blobs. Actions can reuse a blob by its digest until it is evicted.

**Toolchain**:
A Go installation supplying the tool for an action. The client and executor identify the required compiler by its exact `-V=full` output.
