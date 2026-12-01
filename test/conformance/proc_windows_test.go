//go:build integration && windows

package conformance

import (
	"errors"
	"syscall"
)

const (
	stillActive = 259

	processTerminate               = 0x0001
	processQueryLimitedInformation = 0x1000
)

// openProc opens p's process with access, or returns false when its pid no
// longer names p: the process has exited, or Windows has reused the pid for a
// process created after p recorded it. A handle pins the process it names, so
// what is done through it cannot reach a process that reused the pid later.
func openProc(p proc, access uint32) (syscall.Handle, bool) {
	h, err := syscall.OpenProcess(access|processQueryLimitedInformation, false, uint32(p.pid))
	if err != nil {
		return 0, false
	}
	var code uint32
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetExitCodeProcess(h, &code) != nil || code != stillActive ||
		syscall.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil ||
		created.Nanoseconds() > p.since.UnixNano() {
		syscall.CloseHandle(h)
		return 0, false
	}
	return h, true
}

// alive reports whether p is still running.
func alive(p proc) bool {
	h, ok := openProc(p, 0)
	if ok {
		syscall.CloseHandle(h)
	}
	return ok
}

// kill ends p unconditionally (cleanup of a process a bug leaked), and never
// another process that has since been given its pid.
func kill(p proc) {
	if h, ok := openProc(p, processTerminate); ok {
		_ = syscall.TerminateProcess(h, 1)
		syscall.CloseHandle(h)
	}
}

// startGate exists for tmux only, which never runs on Windows.
type startGate struct{ path string }

func newStartGate(string) (*startGate, error) {
	return nil, errors.New("start gate: not available on Windows")
}

func (g *startGate) release() error { return nil }
