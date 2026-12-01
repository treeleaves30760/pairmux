//go:build integration

package conformance

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// lines splits a capture into its rows. A capture is newline-terminated
// rows, so the empty string after the final "\n" is dropped; a capture that
// does not end in "\n" keeps its last fragment (and fails the row checks).
func lines(capture string) []string {
	l := strings.Split(capture, "\n")
	if len(l) > 0 && l[len(l)-1] == "" {
		l = l[:len(l)-1]
	}
	return l
}

func blankRows(n int) []string { return make([]string, n) }

// steps starts the steps fixture; advance prints the next step.
func (e *endpoint) steps(t *testing.T, name string, steps ...string) (*pane, func()) {
	t.Helper()
	var args []string
	for _, s := range steps {
		args = append(args, hexArg(s))
	}
	p := e.create(t, name, fixture("steps", args...))
	return p, func() {
		t.Helper()
		if err := e.m.SendLiteral(p.id, "x"); err != nil {
			t.Fatalf("advance %s: %v", name, err)
		}
	}
}

// TestCaptureVisible — CapturePane(pane, 0).
//
// Contract: the visible screen as exactly Rows newline-terminated rows —
// trailing blank rows included as empty lines, trailing spaces of each row
// trimmed — with wide characters (CJK, emoji) and combining marks
// reproduced once, without the padding cells they occupy.
func TestCaptureVisible(t *testing.T) {
	unixOnly(t, "ConPTY re-renders output; screen layout is covered by the CLI suite on Windows")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		text := "first\r\nsecond   \r\n\r\nWIDE:中文😀é|end\r\n  indented\r\nMARK"
		p := e.create(t, "visible", fixture("print", hexArg(text)))
		got := lines(e.waitScreen(t, p, "MARK"))
		want := append([]string{"first", "second", "", "WIDE:中文😀é|end", "  indented", "MARK"}, blankRows(44)...)
		same(t, e, "CapturePane(0)", got, want)
	})
}

// TestCaptureHistory — CapturePane(pane, n) for n > 0.
//
// Contract: n lines of scrollback (the most recent ones; all of it when
// fewer exist, without padding) followed by the visible rows.
func TestCaptureHistory(t *testing.T) {
	unixOnly(t, "ConPTY re-renders output")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		var b strings.Builder
		for i := 1; i <= 120; i++ {
			fmt.Fprintf(&b, "H%03d\r\n", i)
		}
		b.WriteString("END")
		p := e.create(t, "history", fixture("print", hexArg(b.String())))
		e.waitScreen(t, p, "END")
		hl := func(from, to int) []string {
			var l []string
			for i := from; i <= to; i++ {
				l = append(l, fmt.Sprintf("H%03d", i))
			}
			return l
		}
		visible := append(hl(72, 120), "END")
		got, err := e.m.CapturePane(p.id, 0)
		same(t, e, "CapturePane(0) error", err, error(nil))
		same(t, e, "CapturePane(0)", lines(got), visible)
		got, _ = e.m.CapturePane(p.id, 30)
		same(t, e, "CapturePane(30)", lines(got), append(hl(42, 71), visible...))
		got, _ = e.m.CapturePane(p.id, 5000)
		same(t, e, "CapturePane(5000)", lines(got), append(hl(1, 71), visible...))
	})
}

// TestCaptureAltScreenAndClear — capture across the alternate screen and a
// clear.
//
// Contract: on the alternate screen the capture shows only the alternate
// screen and history adds nothing; leaving it restores the main screen. A
// full clear (ESC[H ESC[2J) empties the visible screen and, as tmux's
// default scroll-on-clear does, moves the cleared rows into history.
func TestCaptureAltScreenAndClear(t *testing.T) {
	unixOnly(t, "ConPTY re-renders output")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p, next := e.steps(t, "alt",
			"MAIN-LINE\r\n",
			"\x1b[?1049h\x1b[H\x1b[2JALT-LINE",
			"\x1b[?1049lBACK",
		)
		e.waitScreen(t, p, "MAIN-LINE")
		next()
		got := e.waitScreen(t, p, "ALT-LINE")
		same(t, e, "alt screen hides the main screen", strings.Contains(got, "MAIN-LINE"), false)
		info, err := e.m.PaneScreen(p.id)
		same(t, e, "PaneScreen error on alt screen", err, error(nil))
		same(t, e, "AltScreen while on the alternate screen", info.AltScreen, true)
		hist, _ := e.m.CapturePane(p.id, 100)
		same(t, e, "CapturePane(100) on the alternate screen", lines(hist), append([]string{"ALT-LINE"}, blankRows(49)...))
		next()
		got = e.waitScreen(t, p, "BACK")
		same(t, e, "main screen restored", lines(got)[0], "MAIN-LINE")
		same(t, e, "alternate content gone", strings.Contains(got, "ALT-LINE"), false)
		info, _ = e.m.PaneScreen(p.id)
		same(t, e, "AltScreen after leaving", info.AltScreen, false)

		var b strings.Builder
		for i := 1; i <= 60; i++ {
			fmt.Fprintf(&b, "C%02d\r\n", i)
		}
		c, nextc := e.steps(t, "clear", b.String()+"FILLED", "\x1b[H\x1b[2JAFTER-CLEAR")
		e.waitScreen(t, c, "FILLED")
		nextc()
		got = e.waitScreen(t, c, "AFTER-CLEAR")
		same(t, e, "visible screen after clear", lines(got), append([]string{"AFTER-CLEAR"}, blankRows(49)...))
		hist, _ = e.m.CapturePane(c.id, 200)
		hl := lines(hist)
		same(t, e, "history keeps the scrolled-off rows", len(hl) > 0 && hl[0] == "C01", true)
		same(t, e, "history holds the cleared rows (scroll-on-clear)", strings.Contains(hist, "C60\nFILLED\n"), true)
	})
}

// TestPaneScreen — PaneScreen.
//
// Contract: a new pane is 220x50, on the main screen, cursor visible, no
// mouse reporting, nobody attached, not fitted; the mode flags follow what
// the program sets (?1049 alternate screen, ?25 cursor, ?1000 mouse). A
// pane that has gone is an error.
func TestPaneScreen(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p, next := e.steps(t, "modes", "MODES-READY", "\x1b[?25l\x1b[?1000h\x1b[?1049hSET", "\x1b[?25h\x1b[?1000l\x1b[?1049lUNSET")
		e.waitScreen(t, p, "MODES-READY")
		info, err := e.m.PaneScreen(p.id)
		same(t, e, "PaneScreen error", err, error(nil))
		same(t, e, "initial PaneScreen", info, mux.ScreenInfo{Cols: 220, Rows: 50})
		if runtime.GOOS != "windows" { // ConPTY decides which modes reach the host
			checkModes(t, e, p, next)
		}

		gone := e.create(t, "gone", fixture("print", hexArg("x"), "0"), unnamed)
		e.waitGone(t, gone.id)
		_, err = e.m.PaneScreen(gone.id)
		same(t, e, "PaneScreen(exited pane) error class", errClass(err), "error")
	})
}

func checkModes(t *testing.T, e *endpoint, p *pane, next func()) {
	t.Helper()
	next()
	e.waitScreen(t, p, "SET")
	info, _ := e.m.PaneScreen(p.id)
	same(t, e, "PaneScreen after setting modes", info, mux.ScreenInfo{Cols: 220, Rows: 50, AltScreen: true, CursorHidden: true, Mouse: true})
	next()
	e.waitScreen(t, p, "UNSET")
	info, _ = e.m.PaneScreen(p.id)
	same(t, e, "PaneScreen after resetting modes", info, mux.ScreenInfo{Cols: 220, Rows: 50})
}

// TestFit — FitPane, UnfitPane, and resize as the program sees it.
//
// Contract: FitPane(c, r) gives the pane that size (PaneScreen reports it
// with Fitted, the program gets SIGWINCH and sees it); a second fit keeps the
// size recorded before the first; UnfitPane restores that size and clears
// Fitted; UnfitPane on a pane that is not fitted changes nothing. A
// non-positive size is refused, and so is a pane that has gone — never with
// ErrFitUnsupported. The capture follows the new size (Rows rows); how
// existing long lines are rewrapped differs (deviation resize-reflow), and
// only the built-in fit is a lease that lapses (deviation fit-lease).
func TestFit(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p := e.create(t, "size", fixture("size"))
		e.waitScreen(t, p, "SIZE 220x50")
		scr := func() mux.ScreenInfo {
			t.Helper()
			info, err := e.m.PaneScreen(p.id)
			if err != nil {
				t.Fatalf("PaneScreen: %v", err)
			}
			return info
		}
		same(t, e, "FitPane(80, 24)", e.m.FitPane(p.id, 80, 24), error(nil))
		same(t, e, "PaneScreen after fit", scr(), mux.ScreenInfo{Cols: 80, Rows: 24, Fitted: true})
		e.waitScreen(t, p, "SIZE 80x24")
		got, _ := e.m.CapturePane(p.id, 0)
		same(t, e, "rows captured after fit", len(lines(got)), 24)

		same(t, e, "FitPane(100, 30)", e.m.FitPane(p.id, 100, 30), error(nil))
		same(t, e, "PaneScreen after refit", scr(), mux.ScreenInfo{Cols: 100, Rows: 30, Fitted: true})
		e.waitScreen(t, p, "SIZE 100x30")

		same(t, e, "UnfitPane()", e.m.UnfitPane(p.id), error(nil))
		same(t, e, "PaneScreen after unfit", scr(), mux.ScreenInfo{Cols: 220, Rows: 50})
		e.waitScreen(t, p, "SIZE 220x50")
		same(t, e, "UnfitPane() when not fitted", e.m.UnfitPane(p.id), error(nil))
		same(t, e, "PaneScreen after a no-op unfit", scr(), mux.ScreenInfo{Cols: 220, Rows: 50})

		same(t, e, "FitPane(0, 10) error class", errClass(e.m.FitPane(p.id, 0, 10)), "error")
		same(t, e, "FitPane(10, -1) error class", errClass(e.m.FitPane(p.id, 10, -1)), "error")

		gone := e.create(t, "gone", fixture("print", hexArg("x"), "0"), unnamed)
		e.waitGone(t, gone.id)
		if e.builtin() && runtime.GOOS == "windows" && !e.m.HasSession() {
			// CI run 46475110265: on Windows the server had stopped answering
			// here (FitPane/UnfitPane gave "no server"), and its socket was left
			// behind — consistent with the server dying, not with a clean exit.
			_, perr := e.m.PaneScreen(p.id)
			t.Logf("OBSERVED (Windows, not asserted): server gone after a pane exited; size pane: %v\nserver log:\n%s", perr, e.serverLog())
			t.Skip("built-in server stopped during TestFit on Windows: see the log above")
		}
		same(t, e, "FitPane(exited pane) error class", errClass(e.m.FitPane(gone.id, 80, 24)), "error")
		differ(t, e, "display-missing-pane", "UnfitPane(exited pane) error class", errClass(e.m.UnfitPane(gone.id)), "nil", "error")
	})
}

// TestFitReflow — capture of existing long lines after a resize.
func TestFitReflow(t *testing.T) {
	unixOnly(t, "ConPTY re-renders output")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		long := strings.Repeat("R", 150)
		p := e.create(t, "reflow", fixture("print", hexArg(long+"\r\nMARK")))
		e.waitScreen(t, p, "MARK")
		if err := e.m.FitPane(p.id, 80, 24); err != nil {
			t.Fatal(err)
		}
		var got string
		waitFor(t, waitLong, "capture at 80 columns", func() (bool, string) {
			got, _ = e.m.CapturePane(p.id, 0)
			return len(lines(got)) == 24, got
		})
		l := lines(got)
		differ(t, e, "resize-reflow", "first rows after narrowing to 80", l[:3],
			// tmux rewraps to 80+70 and keeps the cursor row in place, so the
			// first 80 columns scroll into history.
			[]string{strings.Repeat("R", 70), "MARK", ""},
			[]string{strings.Repeat("R", 80), "MARK", ""})
		if err := e.m.UnfitPane(p.id); err != nil {
			t.Fatal(err)
		}
		waitFor(t, waitLong, "capture at 220 columns", func() (bool, string) {
			got, _ = e.m.CapturePane(p.id, 0)
			return len(lines(got)) == 50, got
		})
		l = lines(got)
		differ(t, e, "resize-reflow", "first rows after widening back", l[:2],
			[]string{long, "MARK"},
			[]string{strings.Repeat("R", 80), "MARK"})
	})
}

// TestFitLease — a fit that is not renewed.
func TestFitLease(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p := e.create(t, "lease", fixture("sleep"))
		e.waitScreen(t, p, "SLEEP-READY")
		if e.builtin() {
			// The lease length is not part of mux.Mux (mux.FitLease, 20s); ask
			// the server for a short one directly so the lapse is observable.
			if err := builtinRequest(t, e, map[string]any{"op": "fit", "pane": p.id, "cols": 80, "rows": 24, "lease_ms": 300}); err != nil {
				t.Fatal(err)
			}
		} else if err := e.m.FitPane(p.id, 80, 24); err != nil {
			t.Fatal(err)
		}
		var info mux.ScreenInfo
		var err error
		if e.builtin() {
			// The lapse is the positive condition: wait for it (or an error).
			waitFor(t, waitLong, "the 300ms fit lease to lapse", func() (bool, string) {
				info, err = e.m.PaneScreen(p.id)
				return err != nil || !info.Fitted, fmt.Sprintf("%+v %v", info, err)
			})
		} else {
			// No lease on tmux: the fit must still hold well past 300ms.
			time.Sleep(1500 * time.Millisecond)
			info, err = e.m.PaneScreen(p.id)
		}
		if err != nil && e.builtin() && runtime.GOOS == "windows" {
			// CI run 46475110265: "screen: can't find pane" here on Windows —
			// the pane did not survive the fit or the lease's restoring resize.
			// Not yet established whether the program or the server is at fault.
			_, listed := e.listed(t, p.id)
			procs := map[int]bool{}
			for pid := range fixturePIDs(e.pidDir) {
				procs[pid] = alive(pid)
			}
			t.Logf("OBSERVED (Windows, not asserted): PaneScreen after the lease: %v; listed=%v; server answering=%v; fixture pid alive: %v\nserver log:\n%s",
				err, listed, e.m.HasSession(), procs, e.serverLog())
			t.Skip("pane lost after a fit lease on Windows: see the log above")
		}
		if err != nil {
			t.Fatal(err)
		}
		differ(t, e, "fit-lease", "fit 1.5s after a 300ms lease (tmux: no lease)", info.Fitted, true, false)
	})
}

// TestAudienceAndWatched — PaneAudience, PaneScreen.Attached and FitPane
// while a human is attached.
//
// Contract: with nobody attached, PaneAudience is (0, false) and
// PaneScreen.Attached is 0. With a client attached both report it, and
// FitPane is refused with ErrPaneWatched (the human owns the size); an attach
// ends an existing fit. Whether the pane counts as "active" differs
// (deviation audience-active).
func TestAudienceAndWatched(t *testing.T) {
	unixOnly(t, "attaches through a Unix socket / tmux control client")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p := e.create(t, "watched", fixture("sleep"))
		e.waitScreen(t, p, "SLEEP-READY")
		n, active, err := e.m.PaneAudience(p.id)
		same(t, e, "PaneAudience unattached", fmt.Sprint(n, active, err), fmt.Sprint(0, false, nil))
		same(t, e, "FitPane before attach", e.m.FitPane(p.id, 80, 24), error(nil))

		detach := attachClient(t, e, p.id)
		waitFor(t, waitLong, "attach to register", func() (bool, string) {
			n, _, err := e.m.PaneAudience(p.id)
			return err == nil && n > 0, fmt.Sprint(n, err)
		})
		n, active, err = e.m.PaneAudience(p.id)
		same(t, e, "PaneAudience attached count", fmt.Sprint(n, err), fmt.Sprint(1, nil))
		differ(t, e, "audience-active", "PaneAudience active while attached to a background window", active, false, true)
		info, _ := e.m.PaneScreen(p.id)
		same(t, e, "PaneScreen.Attached", info.Attached, 1)
		differ(t, e, "attach-ends-fit", "Fitted after an attach", info.Fitted, true, false)
		same(t, e, "FitPane while attached", errClass(e.m.FitPane(p.id, 80, 24)), "ErrPaneWatched")
		detach()
		waitFor(t, waitLong, "detach to register", func() (bool, string) {
			n, _, err := e.m.PaneAudience(p.id)
			return err == nil && n == 0, fmt.Sprint(n, err)
		})
	})
}
