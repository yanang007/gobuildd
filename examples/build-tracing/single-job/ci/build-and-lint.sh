#!/bin/sh
# ci/build-and-lint.sh: go build and staticcheck under one trace.
set -u

# Export to a collector if one is configured, else to a file.
if [ -z "${OTEL_EXPORTER_OTLP_ENDPOINT:-}" ] && [ -z "${GOBUILDD_TRACE_FILE:-}" ]; then
  export GOBUILDD_TRACE_FILE=trace.jsonl
fi
# One key per CI job (the CI sets it), so a retried job finds its span.
export GOBUILDD_TRACE_KEY="${GOBUILDD_TRACE_KEY:-local}"

export TRACEPARENT=$(gobuildd trace begin -n ci -a vcs.ref="${GIT_REF:-local}")

# go build with GOCACHEPROG, toolexec and resource usage preset.
gobuildd trace exec --go -n build -- go build ./...
status=$?

# The preset is in staticcheck's environment, so its `go list -export` is traced too.
if [ "$status" -eq 0 ]; then
  gobuildd trace exec --go -- staticcheck ./...
  status=$?
fi

export TRACEPARENT=$(gobuildd trace end --exit-code "$status" --export)
exit "$status"
