#!/bin/sh
# This demo uses a private client cache and only connects to the executor.
set -eu
unset GOBUILDD_URL
export GOBUILDD_EXEC_URL=${GOBUILDD_EXEC_URL:-http://127.0.0.1:8080}
export GOBUILDD_DISPATCH_PACKAGES='^example[.]org/offload$'
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_SHARE=0
export GOWORK=off
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
printf 'module example.org/offload\n\ngo 1.24\n' > go.mod
printf 'package offload\nconst Answer = 42\n' > answer.go
export GOFLAGS="$(go env GOFLAGS) -trimpath '-toolexec=gobuildd toolexec'"
export GOBUILDD_DIR="$work/cache"
go build .
