ARG GO_VERSION=1.25.12
FROM golang:${GO_VERSION} AS tools
RUN mkdir -p /data/cache /data/exec

FROM ghcr.io/yanang007/gobuildd-server:0.15.3
COPY --from=tools /usr/local/go/pkg/tool /usr/local/go/pkg/tool
COPY --from=tools --chown=65532:65532 /data/ /data/
ENV GOBUILDD_SHARE=0 GOBUILDD_DIR=/data/cache GOBUILDD_EXEC_DIR=/data/exec \
    GOBUILDD_EXEC=1 GOBUILDD_EXEC_GOROOTS=/usr/local/go GOBUILDD_EXEC_DEFAULT_GOROOTS=0
