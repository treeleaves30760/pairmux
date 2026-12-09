//go:build integration

package conformance

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/journal"
)

// What an embedding host needs from a program terminal (pairmux new with an
// argv): a size of its own, the program's pid and size in the listing, a
// replaced or bare environment, and a record of how the program ended.

// TestNewWindowOwnSize — NewWindowReq.Cols/Rows.
//
// Contract: the pane starts at that size — its program's first look at the
// terminal sees it, and the pane is listed at it — and returns to it after a
// fit ends. Both backends agree.
func TestNewWindowOwnSize(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		dump := filepath.Join(e.dir, "env.json")
		p := e.create(t, "sized", fixture("env", dump), func(o *createOpts) { o.cols, o.rows = 120, 40 })
		d := readEnvDump(t, dump)
		same(t, e, "size the program started at", [2]int{d.Cols, d.Rows}, [2]int{120, 40})
		info, _ := e.listed(t, p.id)
		same(t, e, "listed size", [2]int{info.Cols, info.Rows}, [2]int{120, 40})
		s, err := e.m.PaneScreen(p.id)
		same(t, e, "PaneScreen size", fmt.Sprint(s.Cols, s.Rows, err), "120 40 <nil>")

		same(t, e, "fit", fmt.Sprint(e.m.FitPane(p.id, 80, 24)), "<nil>")
		s, err = e.m.PaneScreen(p.id)
		same(t, e, "fitted size", fmt.Sprint(s.Cols, s.Rows, err), "80 24 <nil>")
		same(t, e, "unfit", fmt.Sprint(e.m.UnfitPane(p.id)), "<nil>")
		s, err = e.m.PaneScreen(p.id)
		same(t, e, "size after the fit", fmt.Sprint(s.Cols, s.Rows, err), "120 40 <nil>")
	})
}

// TestListedPidAndSize — PaneInfo.Pid, Cols, Rows.
//
// Contract: a pane is listed with the process id of the program started from
// its argv itself (not a helper or a shell in between: a host signals it)
// and with its current size.
func TestListedPidAndSize(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p := e.create(t, "pid", fixture("sleep"))
		e.waitScreen(t, p, "SLEEP-READY")
		want := 0
		for pr, role := range fixturePIDs(e.pidDir) {
			if role == "sleep" {
				want = pr.pid
			}
		}
		if want == 0 {
			t.Fatal("the fixture recorded no pid")
		}
		info := e.waitCurrentCmd(t, p.id, "pmxconf")
		same(t, e, "listed pid", info.Pid, want)
		same(t, e, "listed size", [2]int{info.Cols, info.Rows}, [2]int{220, 50})
	})
}

// TestNewWindowBaseEnvAndBare — NewWindowReq.BaseEnv and Bare.
//
// Contract: BaseEnv replaces the creating process's environment (nothing of
// it reaches the pane); Bare adds nothing that describes the terminal — no
// TERM, TMUX, TMUX_PANE or PAIRMUX_BUILTIN_PANE — and drops nothing from the
// base, so a TERM in the base arrives as given. Both backends agree.
func TestNewWindowBaseEnvAndBare(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		vars := []string{inheritedVar, "PMXCONF_BASE", "TERM", "TMUX", "TMUX_PANE", "PAIRMUX_BUILTIN_PANE"}
		based := filepath.Join(e.dir, "based.json")
		e.create(t, "based", fixture("env", append([]string{based}, vars...)...), func(o *createOpts) {
			o.baseEnv = []string{"PMXCONF_BASE=from base"}
		})
		bare := filepath.Join(e.dir, "bare.json")
		e.create(t, "bare", fixture("env", append([]string{bare}, vars...)...), func(o *createOpts) {
			o.baseEnv, o.bare = []string{"PMXCONF_BASE=bare base"}, true
		})
		bareTerm := filepath.Join(e.dir, "bareterm.json")
		e.create(t, "bareterm", fixture("env", append([]string{bareTerm}, vars...)...), func(o *createOpts) {
			o.baseEnv, o.bare = []string{"TERM=dumb", "TMUX=as given"}, true
		})
		a, b, c := readEnvDump(t, based), readEnvDump(t, bare), readEnvDump(t, bareTerm)

		same(t, e, "creator's variable with a base", a.Env[inheritedVar], (*string)(nil))
		same(t, e, "base variable", a.Env["PMXCONF_BASE"], strp("from base"))
		same(t, e, "creator's variable, bare", b.Env[inheritedVar], (*string)(nil))
		same(t, e, "base variable, bare", b.Env["PMXCONF_BASE"], strp("bare base"))
		for _, k := range []string{"TERM", "TMUX", "TMUX_PANE", "PAIRMUX_BUILTIN_PANE"} {
			same(t, e, k+" in a bare pane", b.Env[k], (*string)(nil))
		}
		same(t, e, "TERM from a bare base", c.Env["TERM"], strp("dumb"))
		same(t, e, "TMUX from a bare base", c.Env["TMUX"], strp("as given"))
	})
}

// recordedExit renders the exit record in dir: the code, the signal's name,
// or "none".
func recordedExit(dir string) string {
	ex, ok := journal.ReadExit(dir)
	switch {
	case !ok:
		return "none"
	case ex.Code != nil:
		return fmt.Sprint(*ex.Code)
	}
	return ex.Signal
}

// exitDir makes a terminal directory for an exit record.
func exitDir(t *testing.T, e *endpoint, name string) string {
	t.Helper()
	d := filepath.Join(e.dir, "exit-"+name)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// waitEnded waits until the pane is listed dead or not at all.
func (e *endpoint) waitEnded(t *testing.T, p *pane) {
	t.Helper()
	waitFor(t, waitLong, p.id+" to end", func() (bool, string) {
		info, ok := e.listed(t, p.id)
		return !ok || info.Dead, fmt.Sprintf("%+v", info)
	})
}

// TestExitRecord — NewWindowReq.ExitFile.
//
// Contract: nothing is recorded for a pane killed through the Mux
// (KillWindowOf). The built-in server records a program's own end — here its
// exit code; the signal case is TestExitRecordSignal — before the pane is
// listed dead or leaves the list; tmux records nothing (deviation
// exit-record).
func TestExitRecord(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		codedDir := exitDir(t, e, "coded")
		coded := e.create(t, "coded", fixture("print", hexArg("bye\r\n"), "7"), unnamed, func(o *createOpts) {
			o.exitFile = journal.ExitPath(codedDir)
		})
		e.waitGone(t, coded.id)
		// Written before the pane leaves the list: by now it is there or never
		// will be.
		differ(t, e, "exit-record", "exit code recorded", recordedExit(codedDir), "none", "7")

		killedDir := exitDir(t, e, "killed")
		killed := e.create(t, "killed", fixture("sleep"), func(o *createOpts) { o.exitFile = journal.ExitPath(killedDir) })
		e.waitScreen(t, killed, "SLEEP-READY")
		if err := e.m.KillWindowOf(killed.id); err != nil {
			t.Fatal(err)
		}
		e.waitEnded(t, killed)
		time.Sleep(200 * time.Millisecond)
		same(t, e, "record of a killed pane", recordedExit(killedDir), "none")
	})
}
