//go:build darwin || linux

package tmux

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/flock"
)

// shortDir is a directory short enough for a unix socket path.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "pmxsock-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// staleSocket leaves a socket file nothing listens on, as tmux's kill-server
// does.
func staleSocket(t *testing.T, path string) {
	t.Helper()
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	if _, err := os.Lstat(path); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func TestRemoveDeadSocketStale(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	staleSocket(t, sock)
	if !removeDeadSocket(sock, 0, time.Second, time.Millisecond) || exists(sock) {
		t.Fatal("stale socket not removed")
	}
	if exists(sock + ".lock") {
		t.Error("lock file left behind")
	}
	// Already gone: nothing to do, no error.
	if removeDeadSocket(sock, 0, 50*time.Millisecond, time.Millisecond) {
		t.Error("reported removing a socket that was not there")
	}
}

// A server listening on the path (one a concurrent start brought up) keeps
// its socket.
func TestRemoveDeadSocketLive(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if removeDeadSocket(sock, 0, 100*time.Millisecond, time.Millisecond) || !exists(sock) {
		t.Fatal("removed a live server's socket")
	}
}

// While a tmux client holds the start lock (it is bringing a server up on
// the path) the socket is left alone; once released, the stale file goes.
func TestRemoveDeadSocketWaitsForStartLock(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	staleSocket(t, sock)
	lf, err := os.OpenFile(sock+".lock", os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := flock.TryLock(lf, true); err != nil {
		t.Fatal(err)
	}
	if removeDeadSocket(sock, 0, 100*time.Millisecond, 5*time.Millisecond) || !exists(sock) {
		t.Fatal("removed the socket while the start lock was held")
	}
	time.AfterFunc(100*time.Millisecond, func() { _ = flock.Unlock(lf); lf.Close() })
	if !removeDeadSocket(sock, 0, 2*time.Second, 5*time.Millisecond) || exists(sock) {
		t.Fatal("stale socket not removed after the start lock was released")
	}
}

// The killed server's process still running: wait for it, give up at the
// bound and leave the file.
func TestRemoveDeadSocketWaitsForServer(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	staleSocket(t, sock)
	cmd := exec.Command("/bin/sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reaped := make(chan struct{})
	go func() { _ = cmd.Wait(); close(reaped) }()
	defer cmd.Process.Kill()
	if removeDeadSocket(sock, cmd.Process.Pid, 100*time.Millisecond, 5*time.Millisecond) || !exists(sock) {
		t.Fatal("removed the socket while the server process was alive")
	}
	time.AfterFunc(100*time.Millisecond, func() { _ = cmd.Process.Kill() })
	if !removeDeadSocket(sock, cmd.Process.Pid, 3*time.Second, 5*time.Millisecond) || exists(sock) {
		t.Fatal("socket not removed after the server exited")
	}
	<-reaped
}

// A path that is not a socket is never removed.
func TestRemoveDeadSocketNotASocket(t *testing.T) {
	p := filepath.Join(shortDir(t), "s")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if removeDeadSocket(p, 0, 50*time.Millisecond, time.Millisecond) || !exists(p) {
		t.Fatal("removed a regular file")
	}
}
