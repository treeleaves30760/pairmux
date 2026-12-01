package muxd

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// TestStartLockExcludes: holders of one endpoint's start lock never overlap
// (also within one process, as concurrent EnsureSession calls are), and the
// last release leaves no file behind.
func TestStartLockExcludes(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	var inside, overlaps atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := lockStart("sl", true)
			if inside.Add(1) > 1 {
				overlaps.Add(1)
			}
			time.Sleep(20 * time.Millisecond)
			inside.Add(-1)
			release()
		}()
	}
	wg.Wait()
	if n := overlaps.Load(); n != 0 {
		t.Fatalf("%d holders overlapped", n)
	}
	d, err := rundir.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(d, "sl.start")); !os.IsNotExist(err) {
		t.Fatalf("start lock file after the last release: %v", err)
	}
}

// TestStartLockWaitsForTheHolder: a second taker waits until the first
// releases, then gets the lock (on a fresh file, the first one having been
// removed).
func TestStartLockWaitsForTheHolder(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	release := lockStart("sw", true)
	got := make(chan func(), 1)
	go func() { got <- lockStart("sw", true) }()
	select {
	case <-got:
		t.Fatal("a second taker got the start lock while it was held")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case r := <-got:
		r()
	case <-time.After(5 * time.Second):
		t.Fatal("the second taker did not get the lock after the release")
	}
}

// TestStartLockWithoutRuntimeDir: KillServer's lock (create false) needs no
// runtime directory and does not create one.
func TestStartLockWithoutRuntimeDir(t *testing.T) {
	t.Setenv("PAIRMUX_TMPDIR", filepath.Join(shortRoot(t), "absent"))
	lockStart("sn", false)()
	if d, err := rundir.Dir(); err == nil {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Fatalf("lockStart(create=false) created the runtime directory: %v", err)
		}
	}
}
