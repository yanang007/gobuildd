# GoBuild.d release artifacts

The [release workflow](workflows/release.yml) runs GoReleaser for tags matching `v*`. The [release configuration](../.goreleaser.yaml) builds `gobuildd` and `gobuildd-server` with `CGO_ENABLED=0` and `-trimpath` for Linux, macOS and Windows on amd64 and arm64.

Each binary has a separate archive named `<binary>_<version>_<os>_<arch>` with a `.zip` extension on Windows or `.tar.gz` elsewhere. GitHub Releases also carries `checksums.txt`, `install.sh` and `install.ps1`. The multi-architecture image at `ghcr.io/yanang007/gobuildd-server` contains only the server.

To check packaging locally, run the following from the repository root in a disposable checkout. The `--clean` flag clears the GoReleaser output directory.

```sh
goreleaser release --snapshot --clean
```
