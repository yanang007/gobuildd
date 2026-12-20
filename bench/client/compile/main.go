// Command compile is a no-op compiler. Its distinct markers verify that the
// wrapper ran it and preserved both output streams.
package main

import "os"

func main() {
	os.Stdout.WriteString("compiler stdout\n")
	os.Stderr.WriteString("compiler stderr\n")
}
