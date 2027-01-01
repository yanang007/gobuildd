#!/bin/sh
# Run from any directory with go and gobuildd on PATH.
set -eu
export GOBUILDD_URL=${GOBUILDD_URL:-http://127.0.0.1:8080}
export GOBUILDD_TOKEN=${GOBUILDD_TOKEN:-local-demo}
export GOBUILDD_NODE_TAG=${GOBUILDD_NODE_TAG:-demo}
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_SHARE=0
export GOWORK=off
export GOBUILDD_DISPATCH_PACKAGES='^example[.]org/demo$'
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
printf 'module example.org/demo\n\ngo 1.24\n' > go.mod
# Repeat over several scrapes so Grafana has rates, even on an empty server.
for n in 1 2 3 4; do
  printf 'package demo\nconst Build = "%s-%s"\n' "$(basename "$work")" "$n" > demo.go
  for runner in builder consumer; do
    echo "Round $n · $runner"
    export GOBUILDD_DIR="$work/$runner"
    go build -trimpath -toolexec="gobuildd toolexec" .
  done
  if [ "$n" != 4 ]; then sleep 12; fi
done
