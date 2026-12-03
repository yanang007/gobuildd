// Command noop-toolexec is the smallest -toolexec program built on
// protocol/toolexec: it runs every tool unchanged through Exec.
//
//	go build -o noop-toolexec ./examples/noop-toolexec
//	go build -toolexec=/path/to/noop-toolexec ./...
package main

import (
	"context"
	"os"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func main() {
	os.Exit(toolexec.Run(context.Background(), os.Args[1:], toolexec.Exec))
}
