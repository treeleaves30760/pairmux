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

// busyEndpoint listens on socket's path without accepting and fills the
// listener's accept backlog, the way a live server's backlog fills when its
// accept loop falls behind. It returns the listener, or skips when this
// system's backlog is too deep to fill.
func busyEndpoint(t *testing.T, socket string) net.Listener {
	t.Helper()
	if _, err := rundir.Ensure(); err != nil {
		t.Fatal(err)
	}
	path, err := rundir.SocketPath(socket)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	for i := 0; ; i++ {
		if i == 8192 {
			t.Skip("the accept backlog did not fill")
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err != nil {
			break // full: macOS refuses (ECONNREFUSED), Linux says EAGAIN
		}
		t.Cleanup(func() { conn.Close() })
	}
	return ln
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

// Without a live server holding the endpoint's lock, a refused connection
// means no server, at once: a socket file left by one that died.
func TestRefusedWithoutLockIsAbsent(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	socket := fmt.Sprintf("busy%d-%d", os.Getpid(), atomic.AddInt32(&testSeq, 1))
	busyEndpoint(t, socket)
	start := time.Now()
	_, err := New(socket).call(request{Op: "ping"})
	if !errors.Is(err, ErrNoServer) {
		t.Fatalf("ping = %v, want ErrNoServer", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %s to conclude there is no server", d)
	}
}
