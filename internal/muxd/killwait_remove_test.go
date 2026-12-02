package muxd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// errInUse stands for Windows' ERROR_SHARING_VIOLATION: DeleteFile fails
// while another handle to the file is open without FILE_SHARE_DELETE, which
// is how Go opens every file (a client's endpointLocked probe, a starting
// server's acquireEndpointLock, a second KillServer). macOS and Linux unlink
// open files, so the seam is the only way to express it there.
var errInUse = errors.New("The process cannot access the file because it is being used by another process.")

// failingRemove makes removeFile fail for the files whose extension is in
// fails, failing each that many times (-1: always), and counts the attempts.
type failingRemove struct {
	mu       sync.Mutex
	fails    map[string]int
	attempts map[string]int
}

func withFailingRemove(t *testing.T, fails map[string]int) *failingRemove {
	t.Helper()
	f := &failingRemove{fails: fails, attempts: map[string]int{}}
	old := removeFile
	t.Cleanup(func() { removeFile = old })
	removeFile = func(path string) error {
		ext := filepath.Ext(path)
		f.mu.Lock()
		f.attempts[ext]++
		n, ok := f.fails[ext]
		if ok && n != 0 {
			if n > 0 {
				f.fails[ext] = n - 1
			}
			f.mu.Unlock()
			if _, err := os.Lstat(path); err != nil {
				return &os.PathError{Op: "remove", Path: path, Err: err} // absent: as os.Remove reports it
			}
			return &os.PathError{Op: "remove", Path: path, Err: errInUse}
		}
		f.mu.Unlock()
		return old(path)
	}
	return f
}

// leftoverEndpoint creates the files a server that died leaves: an unlocked
// lock, a socket file and a log.
func leftoverEndpoint(t *testing.T, base string) string {
	t.Helper()
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	d, err := rundir.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".lock", ".sock", ".log"} {
		if err := os.WriteFile(filepath.Join(d, base+ext), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// TestRemoveEndpointFilesRetriesAFailedDelete: a delete that fails because
// someone else has the file open for a moment (Windows) is retried; waitGone
// does not report the endpoint gone while any of its files is still there.
func TestRemoveEndpointFilesRetriesAFailedDelete(t *testing.T) {
	leftoverEndpoint(t, "rf")
	f := withFailingRemove(t, map[string]int{".lock": 3, ".sock": 2, ".log": 1})
	if err := waitGone("rf", 0, 5*time.Second, time.Millisecond); err != nil {
		t.Fatalf("waitGone: %v", err)
	}
	if files := endpointFiles(t, "rf"); len(files) != 0 {
		t.Fatalf("waitGone returned nil with files left: %v", files)
	}
	if n := f.attempts[".lock"]; n < 4 {
		t.Fatalf("lock delete attempted %d times, want a retry after each of 3 failures", n)
	}
}

// TestWaitGoneReportsAFileItCannotRemove: when a file stays undeletable up to
// the deadline, the server is gone but the endpoint is not clean, and waitGone
// says so — naming the file — instead of returning nil.
func TestWaitGoneReportsAFileItCannotRemove(t *testing.T) {
	leftoverEndpoint(t, "rx")
	withFailingRemove(t, map[string]int{".lock": -1})
	start := time.Now()
	err := waitGone("rx", 0, 150*time.Millisecond, 5*time.Millisecond)
	if err == nil {
		t.Fatalf("waitGone = nil with an undeletable lock file left: %v", endpointFiles(t, "rx"))
	}
	if !errors.Is(err, ErrEndpointFilesLeft) || !strings.Contains(err.Error(), "rx.lock") || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("waitGone error = %v", err)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Fatalf("gave up after %s, before the deadline", time.Since(start))
	}
	if files := endpointFiles(t, "rx"); strings.Join(files, ",") != "rx.lock" {
		t.Fatalf("files = %v, want only the lock left", files)
	}
}

// TestLeftoverFilesDoNotHinderTheNextServer: what an incomplete teardown can
// leave — an unlocked lock file, a socket file nobody listens on, a log — is
// harmless: HasSession sees no server, and the next server starts and serves.
func TestLeftoverFilesDoNotHinderTheNextServer(t *testing.T) {
	leftoverEndpoint(t, "lo")
	c := New("lo")
	if c.HasSession() {
		t.Fatal("HasSession true with only leftover files")
	}
	done := make(chan error, 1)
	go func() { done <- Serve("lo") }()
	deadline := time.Now().Add(5 * time.Second)
	for !c.HasSession() {
		if time.Now().After(deadline) {
			t.Fatal("a server did not start over the leftover files")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := c.KillServer(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if files := endpointFiles(t, "lo"); len(files) != 0 {
		t.Fatalf("files left: %v", files)
	}
}
