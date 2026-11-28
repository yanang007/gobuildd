# Cache dir is private by default; sharing the host GOCACHE is opt-in

`gobuildd prog` and `gobuildd-server` read their cache dir from the same variable, `GOBUILDD_DIR`, and resolve it by the same rules. By default the cache dir is private: `<user cache dir>/gobuildd`, created if missing, with no further checks. `GOBUILDD_SHARE=1` turns on shared mode, where the cache dir is the host GOCACHE. In shared mode the default is resolved in this order:

1. `GOBUILDD_DIR`, if set.
2. `go env GOCACHE`, which also honours `go env -w` settings.
3. If the `go` command is missing or fails, go's own rule: `$GOCACHE`, otherwise `<user cache dir>/go-build`. gobuildd logs that it fell back.

Shared mode also requires the README that go writes into every cache it initializes.

The README check only makes sense when the dir is claimed to be go's own cache, so it lives behind the switch. A private dir gets no check, which means a mistyped or unmounted path is silently created and served. The server has no cache-dir variable of its own.

The go preset of `gobuildd trace exec` (`--go`) is the one way shared mode turns on by itself: it sets `GOBUILDD_SHARE=1` in the environment of the command it runs when neither `GOBUILDD_SHARE` nor `GOBUILDD_DIR` is in the environment, and nothing cache-related with `GOCACHE=off`. Enabling the preset is the opt-in. A fresh GOCACHE passes the README check there, because go writes the README in `initDefaultCache` (cmd/go/internal/cache/default.go) before it starts `GOCACHEPROG`; gobuildd still never writes it.

The Docker image defaults to `GOBUILDD_DIR=/cache` and `GOBUILDD_SHARE=1`, because it exists to serve a mounted host GOCACHE.
