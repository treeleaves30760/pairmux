package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// A held completion is a command-end (D) mark the wait has seen but not yet
// accepted: a D with no command-start (C) mark before it, which bash 3.2 — the
// macOS /bin/bash — writes for every command, is held for graceNoC in case its
// C is merely late. These tests drive cmdWait end to end over journals shaped
// like that shell's, with a fake multiplexer, so the interaction between the
// completion condition and the quiet-based conditions polled after it in the
// same tick is what is exercised.

const (
	osc133D = "\x1b]133;D;0\x07"
	osc133A = "\x1b]133;A\x07"
	osc133C = "\x1b]133;C\x07"
)

// heldTerm writes a hooks-mode bash terminal on the fake builtin endpoint
// whose journal holds raw (backdated past every quiet threshold) and, when
// pending is set, a cmd_start at the end of the "$ " prompt that no cmd_end
// closes — a command whose finish no run or wait has reported.
func heldTerm(t *testing.T, root, name, raw string, pending bool) {
	t.Helper()
	termAt(t, root, name, "/bin/bash", raw, pending)
}

// termAt is heldTerm for any shell; "" is a program terminal (new --cmd).
func termAt(t *testing.T, root, name, shell, raw string, pending bool) {
	t.Helper()
	dir := filepath.Join(state.SocketDirFor(root, mux.BackendBuiltin, "pmx-fake"), name)
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(core.Meta{Name: name, PaneID: "%" + name, Shell: shell,
		Mode: core.ModeHooks, Socket: "pmx-fake"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.RawPath(), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if pending {
		if err := j.AppendEvent(core.Event{Type: core.EvCmdStart, CmdID: 1, Offset: 2,
			Text: "sleep 0.5; echo late", TS: time.Now().Add(-time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(j.RawPath(), old, old); err != nil {
		t.Fatal(err)
	}
}

// heldCtx is a JSON ctx on the fake builtin endpoint with one live pane per
// name.
func heldCtx(t *testing.T, root string, names ...string) (*Ctx, *bytes.Buffer) {
	t.Helper()
	var panes []mux.PaneInfo
	for _, n := range names {
		panes = append(panes, mux.PaneInfo{PaneID: "%" + n, Window: n, Name: n})
	}
	var buf bytes.Buffer
	return &Ctx{Mux: &fakeBuiltin{panes: panes}, JSON: true, StateDir: root, Stdout: &buf}, &buf
}

// finished is a command that ended while nobody was listening: bash 3.2's
// shape (no C before the D), then the next prompt.
const finishedNoC = "$ sleep 0.5; echo late\r\nlate\r\n" + osc133D + osc133A + "$ "

// finishedWithC is the same command as zsh or a newer bash writes it.
const finishedWithC = "$ sleep 0.5; echo late\r\n" + osc133C + "late\r\n" + osc133D + osc133A + "$ "

// idlePrompt is a shell sitting at its prompt with nothing pending.
const idlePrompt = "$ " + osc133A + "$ "

// TestWaitDoneIdleReportsAHeldCompletion is the bug: wait --done --idle on a
// terminal whose unreported command finished with a C-less D, quiet for longer
// than --idle. The idle check in the first poll used to see the quiet prompt
// and answer "idle" while the D sat in its grace window, so the completion the
// caller asked for was hidden (and still pending for the next wait). With a C
// (zsh) the same wait has always said "done".
func TestWaitDoneIdleReportsAHeldCompletion(t *testing.T) {
	for _, tc := range []struct{ shell, raw string }{
		{"no C (bash 3.2)", finishedNoC},
		{"with C (zsh)", finishedWithC},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			root := t.TempDir()
			heldTerm(t, root, "t1", tc.raw, true)
			c, buf := heldCtx(t, root, "t1")
			if rc := c.cmdWait([]string{"t1", "--done", "--idle", "800", "--timeout", "3s"}); rc != 0 {
				t.Fatalf("rc = %d: %s", rc, buf.String())
			}
			env := decode(t, buf)
			if env.Status != "done" || env.ExitCode == nil || *env.ExitCode != 0 || !strings.Contains(env.Output, "late") {
				t.Fatalf("envelope = %+v, want done exit 0 with the command's output", env)
			}
		})
	}
}

// TestWaitHeldCompletionBeatsOtherQuietVerdicts: every verdict inferred from
// the terminal being quiet waits for a held completion to be decided — the
// screen holding still (--stable), and the idle verdict of another terminal in
// the same wait that is polled after the one holding the D. On zsh the D is
// accepted in the poll that reads it, so neither ever got the chance.
func TestWaitHeldCompletionBeatsOtherQuietVerdicts(t *testing.T) {
	t.Run("stable", func(t *testing.T) {
		root := t.TempDir()
		heldTerm(t, root, "t1", finishedNoC, true)
		c, buf := heldCtx(t, root, "t1")
		if rc := c.cmdWait([]string{"t1", "--done", "--stable", "20", "--timeout", "3s"}); rc != 0 {
			t.Fatalf("rc = %d: %s", rc, buf.String())
		}
		if env := decode(t, buf); env.Status != "done" {
			t.Fatalf("status = %q (%+v), want done", env.Status, env)
		}
	})
	t.Run("another terminal's idle", func(t *testing.T) {
		root := t.TempDir()
		heldTerm(t, root, "t1", finishedNoC, true)
		heldTerm(t, root, "t2", idlePrompt, false)
		c, buf := heldCtx(t, root, "t1", "t2")
		if rc := c.cmdWait([]string{"t1,t2", "--done", "--idle", "800", "--timeout", "3s"}); rc != 0 {
			t.Fatalf("rc = %d: %s", rc, buf.String())
		}
		if env := decode(t, buf); env.Status != "done" || env.Terminal != "t1" {
			t.Fatalf("status = %q on %q (%+v), want done on t1", env.Status, env.Terminal, env)
		}
	})
}

// TestWaitIdleStaysPromptWithNothingHeld: the hold costs a wait nothing when
// there is no completion to hold. A shell idle at its prompt with nothing
// pending answers --done --idle with idle on the first poll, as before.
func TestWaitIdleStaysPromptWithNothingHeld(t *testing.T) {
	root := t.TempDir()
	heldTerm(t, root, "t1", idlePrompt, false)
	c, buf := heldCtx(t, root, "t1")
	start := time.Now()
	if rc := c.cmdWait([]string{"t1", "--done", "--idle", "800", "--timeout", "3s"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	took := time.Since(start)
	if env := decode(t, buf); env.Status != "idle" {
		t.Fatalf("status = %q (%+v), want idle", env.Status, env)
	}
	if took > time.Second { // the first poll; generous for a loaded machine
		t.Fatalf("idle took %s, want it at once (no hold applies)", took)
	}
}

// TestWaitDeadlineTakesAHeldCompletion: a deadline shorter than the grace
// must not turn a completion already read into a timeout that leaves it
// pending — run's correlated wait accepts a held D at its deadline too.
func TestWaitDeadlineTakesAHeldCompletion(t *testing.T) {
	root := t.TempDir()
	heldTerm(t, root, "t1", finishedNoC, true)
	c, buf := heldCtx(t, root, "t1")
	if rc := c.cmdWait([]string{"t1", "--done", "--timeout", "1ms"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	if env := decode(t, buf); env.Status != "done" {
		t.Fatalf("status = %q (%+v), want done", env.Status, env)
	}
}
