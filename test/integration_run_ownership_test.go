//go:build integration

// Which command an output belongs to: run's cmd_id, E_BUSY naming the command
// that holds the terminal, wait --done --cmd and log --cmd. Shares the harness
// (TestMain, pmx, newEnv, ...) with the other files.
package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestRunOwnershipByCmdID: command A times out and later prints the very text
// command B prints. Nothing is matched by text: the ids tell them apart.
func TestRunOwnershipByCmdID(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	a, code := pmx(t, e, "run", "t1", "sleep 3; echo passed; sh -c 'exit 3'", "--timeout", "500ms")
	if code != 0 || a.Status != "running" || a.CmdID < 1 {
		t.Fatalf("run A: code=%d env=%+v, want running with a cmd_id", code, a)
	}
	idA := a.CmdID

	busy, code := pmx(t, e, "run", "t1", "echo passed", "--timeout", "5s")
	if code == 0 || busy.Error == nil || busy.Error.Code != "E_BUSY" {
		t.Fatalf("second run: code=%d env=%+v, want E_BUSY", code, busy)
	}
	if busy.CmdID != idA || !strings.Contains(busy.Error.Message, fmt.Sprintf("command %d ", idA)) {
		t.Fatalf("E_BUSY names command %d? cmd_id=%d message=%q", idA, busy.CmdID, busy.Error.Message)
	}
	if !nextContains(busy.Next, fmt.Sprintf("wait t1 --done --cmd %d", idA)) {
		t.Fatalf("E_BUSY next = %v, want the wait --done --cmd hint", busy.Next)
	}

	doneA, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(idA), "--timeout", "30s")
	if code != 0 || doneA.Status != "done" || doneA.CmdID != idA ||
		doneA.ExitCode == nil || *doneA.ExitCode != 3 || !strings.Contains(doneA.Output, "passed") {
		t.Fatalf("wait --done --cmd A: code=%d env=%+v", code, doneA)
	}

	b, code := pmx(t, e, "run", "t1", "echo passed", "--timeout", "10s")
	if code != 0 || b.Status != "done" || b.ExitCode == nil || *b.ExitCode != 0 || !strings.Contains(b.Output, "passed") {
		t.Fatalf("run B: code=%d env=%+v", code, b)
	}
	if b.CmdID == 0 || b.CmdID == idA {
		t.Fatalf("run B cmd_id = %d, want an id other than A's %d", b.CmdID, idA)
	}

	// Asked again after B ran, A's answer is still A's.
	again, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(idA), "--timeout", "10s")
	if code != 0 || again.Status != "done" || again.CmdID != idA || again.ExitCode == nil || *again.ExitCode != 3 {
		t.Fatalf("wait --done --cmd A again: code=%d env=%+v, want A's exit 3", code, again)
	}
	if !strings.Contains(again.Output, "passed") {
		t.Fatalf("A's output = %q", again.Output)
	}
	gotB, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(b.CmdID), "--timeout", "10s")
	if code != 0 || gotB.CmdID != b.CmdID || gotB.ExitCode == nil || *gotB.ExitCode != 0 {
		t.Fatalf("wait --done --cmd B: code=%d env=%+v", code, gotB)
	}

	l, code := pmx(t, e, "log", "t1", "--cmd", fmt.Sprint(idA))
	if code != 0 || l.Status != "done" || l.CmdID != idA || l.ExitCode == nil || *l.ExitCode != 3 || !strings.Contains(l.Output, "passed") {
		t.Fatalf("log --cmd A: code=%d env=%+v", code, l)
	}
}

// TestWaitCmdLeavesPendingCommandAlone: asking for an ended command's result
// neither consumes nor disturbs the command that is running now.
func TestWaitCmdLeavesPendingCommandAlone(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	a, _ := pmx(t, e, "run", "t1", "echo first", "--timeout", "10s")
	if a.Status != "done" || a.CmdID == 0 {
		t.Fatalf("run A: %+v", a)
	}
	c, _ := pmx(t, e, "run", "t1", "sleep 4; echo second", "--timeout", "300ms")
	if c.Status != "running" || c.CmdID == 0 {
		t.Fatalf("run C: %+v", c)
	}

	start := time.Now()
	got, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(a.CmdID), "--timeout", "30s")
	if code != 0 || got.CmdID != a.CmdID || got.Status != "done" || !strings.Contains(got.Output, "first") {
		t.Fatalf("wait --cmd A: code=%d env=%+v", code, got)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("an ended command's answer took %s; it must return at once", time.Since(start))
	}
	if env, _ := pmx(t, e, "log", "t1", "--cmd", fmt.Sprint(c.CmdID)); env.Status != "running" || env.ExitCode != nil {
		t.Fatalf("log --cmd C while running: %+v", env)
	}
	busy, _ := pmx(t, e, "run", "t1", "echo x", "--timeout", "5s")
	if busy.Error == nil || busy.Error.Code != "E_BUSY" || busy.CmdID != c.CmdID {
		t.Fatalf("run while C pends: %+v, want E_BUSY naming %d", busy, c.CmdID)
	}
	doneC, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(c.CmdID), "--timeout", "30s")
	if code != 0 || doneC.CmdID != c.CmdID || doneC.Status != "done" || !strings.Contains(doneC.Output, "second") {
		t.Fatalf("wait --cmd C: code=%d env=%+v", code, doneC)
	}
	// Plain wait --done keeps reporting once: C's completion was consumed above.
	if env, _ := pmx(t, e, "wait", "t1", "--done", "--timeout", "1s"); env.Status != "timeout" {
		t.Fatalf("plain wait --done after C was reported: %+v, want timeout", env)
	}
}

func TestWaitCmdUsageErrors(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")
	if r, _ := pmx(t, e, "run", "t1", "true", "--timeout", "10s"); r.Status != "done" {
		t.Fatalf("run: %+v", r)
	}

	env, code := pmx(t, e, "wait", "t1", "--done", "--cmd", "99")
	if code == 0 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" || !strings.Contains(env.Error.Message, "no command 99") {
		t.Fatalf("unknown id: code=%d env=%+v", code, env)
	}
	env, code = pmx(t, e, "wait", "t1", "--cmd", "1")
	if code != 2 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" {
		t.Fatalf("--cmd without --done: code=%d env=%+v, want usage error (2)", code, env)
	}
	env, code = pmx(t, e, "wait", "t1", "--done", "--cmd", "x")
	if code != 2 || env.Error == nil {
		t.Fatalf("bad id: code=%d env=%+v", code, env)
	}
}
