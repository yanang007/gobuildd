#!/bin/sh
# Build eight independent packages. Only serial1 through serial4 share a lock.
set -eu
output="${1:-serial.jsonl}"
if [ -e "$output" ]; then
  echo "Choose a new output file: $output" >&2
  exit 1
fi
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
original=$PWD
cd "$work"
export GOWORK=off
export GOBUILDD_DIR="$work/cache"
export GOBUILDD_TRACE_FILE="$work/trace.jsonl"
export GOBUILDD_SERIAL_PACKAGES='^example[.]org/demo/serial[1-4]$'
printf 'module example.org/demo\n\ngo 1.24\n' > go.mod
for pkg in serial1 serial2 serial3 serial4 free1 free2 free3 free4; do
  mkdir "$pkg"
  # Give each package the same amount of work.
  awk -v pkg="$pkg" 'BEGIN {
    print "package " pkg
    for (i = 1; i <= 2000; i++)
      printf "func F%d(x int) int { return x + %d }\n", i, i
  }' > "$pkg/generated.go"
done
gobuildd trace exec --go -n build -- go build -p 8 ./...
cd "$original"
cp "$work/trace.jsonl" "$output"
echo "Trace saved to $output"
