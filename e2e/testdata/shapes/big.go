// Package big is a package with every input kind compile reads: an embedded
// file, assembly (symabis and go_asm.h) and, through cmd/app, a PGO profile.
package big

import _ "embed"

//go:embed data.txt
var Data string

// Add adds a and b, in assembly where there is an implementation.
func Add(a, b int) int { return add(a, b) }

// Offset is used by the assembly through go_asm.h.
type Offset struct {
	A, B int
}
