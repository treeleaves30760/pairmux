package muxd

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/flock"
	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// endpointFiles lists the runtime files of socket that exist.
func endpointFiles(t *testing.T, socket string) []string {
	t.Helper()
	d, err := rundir.Verify()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(d)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), socket+".") {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestKillServerReturnsOnceGone: when KillServer returns, the server has
// stopped and its socket, lock, log and start lock are already removed — no
// polling afterwards.
func TestKillServerReturnsOnceGone(t *testing.T) {
	c := startServer(t)
	if err := c.KillServer(); err != nil {
		t.Fatal(err)
	}
	if files := endpointFiles(t, c.Socket); len(files) != 0 {
		t.Fatalf("runtime files right after KillServer: %v", files)
	}
	if c.HasSession() {
		t.Fatal("a server still answers after KillServer")
	}
	if err := c.KillServer(); !errors.Is(err, ErrNoServer) {
		t.Fatalf("second KillServer = %v, want ErrNoServer", err)
	}
}

// TestKillServerRemovesStaleFiles: a server that died without cleaning up
// left its socket, lock and log; KillServer still reports no server, and
// removes them.
func TestKillServerRemovesStaleFiles(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	d, err := rundir.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(d, "st.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close() // a socket file nobody listens on
	for _, ext := range []string{".lock", ".log"} {
		if err := os.WriteFile(filepath.Join(d, "st"+ext), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := New("st").KillServer(); !errors.Is(err, ErrNoServer) {
		t.Fatalf("KillServer = %v, want ErrNoServer", err)
	}
	if files := endpointFiles(t, "st"); len(files) != 0 {
		t.Fatalf("stale files left: %v", files)
	}
}

// TestWaitGoneWaitsForTheLock: while something holds the endpoint lock (a
// server still draining), waitGone waits; it returns once the lock is
// released, and fails at its deadline if it never is — leaving the files.
func TestWaitGoneWaitsForTheLock(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	d, err := rundir.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(d, "wg.lock")
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := flock.TryLock(f, true); err != nil {
		t.Fatal(err)
	}
	if err := waitGone("wg", 0, 100*time.Millisecond, 5*time.Millisecond); err == nil {
		t.Fatal("waitGone succeeded while the endpoint lock was held")
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("lock file removed while held: %v", err)
	}
	released := make(chan time.Time, 1)
	go func() {
		time.Sleep(150 * time.Millisecond)
		released <- time.Now()
		_ = flock.Unlock(f)
		f.Close()
	}()
	if err := waitGone("wg", 0, 5*time.Second, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if at := <-released; time.Now().Before(at) {
		t.Fatal("waitGone returned before the lock was released")
	}
	if files := endpointFiles(t, "wg"); len(files) != 0 {
		t.Fatalf("files left: %v", files)
	}
}
