//go:build unix

package muxd

import "os"

// removeHeldLock unlinks a lock file while it is still locked, and only then
// closes it, so nobody can lock it between the unlink and the release; a
// waiter that opened it earlier sees, once it gets the lock, that the path no
// longer names that file and retries. Used for the endpoint lock (Serve) and
// the start lock (lockStart). It returns the unlink's error; on Unix an
// unlink does not fail because someone else has the file open.
func removeHeldLock(f *os.File, path string) error {
	err := removeFile(path)
	_ = f.Close()
	return err
}

// releaseLog is a no-op: Unix can unlink the log while it is open as standard
// output and error; whatever is written to it afterwards goes with the file.
func releaseLog() {}
