package detect

import (
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// TestCompletionWatcherHeld: Held reports a C-less D for exactly as long as
// Poll keeps it back, with the moment Poll will accept it; a C that turns the
// D into a stray, or a D that follows a C, is never held. Flush accepts a
// held completion at once.
func TestCompletionWatcherHeld(t *testing.T) {
	j := mustOpen(t)
	writeRawFile(t, j, []byte("$ "))
	w := NewCompletionWatcher(2, core.ModeHooks, false)
	if _, held := w.Held(); held {
		t.Fatal("held before any mark")
	}
	if _, ok := w.Flush(); ok {
		t.Fatal("flushed a completion that was never seen")
	}

	appendRaw(t, j, buildOSC("133;D;3", "bel"))
	before := time.Now()
	if _, done, _ := w.Poll(j); done {
		t.Fatal("C-less D accepted before its grace")
	}
	until, held := w.Held()
	if !held {
		t.Fatal("C-less D not reported held")
	}
	if until.Before(before) || until.After(time.Now().Add(graceNoC)) {
		t.Fatalf("held until %s, want within graceNoC of the poll", until)
	}
	res, ok := w.Flush()
	if !ok || res.Outcome != OutcomeDone || res.ExitCode != 3 {
		t.Fatalf("flush = %+v ok=%v, want done exit 3", res, ok)
	}

	// Our C invalidates the held D: nothing is held any more.
	appendRaw(t, j, buildOSC("133;C", "bel"))
	if _, done, _ := w.Poll(j); done {
		t.Fatal("completed on the stray D")
	}
	if _, held := w.Held(); held {
		t.Fatal("stray D still held after our C")
	}
	// A D after our C is accepted at once, never held.
	appendRaw(t, j, buildOSC("133;D;0", "bel"))
	if _, done, _ := w.Poll(j); !done {
		t.Fatal("D after C not accepted")
	}
}

// TestCompletionWatcherHeldBoundedSentinel: a bounded sentinel waiting for its
// boundary is held too, until graceBoundary.
func TestCompletionWatcherHeldBoundedSentinel(t *testing.T) {
	j := mustOpen(t)
	writeRawFile(t, j, []byte("> "))
	w := NewCompletionWatcher(2, core.ModeSentinel, true)
	appendRaw(t, j, buildOSC("7779;p;4", "bel"))
	if _, done, _ := w.Poll(j); done {
		t.Fatal("bounded sentinel accepted before its boundary")
	}
	if _, held := w.Held(); !held {
		t.Fatal("bounded sentinel not reported held")
	}
	if res, ok := w.Flush(); !ok || res.ExitCode != 4 {
		t.Fatalf("flush = %+v ok=%v, want exit 4", res, ok)
	}
}
