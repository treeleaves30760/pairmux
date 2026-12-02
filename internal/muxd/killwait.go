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

// removeFile deletes a runtime file; a variable so tests can make a delete
// fail the way Windows does while another process has the file open.
var removeFile = os.Remove

// ErrEndpointFilesLeft reports that the server is gone but some of its
// runtime files (socket, lock, log) could not be removed by KillServer's
// deadline: on Windows a file cannot be deleted while any other process has
// it open, and something kept it open throughout. The files are harmless to
// the endpoint's next server (which takes over the lock file and replaces a
// stale socket) and to clients (no server is reported).
var ErrEndpointFilesLeft = errors.New("server stopped, but runtime files are left")

// waitGone waits, up to wait, until the endpoint's server is gone and its
// files are removed: its socket, its endpoint lock and its log. The caller
// holds the endpoint's start lock, so no server can be started on the
// endpoint meanwhile (by a pairmux client: see startlock.go).
//
// Gone means: the server's process has exited (when pid names one; a pid of
// 0, or this very process — a server run in-process by a test — is not
// waited for), and nobody holds the endpoint lock, which a server holds from
// before it listens until after it has removed its files (see Serve). A
// server that exits cleanly normally leaves nothing to remove; one that
// crashed, or was killed, leaves all three, and on Windows even a clean exit
// can leave one (see Serve). They are removed here, the lock while it is held
// so that no starting server can be admitted on a file being unlinked
// (acquireEndpointLock re-checks the path after locking).
//
// A delete that fails — on Windows, because another process has the file open
// for a moment (a client probing the lock, a second KillServer) — is retried
// until the deadline; waitGone never returns nil while a file is still there.
//
// At the deadline: a server still running (or a lock still held) is an error;
// a server that is gone with files that could not be deleted is an error
// wrapping ErrEndpointFilesLeft, naming them. The server is stopped either
// way, so a caller that only needs that (nested-layer teardown, doctor) can
// ignore it; kill --all --server reports it without failing.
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
	var left []error
	for {
		left = nil
		if pid <= 0 || !serverAlive(pid) {
			held, failed := removeEndpointFiles(dir, base)
			if !held && len(failed) == 0 {
				return nil
			}
			if !held {
				left = failed
			}
		}
		if !time.Now().Before(deadline) {
			switch {
			case pid > 0 && serverAlive(pid):
				return fmt.Errorf("built-in multiplexer: server for %q (pid %d) still running %s after kill-server", socket, pid, wait)
			case len(left) > 0:
				return fmt.Errorf("built-in multiplexer: %q: %w after %s: %v", socket, ErrEndpointFilesLeft, wait, errors.Join(left...))
			}
			return fmt.Errorf("built-in multiplexer: endpoint lock for %q still held %s after kill-server", socket, wait)
		}
		time.Sleep(poll)
	}
}

// removeEndpointFiles removes the endpoint's socket, log and lock once no
// server holds the lock. held reports that one still does (or that the lock
// file was replaced under it): nothing was removed. Otherwise failed lists the
// deletes that failed, nil when every file is gone. A file already absent is
// not a failure.
func removeEndpointFiles(dir, base string) (held bool, failed []error) {
	lockPath := filepath.Join(dir, base+".lock")
	others := func() []error {
		var errs []error
		for _, ext := range []string{".sock", ".log"} {
			if err := removeIfPresent(filepath.Join(dir, base+ext)); err != nil {
				errs = append(errs, err)
			}
		}
		return errs
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// No lock file: the server removed it on its way out, or never
		// created one.
		return false, others()
	case err != nil:
		// Unopenable but there (Windows: a file being deleted by its holder
		// stays unopenable until the last handle closes): look again.
		return false, []error{err}
	}
	if err := flock.TryLock(f, true); err != nil {
		f.Close()
		return true, nil // a server holds it: still running or still draining
	}
	locked, serr := f.Stat()
	cur, perr := os.Stat(lockPath)
	if serr != nil || perr != nil || !os.SameFile(locked, cur) {
		f.Close()
		return true, nil // the file was replaced meanwhile: look again
	}
	failed = others()
	if len(failed) > 0 {
		f.Close() // keep the lock file until the others are gone; retry all
		return false, failed
	}
	if err := removeHeldLock(f, lockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, []error{err}
	}
	return false, nil
}

// removeIfPresent deletes path with removeFile; a file already gone is fine.
func removeIfPresent(path string) error {
	if err := removeFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
