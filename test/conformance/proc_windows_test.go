//go:build integration && windows

package conformance

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

const stillActive = 259

// alive reports whether pid names a running process.
func alive(pid int) bool {
	h, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// kill ends pid unconditionally (cleanup of a process a known bug leaked).
func kill(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// startGate exists for tmux only, which never runs on Windows.
type startGate struct{ path string }

func newStartGate(string) (*startGate, error) {
	return nil, errors.New("start gate: not available on Windows")
}

func (g *startGate) release() error { return nil }

// settleSpawnedServers gives servers spawned by losing EnsureSession calls
// time to yield (see known bug late-server-revival).
func settleSpawnedServers(t *testing.T, e *endpoint) {
	if e.builtin() {
		time.Sleep(3 * time.Second)
	}
}
