# Built by goreleaser (dockers_v2): the build context holds the prebuilt
# server binaries under <os>/<arch>/, selected by TARGETPLATFORM.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/gocached-server /usr/local/bin/gocached-server
ENV GOCACHED_ADDR=:8080 \
    GOCACHED_DIR=/cache \
    GOCACHED_SHARE=1
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/gocached-server"]
