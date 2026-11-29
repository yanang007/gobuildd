package main

import (
	"testing"

	"example.com/big"
)

// Generate default.pgo with go test -pgo=off -run=^$ -bench=. -cpuprofile=default.pgo.
func BenchmarkSum(b *testing.B) {
	for b.Loop() {
		big.Sum(10000)
	}
}
