//go:build integration && !windows

package integration

import (
	"strings"
	"syscall"
	"testing"
)

// TestProgramExitStatus: once the program is gone, peek and ls report dead
// with how it ended — its exit code, or the signal a host sent to the pid new
// reported — never "running" and never an error on the way; and the record
// outlives the built-in server. tmux reports dead with no exit (documented).
func TestProgramExitStatus(t *testing.T) {
	unixPrograms(t)
	e := newEnv(t, "")
	if env, code := pmx(t, e, "new", "--name", "coded", "--", "/bin/sh", "-c", "sleep 2; exit 3"); code != 0 || env.Pid == 0 {
		t.Fatalf("new: code=%d env=%+v", code, env)
	}
	coded := waitDead(t, e, "coded")

	env, code := pmx(t, e, "new", "--name", "hup", "--", "/bin/sleep", "60")
	if code != 0 || env.Pid == 0 {
		t.Fatalf("new: code=%d env=%+v", code, env)
	}
	if row := lsRow(t, e, "hup"); row.Pid != env.Pid || row.Exit != nil {
		t.Fatalf("ls row of a live program = %+v, want pid %d", row, env.Pid)
	}
	if err := syscall.Kill(env.Pid, syscall.SIGHUP); err != nil {
		t.Fatalf("kill -HUP %d: %v", env.Pid, err)
	}
	hup := waitDead(t, e, "hup")

	if !builtinIT() {
		if coded.Exit != nil || hup.Exit != nil {
			t.Fatalf("tmux reported an exit: %+v %+v (the deviation exit-record is gone: update the docs)", coded.Exit, hup.Exit)
		}
		return
	}
	if coded.Exit.Code == nil || *coded.Exit.Code != 3 || coded.Exit.Signal != "" {
		t.Fatalf("exit = %+v, want code 3", coded.Exit)
	}
	if hup.Exit.Signal != "HUP" || hup.Exit.Code != nil {
		t.Fatalf("exit = %+v, want signal HUP", hup.Exit)
	}
	if row := lsRow(t, e, "hup"); row.Status != "dead" || row.Exit == nil || row.Exit.Signal != "HUP" || row.Pid != 0 {
		t.Fatalf("ls row = %+v", row)
	}

	// The record outlives the server.
	restore := withRuntimeRoot(e)
	err := builtinClient(e).KillServer()
	restore()
	if err != nil {
		t.Fatal(err)
	}
	if serverRunning(e) {
		t.Fatal("the server is still running")
	}
	for _, name := range []string{"coded", "hup"} {
		env, code := pmx(t, e, "peek", name)
		if code != 0 || env.Status != "dead" || env.Exit == nil {
			t.Fatalf("peek %s after the server exited: code=%d env=%+v", name, code, env)
		}
	}
	human := humanPeek(t, e, "hup")
	if !strings.HasPrefix(human, "dead  terminal=hup  mode=sentinel  signal=HUP") {
		t.Fatalf("human peek = %q", human)
	}
}
