package muxd

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/treeleaves30760/pairmux/internal/flock"
	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// The start lock makes starting an endpoint's server a client-side critical
// section: a client holds <base>.start from the ping that finds no server,
// through spawning one, until that server answers (or is given up on and
// killed). Only the holder spawns, and only after a failed ping under the
// lock, so a burst of concurrent starts — every agent of a tree starting at
// once — spawns exactly one server process, and no server process is ever
// left starting after the start that wanted it has returned.
//
// The server's own endpoint lock (<base>.lock, see Serve) cannot do this
// alone: a server process cannot tell whether it was spawned by a start that
// has long since been served by another server and then killed, or by a
// start that needs it now.
//
// KillServer takes the lock too, so a kill waits for a start in progress and
// stops the server that start produced, instead of racing it.
//
// The lock is advisory and only pairmux clients from this version on take
// it; an older client spawns without it, and the endpoint lock still keeps
// such servers to one at a time.

// startLockWait bounds how long a client waits for another client's start
// or kill on the same endpoint. A holder keeps the lock for at most startWait
// and a few requests, so it only expires when a holder is stuck (stopped by a
// debugger, say); the waiter then goes ahead unlocked, as before the lock
// existed.
const startLockWait = startWait + 10*time.Second

// startLockOpenWait bounds retrying a lock file that cannot be opened: on
// Windows a file another holder just deleted can be briefly unopenable.
const startLockOpenWait = time.Second

// lockStart takes the endpoint's start lock and returns its release. With
// create false (KillServer), a missing runtime directory means there is no
// server and no lock to take. Every failure degrades to running unlocked: the
// release is then a no-op.
func lockStart(socket string, create bool) (release func()) {
	noop := func() {}
	var dir string
	var err error
	if create {
		dir, err = rundir.Ensure()
	} else {
		dir, err = rundir.Verify()
	}
	if err != nil {
		return noop
	}
	base, err := rundir.FileBase(socket)
	if err != nil {
		return noop
	}
	path := filepath.Join(dir, base+".start")
	now := time.Now()
	deadline, openDeadline := now.Add(startLockWait), now.Add(startLockOpenWait)
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			if !time.Now().Before(openDeadline) {
				return noop
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		err = flock.TryLock(f, true)
		if err == nil {
			// The previous holder unlinks the file on release (see
			// removeHeldLock); a lock on a file no longer at path excludes
			// nobody, so start over on the current one.
			held, serr := f.Stat()
			cur, perr := os.Stat(path)
			if serr == nil && perr == nil && os.SameFile(held, cur) {
				// On Windows the delete fails while a waiter has the file
				// open for its poll; that waiter then takes the lock and its
				// own release deletes the file, so .start outlives its last
				// holder only if every waiter gave up. A leftover .start is
				// harmless: the next lockStart opens and locks it.
				return func() { _ = removeHeldLock(f, path) }
			}
			f.Close()
			continue
		}
		f.Close()
		if !errors.Is(err, flock.ErrWouldBlock) || !time.Now().Before(deadline) {
			return noop
		}
		time.Sleep(10 * time.Millisecond)
	}
}
