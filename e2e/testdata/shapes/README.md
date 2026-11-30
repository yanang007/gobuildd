# Dispatch fixtures

The compile shapes that remote dispatch must reproduce byte for byte
(#65): an embed, assembly, an internal and an external test package, a
test main, coverage, cgo and PGO (`cmd/app/default.pgo`). The round-1 e2e
tests in `e2e/shapes_test.go` build them, and the round-2 replay reuses
the same fixtures.
