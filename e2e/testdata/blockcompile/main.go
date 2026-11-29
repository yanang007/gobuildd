// Test compiler used to hold an admitted action until a process is terminated.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-V=full" {
		binary, err := os.Executable()
		if err != nil {
			panic(err)
		}
		version, err := os.ReadFile(filepath.Join(filepath.Dir(binary), "version"))
		if err != nil {
			panic(err)
		}
		fmt.Print(string(version))
		return
	}
	if err := os.WriteFile("out/started", []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
		panic(err)
	}
	time.Sleep(45 * time.Second)
	os.Exit(2)
}
