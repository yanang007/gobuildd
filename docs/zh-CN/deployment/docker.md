[English](../../en/deployment/docker.md) | 简体中文

# 使用 Docker 部署缓存服务

把主机上的 Go 缓存挂载到容器中，重新创建容器后仍能复用已有产物。

```mermaid
flowchart LR
    A["127.0.0.1:8080"] --> B["gobuildd-server"]
    B --> D["/cache"]
    D --> G[(主机 GOCACHE)]
    H["go build"] --> G
```

容器和主机上的普通 Go 构建读写同一目录。

## 启动容器

在安装了 Docker 和 Go 的 Linux 或 macOS 主机上，以缓存所有者身份运行。先初始化 GOCACHE，再挂载到镜像默认的 `/cache`。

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
> 跨机器共享前，通过 `-e GOBUILDD_TOKEN` 传入已导出的令牌，用同机 TLS 代理提供受限访问。只需独立私有缓存时挂载可写目录并指定 `-e GOBUILDD_SHARE=0`。

## 检查并停止

```console
$ curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
ok
```

接下来[验证缓存复用](../guides/connect-cache.md)。启动失败时查看 `docker logs gobuildd`。镜像默认用户 UID 为 65532，未指定 `--user` 时可能无法写入目录。

运行 `docker rm -f gobuildd` 移除示例容器并释放端口。主机缓存会保留。带监控的完整环境见[Compose 示例](../examples/docker-compose.md)。

## 容器中的工具链

镜像中没有 Go。用下面两种方式之一为它提供工具链，并把 `GOBUILDD_EXEC_GOROOTS` 设为它们的 GOROOT。远程执行器只需要每个工具链的 `pkg/tool` 目录。

多阶段镜像，从官方 `golang` 镜像复制：

```dockerfile
FROM golang:1.25.12 AS go1.25.12
FROM golang:1.26.0 AS go1.26.0

FROM ghcr.io/yanang007/gobuildd-server:0.15.3
COPY --from=go1.25.12 /usr/local/go/pkg/tool /opt/go/1.25.12/pkg/tool
COPY --from=go1.26.0 /usr/local/go/pkg/tool /opt/go/1.26.0/pkg/tool
ENV GOBUILDD_EXEC=1 \
    GOBUILDD_EXEC_GOROOTS=/opt/go/*
```

或者一个持久卷存放各个工具链目录，从同样的镜像填充一次：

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

在镜像中，`GOBUILDD_EXEC_DIR` 的默认值会是 `/gobuildd-exec`，服务端无法写入，因此要挂载一个属于 `--user` 的目录，并把 `GOBUILDD_EXEC_DIR` 指向它。运行多阶段镜像时也需要同样的 `-v` 和 `-e GOBUILDD_EXEC_DIR`。
