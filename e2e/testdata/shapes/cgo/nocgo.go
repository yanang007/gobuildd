//go:build !cgo

package cgo

// Twice doubles x.
func Twice(x int) int { return 2 * x }
