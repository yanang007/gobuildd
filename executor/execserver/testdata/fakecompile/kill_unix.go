//go:build unix

package main

import "syscall"

func killSelf() { syscall.Kill(syscall.Getpid(), syscall.SIGKILL) }
