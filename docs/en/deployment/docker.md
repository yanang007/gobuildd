English | [简体中文](../../zh-CN/deployment/docker.md)

# Run a cache server with Docker

Mount the host Go cache so compiled packages survive container replacement.

```mermaid
flowchart LR
    A["127.0.0.1:8080"] --> B["gobuildd-server"]
    B --> D["/cache"]
    D --> G[(Host GOCACHE)]
    H["go build"] --> G
```

The container and ordinary Go builds on the host read and write the same directory.

## Start the container

On a Linux or macOS host with Docker and Go, run as the cache owner. Initialize GOCACHE before mounting it at the image default of `/cache`.

```sh
unset GOCACHEPROG
go build std
docker run -d --name gobuildd --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -v "$(go env GOCACHE)":/cache \
  -p 127.0.0.1:8080:8080 \
  ghcr.io/yanang007/gobuildd-server:0.15.3
```

> [!NOTE]
> Before sharing across hosts, pass a secret with `-e GOBUILDD_TOKEN` and restrict access through a TLS proxy on the host. For a private cache, mount a writable directory and set `-e GOBUILDD_SHARE=0`.

## Verify and stop

```console
$ curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
ok
```

Next, [verify cache reuse](../guides/connect-cache.md). For startup failures check `docker logs gobuildd`. The image defaults to UID 65532. Without `--user` it may lack write access to the mount.

Run `docker rm -f gobuildd` to remove the example container and free the port. The host cache remains. For monitoring see the [Compose example](../examples/docker-compose.md).

## Toolchains in a container

The image has no Go. Give it toolchains in one of two ways, and set `GOBUILDD_EXEC_GOROOTS` to their GOROOTs. The remote executor needs only each toolchain's `pkg/tool` directory.

A multi-stage image that copies from the official `golang` images:

```dockerfile
FROM golang:1.25.12 AS go1.25.12
FROM golang:1.26.0 AS go1.26.0

FROM ghcr.io/yanang007/gobuildd-server:0.15.3
COPY --from=go1.25.12 /usr/local/go/pkg/tool /opt/go/1.25.12/pkg/tool
COPY --from=go1.26.0 /usr/local/go/pkg/tool /opt/go/1.26.0/pkg/tool
ENV GOBUILDD_EXEC=1 \
    GOBUILDD_EXEC_GOROOTS=/opt/go/*
```

Or a persistent volume of toolchain directories, filled once from the same images:

```sh
mkdir -p "$HOME/.gobuildd/executor"
docker volume create go-toolchains
for v in 1.25.12 1.26.0; do
  docker run --rm -v go-toolchains:/opt/go golang:$v \
    sh -c "mkdir -p /opt/go/$v/pkg && cp -r /usr/local/go/pkg/tool /opt/go/$v/pkg/"
done
docker run -d --name gobuildd-exec --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -v "$(go env GOCACHE)":/cache \
  -v go-toolchains:/opt/go:ro \
  -v "$HOME/.gobuildd/executor":/exec \
  -e GOBUILDD_EXEC=1 -e GOBUILDD_EXEC_GOROOTS='/opt/go/*' -e GOBUILDD_EXEC_DIR=/exec \
  -e GOBUILDD_TOKEN \
  -p 127.0.0.1:8080:8080 \
  ghcr.io/yanang007/gobuildd-server:0.15.3
```

In the image the default `GOBUILDD_EXEC_DIR` would be `/gobuildd-exec`, which the server cannot write, so mount a directory the `--user` owns and point `GOBUILDD_EXEC_DIR` at it. The multi-stage image needs the same `-v` and `-e GOBUILDD_EXEC_DIR` when it runs.
