#!/bin/sh
# Use two isolated client caches and the same tiny module.
set -eu
export GOBUILDD_URL=${GOBUILDD_URL:-http://127.0.0.1:8080}
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_SHARE=0
export GOWORK=off
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
printf 'module example.org/cache\n\ngo 1.24\n' > go.mod
printf 'package cache\nconst Answer = 42\n' > answer.go
export GOFLAGS="$(go env GOFLAGS) -trimpath"
echo "first runner"
export GOBUILDD_DIR="$work/first"
go build ./...
echo "second runner"
export GOBUILDD_DIR="$work/second"
go build ./...
