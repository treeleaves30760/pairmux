//go:build integration && unix

package conformance

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// alive reports whether pid names a running (not zombie-reaped) process.
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// kill ends pid unconditionally (cleanup of a process a known bug leaked).
func kill(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) }

// startGate is the FIFO a tmux pane's helper blocks on until the journal is
// attached: the same mechanism as internal/cli's newStartGate, reproduced
// because the conformance suite drives mux.Mux without the CLI.
type startGate struct{ path string }

func newStartGate(dir string) (*startGate, error) {
	path := filepath.Join(dir, ".start-gate")
	_ = os.Remove(path)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return nil, fmt.Errorf("start gate: %w", err)
	}
	return &startGate{path: path}, nil
}

func (g *startGate) release() error {
	defer os.Remove(g.path)
	deadline := time.Now().Add(5 * time.Second)
	for {
		f, err := os.OpenFile(g.path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			_, werr := f.WriteString("go\n")
			cerr := f.Close()
			if werr != nil {
				return werr
			}
			return cerr
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("start gate: the pane never reached it: %w", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// settleSpawnedServers waits until at most one built-in server process runs
// for e (see known bug late-server-revival).
func settleSpawnedServers(t *testing.T, e *endpoint) {
	t.Helper()
	if !e.builtin() {
		return
	}
	waitFor(t, waitLong, "extra built-in servers to yield", func() (bool, string) {
		out, _ := exec.Command("pgrep", "-f", "__muxd --socket "+e.socket+"$").Output()
		n := len(strings.Fields(string(out)))
		return n <= 1, fmt.Sprint(n, " server processes")
	})
}
