//go:build darwin || linux

package tmux

import (
	"errors"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/treeleaves30760/pairmux/internal/flock"
)

// socketWait bounds how long KillServer waits for the killed server to exit
// before it gives up on removing the socket (and leaves it).
const socketWait = 2 * time.Second

func (osProcs) removeSocket(path string, serverPID int) {
	removeDeadSocket(path, serverPID, socketWait, 10*time.Millisecond)
}

// removeDeadSocket removes the socket file a killed tmux server left at path,
// and only when no server can be using it, reporting whether it did.
//
// tmux's kill-server stops the server but leaves its socket file, so every
// throwaway endpoint (doctor's probes, nested layers) left one behind. The
// file must not be removed while a server listens on it: a concurrent
// EnsureSession may have started a new server on the same path, and removing
// a live server's socket makes it unreachable while it keeps running. So:
//
//  1. Wait, up to wait, for the killed server's process to exit.
//  2. Take tmux's own start lock, path + ".lock": a tmux client starting a
//     server holds it from the moment it finds no server until its new
//     server has bound the socket. Holding it, no server can appear on path.
//  3. Connect to path. Refused means nothing listens: remove the file.
//     Accepted means a server listens — a new one — and the file is left.
//
// The lock file is removed before it is released, as tmux's server does once
// it has started; a client waiting on it retries with a fresh one.
//
// Residual race: a connection is also refused by a live server whose listen
// backlog is full; that would need a server started on this path in the
// moment after the kill, and flooded with connections. A tmux older than the
// start lock (none pairmux supports: it requires 3.2) would not be excluded.
func removeDeadSocket(path string, serverPID int, wait, poll time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if serverPID <= 0 || !processAlive(serverPID) {
			removed, retry := removeIfUnused(path)
			if !retry {
				return removed
			}
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(poll)
	}
}

// removeIfUnused is one attempt of removeDeadSocket's steps 2-3; retry
// reports an attempt that could not decide (the start lock is busy).
func removeIfUnused(path string) (removed, retry bool) {
	lockPath := path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return false, false
	}
	defer f.Close()
	if err := flock.TryLock(f, true); err != nil {
		return false, errors.Is(err, flock.ErrWouldBlock)
	}
	defer func() { _ = flock.Unlock(f) }()
	// The lock must be on the file at lockPath now: a starter that held it
	// removes it when done, and a lock on that removed file excludes no one.
	if fi, err := f.Stat(); err != nil {
		return false, false
	} else if cur, err := os.Stat(lockPath); err != nil || !os.SameFile(fi, cur) {
		return false, true
	}
	defer os.Remove(lockPath)

	conn, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		conn.Close()
		return false, false // a server listens: not ours to remove
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return false, false // gone already (ENOENT), or not a socket we understand
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false, false
	}
	return os.Remove(path) == nil, false
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
