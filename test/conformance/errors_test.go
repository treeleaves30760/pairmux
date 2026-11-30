//go:build integration

package conformance

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/tmux"
)

// paneCalls is every Mux method that names a pane, as a call on id.
func paneCalls(m mux.Mux, id string) map[string]func() error {
	return map[string]func() error{
		"PipePaneAppend": func() error { return m.PipePaneAppend(id, filepath.Join(os.TempDir(), "pmxconf-never-written")) },
		"SendLiteral":    func() error { return m.SendLiteral(id, "x") },
		"SendKeys":       func() error { return m.SendKeys(id, "Enter") },
		"CapturePane":    func() error { _, err := m.CapturePane(id, 0); return err },
		"SetPaneOption":  func() error { return m.SetPaneOption(id, core.PaneOptName, "x") },
		"KillWindowOf":   func() error { return m.KillWindowOf(id) },
		"PaneTTY":        func() error { _, err := m.PaneTTY(id); return err },
		"PaneAudience":   func() error { _, _, err := m.PaneAudience(id); return err },
		"PaneScreen":     func() error { _, err := m.PaneScreen(id); return err },
		"FitPane":        func() error { return m.FitPane(id, 80, 24) },
		"UnfitPane":      func() error { return m.UnfitPane(id) },
	}
}

// TestErrorsMissingPane — every pane method on a pane that does not exist.
//
// Contract: an error, which the CLI cannot mistake for "no server" (it is
// not internal/state.IsNoServer) nor for a fit sentinel, and whose text says
// "can't find pane" on both backends. (The CLI decides "no such terminal"
// from ListManaged, never from these errors.)
func TestErrorsMissingPane(t *testing.T) {
	// tmux answers `display -t <missing pane>` with success and no output, so
	// the methods built on display do not fail (known bug
	// display-missing-pane), and its wording varies by command (deviation
	// missing-pane-message).
	tmuxOutcome := map[string]string{
		"PaneTTY":       "nil",
		"PaneAudience":  "nil",
		"UnfitPane":     "nil",
		"PaneScreen":    "error: tmux: unexpected pane screen",
		"FitPane":       "error: tmux: unexpected pane screen",
		"SetPaneOption": "error: no such pane",
	}
	eachBackend(t, func(t *testing.T, e *endpoint) {
		for name, call := range paneCalls(e.m, "%9999") {
			got := outcome(call())
			want, dev := tmuxOutcome[name]
			switch {
			case !dev:
				same(t, e, name+"(missing pane)", got, "error: can't find pane")
			case want == "nil":
				differ(t, e, "display-missing-pane", name+"(missing pane)", got, want, "error: can't find pane")
			default:
				differ(t, e, "missing-pane-message", name+"(missing pane)", got, want, "error: can't find pane")
			}
		}
	})
}

// outcome summarises an error as its class plus the phrase that identifies
// it: "can't find pane", "no such pane" or "unexpected pane screen".
func outcome(err error) string {
	c := errClass(err)
	if err == nil || c != "error" {
		return c
	}
	for _, phrase := range []string{"can't find pane", "no such pane", "tmux: unexpected pane screen"} {
		if strings.Contains(err.Error(), phrase) {
			return "error: " + phrase
		}
	}
	return "error: " + err.Error()
}

// TestErrorsNoServer — every method when no server runs on the endpoint.
//
// Contract: Version still works, HasSession is false, and every other method
// (NewWindow excepted, deviation new-window-autostart) fails with an error
// internal/state.IsNoServer recognises — the CLI's single test for "nothing
// is running here".
func TestErrorsNoServer(t *testing.T) {
	eachBackendRaw(t, func(t *testing.T, e *endpoint) {
		_, err := e.m.Version()
		same(t, e, "Version() without a server", err, error(nil))
		same(t, e, "HasSession() without a server", e.m.HasSession(), false)
		calls := paneCalls(e.m, "%0")
		calls["ListManaged"] = func() error { _, err := e.m.ListManaged(); return err }
		calls["SelectWindow"] = func() error { return e.m.SelectWindow("x") }
		calls["KillServer"] = e.m.KillServer
		for name, call := range calls {
			same(t, e, name+"() without a server: error class", errClass(call()), "no-server")
		}
	})
}

// TestErrorsUnsupported — a multiplexer too old for an operation.
//
// Contract: PaneScreen/FitPane/UnfitPane against a multiplexer that does not
// know the operation return mux.ErrFitUnsupported (errors.Is), which the CLI
// treats as "skip the fit" (internal/cli/tui_fit.go). Simulated: for the
// built-in backend a server that answers "unknown operation" like an older
// pairmux's; for tmux a stand-in tmux on PATH that rejects resize-window and
// window options like a tmux older than 2.9 ("unknown command"). tmux cannot
// report the condition from PaneScreen at all (it asks for no new feature) and
// UnfitPane does not map it (deviation unfit-unsupported).
func TestErrorsUnsupported(t *testing.T) {
	eachBackendRaw(t, func(t *testing.T, e *endpoint) {
		var screen, fit, unfit string
		if e.builtin() {
			fakeOldBuiltin(t, e.socket)
			c := muxd.New(e.socket)
			_, err := c.PaneScreen("%0")
			screen = errClass(err)
			fit = errClass(c.FitPane("%0", 80, 24))
			unfit = errClass(c.UnfitPane("%0"))
		} else {
			unixOnly(t, "stand-in tmux is a shell script")
			cmd := exec.Command(exe, fixtureCmd, "oldtmux", fakeTmuxDir(t, e))
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			t.Log(strings.TrimSpace(stderr.String()))
			if err != nil {
				t.Fatalf("oldtmux: %v: %s", err, out)
			}
			f := strings.Fields(string(out))
			if len(f) != 3 {
				t.Fatalf("oldtmux output %q", out)
			}
			screen, fit, unfit = f[0], f[1], f[2]
		}
		differ(t, e, "screen-unsupported", "PaneScreen on an old multiplexer", screen, "nil", "ErrFitUnsupported")
		same(t, e, "FitPane on an old multiplexer", fit, "ErrFitUnsupported")
		differ(t, e, "unfit-unsupported", "UnfitPane on an old multiplexer", unfit, "error", "ErrFitUnsupported")
	})
}

// fakeTmuxDir writes a stand-in `tmux` whose display answers like a 220x50
// pane (PaneScreen's query) that a fit recorded at 80x24 (UnfitPane's), and
// which rejects every other command as unknown.
func fakeTmuxDir(t *testing.T, e *endpoint) string {
	dir := filepath.Join(e.dir, "oldtmux")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$3" in
display)
	case "$*" in
	*window_width*) echo "220 50 0 1 0 0 0" ;;
	*) echo "0 80x24" ;;
	esac ;;
*) echo "unknown command: $3" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// oldTmuxMain is the fixture mode behind TestErrorsUnsupported's tmux half:
// it runs in its own process because it changes PATH.
func oldTmuxMain(dir string) int {
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	c := tmux.New("pmxconf-oldtmux")
	_, err := c.PaneScreen("%0")
	screen := errClass(err)
	fitErr, unfitErr := c.FitPane("%0", 80, 24), c.UnfitPane("%0")
	fit, unfit := errClass(fitErr), errClass(unfitErr)
	fmt.Fprintln(os.Stderr, "oldtmux:", err, "|", fitErr, "|", unfitErr)
	os.Stdout.WriteString(screen + " " + fit + " " + unfit + "\n")
	return 0
}
