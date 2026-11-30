//go:build !amd64 && !arm64

package big

func add(a, b int) int { return a + b }
