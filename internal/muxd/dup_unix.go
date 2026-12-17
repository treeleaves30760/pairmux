//go:build unix && !linux

package muxd

import "syscall"

func dupLogFD(from, to int) error { return syscall.Dup2(from, to) }
