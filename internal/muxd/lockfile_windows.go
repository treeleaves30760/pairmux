//go:build windows

package muxd

import (
	"io"
	"log"
	"os"
)

// removeHeldLock closes a lock file and then deletes it, returning the
// delete's error. Windows cannot delete a file while any other handle to it is
// open (Go opens files without FILE_SHARE_DELETE, so DeleteFile fails with a
// sharing violation), and that is not only a successor about to lock it: a
// client probing the endpoint lock (endpointLocked), a second KillServer
// (removeEndpointFiles) or a waiter polling the start lock (lockStart) holds it
// open for a moment too. The delete then fails and the file stays, unlocked.
// That is safe — a successor that locked a file deleted after it was opened
// sees the path no longer names it and retries — and harmless: the next taker
// of the lock reuses the file. Callers that promise its removal retry
// (removeEndpointFiles); Serve and lockStart leave it (see there). Used for the
// endpoint lock (Serve, removeEndpointFiles) and the start lock (lockStart).
func removeHeldLock(f *os.File, path string) error {
	_ = f.Close()
	return removeFile(path)
}

var procSetStdHandle = modkernel32.NewProc("SetStdHandle")

// The standard handle numbers, spelled as the Go runtime spells them: the
// runtime looks the handle up by these on every write of its own.
const (
	stdOutputHandle = ^uintptr(10) // STD_OUTPUT_HANDLE, -11
	stdErrorHandle  = ^uintptr(11) // STD_ERROR_HANDLE, -12
)

// devNull stays open for the rest of the process once releaseLog has pointed
// the standard handles at it; dropping it would let a finalizer close a
// handle the runtime may still write to.
var devNull *os.File

// releaseLog closes this process's handles to its log so the file can be
// deleted: Windows refuses to delete a file that is open, and Go opens files
// without FILE_SHARE_DELETE. The spawner passes the log as both standard
// output and standard error, which arrive as two handles; both are closed.
//
// Writes after this point are discarded rather than lost into a closed handle
// whose number may already name another file: the log package is pointed at
// io.Discard, and both standard handles at NUL before the old ones are
// closed, because the Go runtime looks the standard error handle up on every
// write of its own (a panic or fatal error in the last moments of shutdown).
// So, as on Unix where the log is unlinked while still open, nothing written
// after the server has finished shutting down survives it.
func releaseLog() {
	log.SetOutput(io.Discard)
	if f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
		devNull = f
		procSetStdHandle.Call(stdOutputHandle, f.Fd())
		procSetStdHandle.Call(stdErrorHandle, f.Fd())
	}
	_ = os.Stdout.Close()
	_ = os.Stderr.Close()
}
