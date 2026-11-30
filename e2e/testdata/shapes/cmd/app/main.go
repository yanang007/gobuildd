// Command app links big; its default.pgo turns on PGO for every package of
// the build.
package main

import (
	"fmt"

	"example.com/big"
)

func main() {
	fmt.Println(big.Add(1, 2), big.Data)
}
