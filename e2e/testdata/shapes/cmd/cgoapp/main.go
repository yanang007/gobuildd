// Command cgoapp links the cgo package.
package main

import (
	"fmt"

	"example.com/big/cgo"
)

func main() { fmt.Println(cgo.Twice(21)) }
