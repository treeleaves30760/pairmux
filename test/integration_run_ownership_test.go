//go:build integration

// Which command an output belongs to: run's cmd_id, E_BUSY naming the command
// that holds the terminal, wait --done --cmd and log --cmd. Shares the harness
// (TestMain, pmx, newEnv, ...) with the other files.
package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gateCmd is a shell command that blocks until the file gate exists, then runs
// rest. The test decides when a command may finish, so no assertion depends on
// how fast the machine is.
func gateCmd(gate, rest string) string {
	return fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.1; done; %s", gate, rest)
}

func release(t *testing.T, gate string) {
	t.Helper()
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// appendRawEvents writes event lines straight into a terminal's index.jsonl,
// to stage journals the CLI itself would not produce (a lost cmd_end).
func appendRawEvents(t *testing.T, e tenv, name string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(terminalStatePath(e, name), "index.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

// TestRunOwnershipByCmdID: command A times out and later prints the very words
// command B prints. Nothing is matched by text: the ids tell them apart. Each
// prints a token of its own after the shared words so the replays can be told
// apart here.
func TestRunOwnershipByCmdID(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")
	gate := filepath.Join(t.TempDir(), "gate")

	a, code := pmx(t, e, "run", "t1", gateCmd(gate, "echo passed A-7f3; sh -c 'exit 3'"), "--timeout", "1s")
	if code != 0 || a.Status != "running" || a.CmdID < 1 {
		t.Fatalf("run A: code=%d env=%+v, want running with a cmd_id", code, a)
	}
	idA := a.CmdID

	busy, code := pmx(t, e, "run", "t1", "echo passed B-9c1", "--timeout", "5s")
	if code == 0 || busy.Error == nil || busy.Error.Code != "E_BUSY" {
		t.Fatalf("second run: code=%d env=%+v, want E_BUSY", code, busy)
	}
	if busy.CmdID != idA || !strings.Contains(busy.Error.Message, fmt.Sprintf("(cmd %d)", idA)) ||
		!strings.HasPrefix(busy.Error.Message, "a command is still running") {
		t.Fatalf("E_BUSY names command %d? cmd_id=%d message=%q", idA, busy.CmdID, busy.Error.Message)
	}
	if strings.Contains(busy.Error.Message, "A-7f3") || strings.Contains(busy.Error.Message, "gate") {
		t.Fatalf("E_BUSY message quotes the command: %q", busy.Error.Message)
	}
	if !nextContains(busy.Next, fmt.Sprintf("wait t1 --done --cmd %d", idA)) {
		t.Fatalf("E_BUSY next = %v, want the wait --done --cmd hint", busy.Next)
	}

	release(t, gate)
	doneA, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(idA), "--timeout", "60s")
	if code != 0 || doneA.Status != "done" || doneA.CmdID != idA ||
		doneA.ExitCode == nil || *doneA.ExitCode != 3 || !strings.Contains(doneA.Output, "passed A-7f3") {
		t.Fatalf("wait --done --cmd A: code=%d env=%+v", code, doneA)
	}

	b, code := pmx(t, e, "run", "t1", "echo passed B-9c1", "--timeout", "30s")
	if code != 0 || b.Status != "done" || b.ExitCode == nil || *b.ExitCode != 0 || !strings.Contains(b.Output, "passed B-9c1") {
		t.Fatalf("run B: code=%d env=%+v", code, b)
	}
	if b.CmdID == 0 || b.CmdID == idA {
		t.Fatalf("run B cmd_id = %d, want an id other than A's %d", b.CmdID, idA)
	}

	// Asked again after B ran, A's answer is still A's, and B's is B's.
	again, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(idA), "--timeout", "30s")
	if code != 0 || again.Status != "done" || again.CmdID != idA || again.ExitCode == nil || *again.ExitCode != 3 {
		t.Fatalf("wait --done --cmd A again: code=%d env=%+v, want A's exit 3", code, again)
	}
	if !strings.Contains(again.Output, "A-7f3") || strings.Contains(again.Output, "B-9c1") {
		t.Fatalf("A's replay = %q, want A's token and not B's", again.Output)
	}
	gotB, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(b.CmdID), "--timeout", "30s")
	if code != 0 || gotB.CmdID != b.CmdID || gotB.ExitCode == nil || *gotB.ExitCode != 0 {
		t.Fatalf("wait --done --cmd B: code=%d env=%+v", code, gotB)
	}
	if !strings.Contains(gotB.Output, "B-9c1") || strings.Contains(gotB.Output, "A-7f3") {
		t.Fatalf("B's replay = %q, want B's token and not A's", gotB.Output)
	}

	// log --cmd: A's end was recorded by the wait above, so its exit code shows.
	l, code := pmx(t, e, "log", "t1", "--cmd", fmt.Sprint(idA))
	if code != 0 || l.Status != "ok" || l.CmdID != idA || l.ExitCode == nil || *l.ExitCode != 3 ||
		!strings.Contains(l.Output, "A-7f3") || strings.Contains(l.Output, "B-9c1") {
		t.Fatalf("log --cmd A: code=%d env=%+v", code, l)
	}
}

// TestWaitCmdLeavesPendingCommandAlone: asking for an ended command's result
// neither consumes nor disturbs the command that is running now.
func TestWaitCmdLeavesPendingCommandAlone(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")
	gate := filepath.Join(t.TempDir(), "gate")

	a, _ := pmx(t, e, "run", "t1", "echo first", "--timeout", "30s")
	if a.Status != "done" || a.CmdID == 0 {
		t.Fatalf("run A: %+v", a)
	}
	c, _ := pmx(t, e, "run", "t1", gateCmd(gate, "echo second"), "--timeout", "1s")
	if c.Status != "running" || c.CmdID == 0 {
		t.Fatalf("run C: %+v", c)
	}

	// C still holds the terminal (its gate is closed) while A is answered.
	got, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(a.CmdID), "--timeout", "30s")
	if code != 0 || got.CmdID != a.CmdID || got.Status != "done" || !strings.Contains(got.Output, "first") {
		t.Fatalf("wait --cmd A: code=%d env=%+v", code, got)
	}
	if env, _ := pmx(t, e, "log", "t1", "--cmd", fmt.Sprint(c.CmdID)); env.Status != "ok" || env.ExitCode != nil {
		t.Fatalf("log --cmd C while running: %+v", env)
	}
	busy, _ := pmx(t, e, "run", "t1", "echo x", "--timeout", "5s")
	if busy.Error == nil || busy.Error.Code != "E_BUSY" || busy.CmdID != c.CmdID {
		t.Fatalf("run while C pends: %+v, want E_BUSY naming %d", busy, c.CmdID)
	}
	release(t, gate)
	doneC, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(c.CmdID), "--timeout", "60s")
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
	if r, _ := pmx(t, e, "run", "t1", "true", "--timeout", "30s"); r.Status != "done" {
		t.Fatalf("run: %+v", r)
	}

	env, code := pmx(t, e, "wait", "t1", "--done", "--cmd", "99")
	if code == 0 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" || !strings.Contains(env.Error.Message, "no command 99") {
		t.Fatalf("unknown id: code=%d env=%+v", code, env)
	}
	for _, args := range [][]string{
		{"wait", "t1", "--cmd", "1"},
		{"wait", "t1", "--done", "--cmd", "x"},
		{"wait", "t1", "--done", "--cmd", "1", "--all"},
		{"wait", "t1", "--done", "--cmd", "1", "--until", "x"},
		{"wait", "t1", "--done", "--cmd", "1", "--idle", "500"},
		{"wait", "t1,t2", "--done", "--cmd", "1"},
	} {
		env, code = pmx(t, e, args...)
		if code != 2 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" {
			t.Fatalf("%v: code=%d env=%+v, want usage error (exit 2)", args, code, env)
		}
	}
}

// TestWaitCmdRefusesRecordsItCannotTrust: a command whose end was lost, or
// whose cmd_end lacks an exit code or a usable offset, is refused rather than
// answered with a guess (the next command's output, an exit code of 0).
func TestWaitCmdRefusesRecordsItCannotTrust(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")
	if r, _ := pmx(t, e, "run", "t1", "echo real", "--timeout", "30s"); r.Status != "done" {
		t.Fatalf("run: %+v", r)
	}
	appendRawEvents(t, e, "t1",
		// 51: end lost, and 52 started after it (52 itself ended properly).
		`{"ts":"2026-12-30T10:00:00Z","type":"cmd_start","cmd_id":51,"offset":10,"text":"lost"}`,
		`{"ts":"2026-12-30T10:00:01Z","type":"cmd_start","cmd_id":52,"offset":20,"text":"later"}`,
		`{"ts":"2026-12-30T10:00:02Z","type":"cmd_end","cmd_id":52,"offset":30,"exit_code":0}`,
		// 53: end without an exit code. 54: end offset before the start.
		`{"ts":"2026-12-30T10:00:03Z","type":"cmd_start","cmd_id":53,"offset":40,"text":"noexit"}`,
		`{"ts":"2026-12-30T10:00:04Z","type":"cmd_end","cmd_id":53,"offset":45}`,
		`{"ts":"2026-12-30T10:00:05Z","type":"cmd_start","cmd_id":54,"offset":50,"text":"backwards"}`,
		`{"ts":"2026-12-30T10:00:06Z","type":"cmd_end","cmd_id":54,"offset":5,"exit_code":0}`,
	)
	for id, want := range map[int]string{
		51: "no recorded result: a later command was started after it",
		53: "no usable recorded result",
		54: "no usable recorded result",
	} {
		env, code := pmx(t, e, "wait", "t1", "--done", "--cmd", fmt.Sprint(id), "--timeout", "5s")
		if code == 0 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" || !strings.Contains(env.Error.Message, want) {
			t.Fatalf("--cmd %d: code=%d env=%+v, want E_BAD_ARGS containing %q", id, code, env, want)
		}
		if env.Output != "" || env.ExitCode != nil {
			t.Fatalf("--cmd %d answered anyway: %+v", id, env)
		}
		if !nextContains(env.Next, fmt.Sprintf("log t1 --cmd %d", id)) {
			t.Fatalf("--cmd %d next = %v", id, env.Next)
		}
	}
}
