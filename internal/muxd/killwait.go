package muxd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/treeleaves30760/pairmux/internal/flock"
	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// goneWait bounds how long KillServer waits for the stopped server to be gone.
// The server drains its terminals for at most killWait before it exits (see
// finishShutdown); the rest is slack for a loaded machine.
const goneWait = killWait + 5*time.Second

// gonePoll is how often KillServer looks again while it waits.
const gonePoll = 10 * time.Millisecond

// waitGone waits, up to wait, until the endpoint's server is gone, and then
// removes whatever files it left: its socket, its endpoint lock and its log.
// The caller holds the endpoint's start lock, so no server can be started on
// the endpoint meanwhile (by a pairmux client: see startlock.go).
//
// Gone means: the server's process has exited (when pid names one; a pid of
// 0, or this very process — a server run in-process by a test — is not
// waited for), and nobody holds the endpoint lock, which a server holds from
// before it listens until after it has removed its files (see Serve). A
// server that exits cleanly leaves nothing to remove; one that crashed, or
// was killed, leaves all three, which are removed here, the lock while it is
// held so that no starting server can be admitted on a file being unlinked
// (acquireEndpointLock re-checks the path after locking).
//
// It reports an error only when the server is still there at the deadline.
func waitGone(socket string, pid int, wait, poll time.Duration) error {
	dir, err := rundir.Verify()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // no runtime directory: no server, no files
		}
		return err
	}
	base, err := rundir.FileBase(socket)
	if err != nil {
		return err
	}
	if pid == os.Getpid() {
		pid = 0
	}
	deadline := time.Now().Add(wait)
	for {
		if pid <= 0 || !serverAlive(pid) {
			if removeEndpointFiles(dir, base) {
				return nil
			}
		}
		if !time.Now().Before(deadline) {
			if pid > 0 && serverAlive(pid) {
				return fmt.Errorf("built-in multiplexer: server for %q (pid %d) still running %s after kill-server", socket, pid, wait)
			}
			return fmt.Errorf("built-in multiplexer: endpoint lock for %q still held %s after kill-server", socket, wait)
		}
		time.Sleep(poll)
	}
}

// removeEndpointFiles removes the endpoint's lock, socket and log once no
// server holds the lock, reporting false while one still does.
func removeEndpointFiles(dir, base string) bool {
	lockPath := filepath.Join(dir, base+".lock")
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// No lock file: the server removed it on its way out, or never
		// created one.
	case err != nil:
		return false // briefly unopenable (Windows, a holder deleting it): retry
	default:
		if err := flock.TryLock(f, true); err != nil {
			f.Close()
			return false // a server holds it: still running or still draining
		}
		held, serr := f.Stat()
		cur, perr := os.Stat(lockPath)
		if serr == nil && perr == nil && os.SameFile(held, cur) {
			_ = os.Remove(filepath.Join(dir, base+".sock"))
			_ = os.Remove(filepath.Join(dir, base+".log"))
			removeHeldLock(f, lockPath)
			return true
		}
		f.Close()
		// The file was replaced meanwhile: look again.
		return false
	}
	_ = os.Remove(filepath.Join(dir, base+".sock"))
	_ = os.Remove(filepath.Join(dir, base+".log"))
	return true
}
