//go:build integration && !windows

package conformance

import (
	"syscall"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/journal"
)

// TestExitRecordSignal — NewWindowReq.ExitFile for a program killed by a
// signal from outside pairmux, sent to the pid the pane is listed with.
//
// Contract: the built-in server records the signal by its name; tmux records
// nothing (deviation exit-record).
func TestExitRecordSignal(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		dir := exitDir(t, e, "sig")
		p := e.create(t, "sig", fixture("sleep"), func(o *createOpts) { o.exitFile = journal.ExitPath(dir) })
		e.waitScreen(t, p, "SLEEP-READY")
		info := e.waitCurrentCmd(t, p.id, "pmxconf")
		if err := syscall.Kill(info.Pid, syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		e.waitEnded(t, p)
		time.Sleep(200 * time.Millisecond)
		differ(t, e, "exit-record", "signal recorded", recordedExit(dir), "none", "HUP")
	})
}
