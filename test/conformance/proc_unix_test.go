//go:build integration && unix

package conformance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// alive reports whether p is running (and not yet reaped). Unix hands out
// pids in sequence, so one is not reused within a test run; p.since is not
// needed.
func alive(p proc) bool {
	err := syscall.Kill(p.pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// kill ends p unconditionally (cleanup of a process a bug leaked).
func kill(p proc) { _ = syscall.Kill(p.pid, syscall.SIGKILL) }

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
