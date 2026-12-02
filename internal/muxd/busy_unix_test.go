//go:build darwin || linux

package muxd

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/flock"
	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// endpointSocketPath is socket's path in a runtime directory made for it.
func endpointSocketPath(t *testing.T, socket string) string {
	t.Helper()
	if _, err := rundir.Ensure(); err != nil {
		t.Fatal(err)
	}
	path, err := rundir.SocketPath(socket)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// busyEndpoint listens on socket's path without accepting and fills the
// listener's accept backlog, the way a live server's backlog fills when its
// accept loop falls behind. The backlog is the system's somaxconn, which
// Go's net.Listen uses: 128 by default on macOS, where a dial past it is
// refused (ECONNREFUSED); 4096 on current Linux, where a non-blocking
// connect past it fails with EAGAIN. Each queued connection costs this
// process one descriptor, so the test skips — rather than mistaking that
// error for a full backlog — if it runs out of descriptors or the backlog
// does not fill.
func busyEndpoint(t *testing.T, socket string) net.Listener {
	t.Helper()
	path := endpointSocketPath(t, socket)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	for i := 0; ; i++ {
		if i == 1<<16 {
			t.Skip("the accept backlog did not fill")
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			t.Cleanup(func() { conn.Close() })
			continue
		}
		if !refused(err) {
			t.Skipf("could not fill the accept backlog after %d connections: %v", i, err)
		}
		return ln
	}
}

// holdEndpointLock locks socket's endpoint lock as its live server would.
func holdEndpointLock(t *testing.T, socket string) {
	t.Helper()
	path, err := rundir.SocketPath(socket)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(strings.TrimSuffix(path, ".sock")+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := flock.TryLock(f, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
}

// serveLater starts accepting on ln after d, answering pings: the server
// catching up with its backlog. Connections that send nothing (the ones that
// filled the backlog) are dropped.
func serveLater(ln net.Listener, d time.Duration) {
	go func() {
		time.Sleep(d)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(time.Second))
				var req request
				if readMsg(conn, &req) == nil {
					_ = writeMsg(conn, response{OK: true, Proto: protoVersion, Pid: os.Getpid()})
				}
			}()
		}
	}()
}

// A live server whose accept backlog is momentarily full refuses connections
// (ECONNREFUSED on macOS, EAGAIN on Linux). That is not "no server running",
// which would report every one of its terminals dead: while the endpoint's
// lock is held, the client retries for a moment.
func TestBusyServerIsNotAbsent(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	socket := fmt.Sprintf("busy%d-%d", os.Getpid(), atomic.AddInt32(&testSeq, 1))
	ln := busyEndpoint(t, socket)
	holdEndpointLock(t, socket)
	serveLater(ln, 300*time.Millisecond)
	if _, err := New(socket).call(request{Op: "ping"}); err != nil {
		t.Fatalf("ping of a busy server = %v", err)
	}
}

// A socket file with nobody holding the endpoint's lock is one left by a
// server that died: no listener, so the dial is refused (ECONNREFUSED on
// macOS and Linux alike), and that means no server, at once.
//
// A live listener with a full backlog and no lock held — what busyEndpoint
// builds — does not occur with a real server: Serve takes the lock before it
// listens, and closing its listener (which unlinks the socket) comes before
// it releases the lock, while a server that crashes loses its listener and
// its lock together. So the stale socket is built here the way a dead server
// leaves it, not as a busy one without a lock.
func TestRefusedWithoutLockIsAbsent(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	socket := fmt.Sprintf("busy%d-%d", os.Getpid(), atomic.AddInt32(&testSeq, 1))
	path := endpointSocketPath(t, socket)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("the stale socket file is not there: %v", err)
	}
	start := time.Now()
	_, err = New(socket).call(request{Op: "ping"})
	if !errors.Is(err, ErrNoServer) {
		t.Fatalf("ping = %v, want ErrNoServer", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %s to conclude there is no server", d)
	}
}
