//go:build darwin || linux

package muxd

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// TestShutdownOutlivesTheSIGKILL: a pane's program dies of the hang-up, but a
// member of its process group ignores SIGHUP; only the SIGKILL that follows
// killGrace ends it. The server sends that SIGKILL, so Serve must not return
// before it has — for a pane killed by the shutdown itself, and for one whose
// kill-window was still escalating when the shutdown came.
func TestShutdownOutlivesTheSIGKILL(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	socket := fmt.Sprintf("k%d-%d", os.Getpid(), atomic.AddInt32(&testSeq, 1))
	done := make(chan error, 1)
	go func() { done <- Serve(socket) }()
	c := New(socket)
	waitFor(t, "server", c.HasSession)

	dir := t.TempDir()
	start := func(name string) (string, int) {
		t.Helper()
		pidFile := filepath.Join(dir, name+".pid")
		script := `(trap '' HUP; while :; do sleep 0.05; done) & echo $! >'` + pidFile + `'; wait`
		id, err := c.NewWindow(mux.NewWindowReq{Name: name, Argv: []string{"/bin/sh", "-c", script}})
		if err != nil {
			t.Fatal(err)
		}
		var pid int
		waitFor(t, name+" child pid", func() bool {
			b, err := os.ReadFile(pidFile)
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			return err == nil && pid > 0
		})
		return id, pid
	}
	_, byShutdown := start("a")
	killed, byKillWindow := start("b")
	defer syscall.Kill(byShutdown, syscall.SIGKILL)
	defer syscall.Kill(byKillWindow, syscall.SIGKILL)

	if err := c.KillWindowOf(killed); err != nil {
		t.Fatal(err)
	}
	if err := c.KillServer(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server did not stop")
	}
	// SIGKILL has been sent once Serve returns; the orphan is reaped by init
	// moments later.
	for name, pid := range map[string]int{"shutdown": byShutdown, "kill-window": byKillWindow} {
		deadline := time.Now().Add(500 * time.Millisecond)
		for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if syscall.Kill(pid, 0) == nil {
			t.Errorf("SIGHUP-ignoring child of the pane killed by %s (pid %d) outlived the server", name, pid)
		}
	}
}
