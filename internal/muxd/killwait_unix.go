//go:build unix

package muxd

import (
	"errors"
	"syscall"
)

// serverAlive reports whether process pid exists. The server runs as the same
// user, so EPERM (exists, not ours to signal) does not normally happen; it
// still counts as alive.
func serverAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
