//go:build windows

package muxd

import (
	"errors"
	"syscall"
)

// processQueryLimitedInformation is PROCESS_QUERY_LIMITED_INFORMATION, which
// package syscall does not name.
const processQueryLimitedInformation = 0x1000

// waitTimeout is WAIT_TIMEOUT, WaitForSingleObject's answer for a process
// that has not exited.
const waitTimeout = 258

// serverAlive reports whether process pid is still running: its handle is
// not yet signalled. A process that cannot be opened is gone, unless access
// was denied (it exists; the server runs as the same user, so this does not
// normally happen).
func serverAlive(pid int) bool {
	h, err := syscall.OpenProcess(processQueryLimitedInformation|syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)
	ev, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && ev == waitTimeout
}
