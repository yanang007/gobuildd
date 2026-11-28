# Built by goreleaser (dockers_v2): the build context holds the prebuilt
# server binaries under <os>/<arch>/, selected by TARGETPLATFORM.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/gobuildd-server /usr/local/bin/gobuildd-server
ENV GOBUILDD_ADDR=:8080 \
    GOBUILDD_DIR=/cache \
    GOBUILDD_SHARE=1
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/gobuildd-server"]
