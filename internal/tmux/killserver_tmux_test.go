//go:build darwin || linux

package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestKillServerRacingStart runs KillServer against a concurrent
// EnsureSession on the same socket with a real tmux: whichever wins, a server
// that is running afterwards must still be reachable (its socket was not
// removed from under it), and the final KillServer leaves no server process
// and no socket file. Skipped without tmux (the CI unit jobs have none).
func TestKillServerRacingStart(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	dir := shortDir(t)
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("HOME", dir) // no user tmux configuration
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("TMUX", "")
	socket := fmt.Sprintf("pmxrace%d", os.Getpid())
	path := filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), socket)
	c := New(socket)
	defer func() { _ = c.KillServer() }()
	for round := 0; round < 8; round++ {
		if err := c.EnsureSession(); err != nil {
			t.Fatalf("round %d: EnsureSession: %v", round, err)
		}
		// EnsureSession keeps starting a server while KillServer runs, so one
		// starts in every phase of it, including between the kill and the
		// socket's removal.
		var wg sync.WaitGroup
		var killed atomic.Bool
		wg.Add(2)
		go func() { defer wg.Done(); _ = c.KillServer(); killed.Store(true) }()
		go func() {
			defer wg.Done()
			for !killed.Load() {
				_ = c.EnsureSession()
			}
		}()
		wg.Wait()
		// Let a killed server finish exiting, then: any server process still
		// running on the socket must be reachable through it.
		var servers []string
		for i := 0; i < 50; i++ {
			if servers = serverProcs(socket); len(servers) <= 1 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if len(servers) > 0 && !c.HasSession() {
			t.Fatalf("round %d: tmux server %v runs but does not answer on its socket", round, servers)
		}
		if c.HasSession() {
			if _, err := os.Lstat(path); err != nil {
				t.Fatalf("round %d: a server answers but its socket is gone: %v", round, err)
			}
		}
	}
	if c.HasSession() {
		if err := c.KillServer(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(path); err == nil {
		t.Errorf("socket %s left after the final KillServer", path)
	}
	time.Sleep(100 * time.Millisecond)
	if pids := serverProcs(socket); len(pids) > 0 {
		for _, p := range pids {
			_ = exec.Command("kill", p).Run()
		}
		t.Errorf("tmux server process(es) %v left running on %s", pids, socket)
	}
}

// serverProcs lists the tmux processes started with -L socket: the
// servers, since every client of this test has exited.
func serverProcs(socket string) []string {
	out, _ := exec.Command("pgrep", "-f", "tmux [-]L "+socket+" ").Output()
	return strings.Fields(string(out))
}

// TestRemoveDeadSocketSparesNewServer: after kill-server, another client
// starts a new server on the same socket before the removal runs; the new
// server's socket must stay. Real tmux; skipped without it.
func TestRemoveDeadSocketSparesNewServer(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	dir := shortDir(t)
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("TMUX", "")
	socket := fmt.Sprintf("pmxspare%d", os.Getpid())
	c := New(socket)
	defer func() { _ = c.KillServer() }()
	if err := c.EnsureSession(); err != nil {
		t.Fatal(err)
	}
	out, err := c.run("list-panes", "-a", "-F", serverPanesFormat)
	if err != nil {
		t.Fatal(err)
	}
	oldPID, _, path := parseServerPanes(out)
	if oldPID <= 0 || path == "" {
		t.Fatalf("list-panes answered %q", out)
	}
	if _, err := c.run("kill-server"); err != nil {
		t.Fatal(err)
	}
	for i := 0; processAlive(oldPID) && i < 200; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if err := c.EnsureSession(); err != nil {
		t.Fatal(err)
	}
	if removeDeadSocket(path, oldPID, time.Second, 10*time.Millisecond) {
		t.Fatal("removed the socket of the server started after the kill")
	}
	if !c.HasSession() {
		t.Fatal("the new server no longer answers")
	}
	if err := c.KillServer(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Errorf("socket %s left after KillServer", path)
	}
}
