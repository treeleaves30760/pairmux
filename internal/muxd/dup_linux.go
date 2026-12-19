package muxd

import "syscall"

// Linux arm64 provides dup3 but not dup2.
func dupLogFD(from, to int) error { return syscall.Dup3(from, to, 0) }
