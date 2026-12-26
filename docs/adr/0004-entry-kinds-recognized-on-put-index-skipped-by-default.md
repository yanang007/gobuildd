# Entry kinds are recognized from put bodies; index entries are skipped by default

Some cache entries never hit on another CI machine. Go's package index is keyed on absolute paths and file mtimes, so every fresh checkout gives it new keys, and in one vendored CI build 2,650 of 2,659 uploads were index entries that no later build could use. See `docs/research/go-cache-entry-kinds.md`.

gobuildd recognizes the **kind** of an entry from the leading bytes of its put body: `index` (`go index v2\n`), `archive` (`!<arch>\n`), `testlog` (`# test log\n`), `empty` (size 0) and `other`. Matching is exact; a future index format is `other` until gobuildd learns it. The GOCACHEPROG protocol gives a get only the opaque action ID, so gets are not classified; how kinds apply to gets is left to a later decision.

`GOBUILDD_SKIP_KINDS` lists the kinds to skip, read by both binaries with the same meaning: the client does not upload them, the server does not accept them. The default on both is `index`; `none` skips nothing; `all` skips every kind including `other`, which makes a client read-only against the remote and lets an operator stop all writes to the server cache. An unknown name fails startup.

The client stores every entry locally first, because go needs a disk path, and then declares the kind in the reference commit and any multipart upload. The server rejects a declared skipped kind without reading the body. Otherwise it checks the first bytes of the stored output or uploaded body and answers a skipped kind with a per-object `skipped` result (ADR 0005). The client counts that as skipped and rejected, not as an upload failure, does not trip its breaker on it, and stops uploading that kind for the rest of the session. The server's word is final, so a client with no or different skip config still converges on the server's policy.

Skipping `archive` on either side also disables publication of finalized archives by the executor (ADR 0010). The executor still handles inputs and raw outputs in scratch storage.

We rejected keying the decision on action IDs, because they are opaque hashes, and rewriting index keys or paths on the server, because the server never sees the inputs and index payloads embed absolute paths. We also kept `empty` out of the default: empty bodies are mostly compile stdout, which go reads after every archive hit, and skipping them would turn remote hits into rebuilds. Test output is also left to upload; whether it can hit depends on which files the test reads, not on its kind.
