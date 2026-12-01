//go:build windows

package muxd

import (
	"io"
	"log"
	"os"
)

// removeHeldLock closes a lock file and then deletes it. Windows cannot
// delete a file another process has open, so if a successor opened (and is
// about to lock) it in between, the delete simply fails and the file stays
// for that successor to remove — and a successor that locked a file deleted
// after it was opened sees the path no longer names it and retries. Used for
// the endpoint lock (Serve) and the start lock (lockStart).
func removeHeldLock(f *os.File, path string) {
	_ = f.Close()
	_ = os.Remove(path)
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
