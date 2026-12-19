//go:build integration && !windows

package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/rundir"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// killServerEnv is an endpoint with a runtime root of its own (short, for
// socket paths), so its server's files can be listed.
func killServerEnv(t *testing.T) tenv {
	t.Helper()
	e := newEnv(t, bashShell)
	root, err := os.MkdirTemp("/tmp", "pmx-ks-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	e.tmuxTmp = root
	return e
}

// serverFiles lists what is left on disk of socket's server: the built-in
// server's socket, lock, log and start lock, or the tmux socket.
func serverFiles(t *testing.T, e tenv, socket string) []string {
	t.Helper()
	var dir, prefix string
	if builtinIT() {
		restore := withRuntimeRoot(e)
		d, err := rundir.Verify()
		restore()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		dir, prefix = d, socket+"."
	} else {
		dir, prefix = filepath.Join(e.tmuxTmp, "tmux-"+strconv.Itoa(os.Getuid())), socket
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, en := range entries {
		if builtinIT() && strings.HasPrefix(en.Name(), prefix) || !builtinIT() && en.Name() == prefix {
			out = append(out, en.Name())
		}
	}
	return out
}

// serverPID is the pid of socket's running server.
func serverPID(t *testing.T, e tenv, socket string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if builtinIT() {
		restore := withRuntimeRoot(e)
		defer restore()
		e.socket = socket
		pid, err := builtinClient(e).ServerPID()
		if err != nil {
			t.Fatalf("server pid of %s: %v", socket, err)
		}
		return pid
	}
	e.socket = socket
	out, err := cleanupTmux(ctx, e, "display", "-p", "-t", "pairmux", "#{pid}")
	if err != nil {
		t.Fatalf("tmux server pid of %s: %v: %s", socket, err, out)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func processExists(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// TestKillAllServer: kill --all --server kills every terminal and the nested
// layers they drive, stops the endpoint's server, and returns only once it is
// gone — no server process and (built-in) no socket, lock or log; (tmux) no
// socket — checked the moment the command returns. A second call succeeds
// with nothing to stop, and a following new starts a fresh server.
func TestKillAllServer(t *testing.T) {
	e := killServerEnv(t)
	pmx1(t, e, "new", "--name", "a")
	pmx1(t, e, "new", "--name", "b")
	child := state.ChildSocket(e.socket, "a")
	if env, code := pmx(t, e, "run", "a", binPath+" --json new --name sub", "--timeout", "60s"); code != 0 || !strings.Contains(env.Output, `"created"`) {
		t.Fatalf("a could not create sub: code=%d env=%+v", code, env)
	}
	pid := serverPID(t, e, e.socket)
	childPID := serverPID(t, e, child)
	if files := serverFiles(t, e, e.socket); len(files) == 0 {
		t.Fatalf("no server files found before the kill: the test looks in the wrong place")
	}

	env, code := pmx(t, e, "kill", "--all", "--server")
	if code != 0 || !env.OK || env.Status != "killed" || env.Server != "stopped" || env.Output != "a\nb" {
		t.Fatalf("kill --all --server: code=%d env=%+v", code, env)
	}
	next := strings.Join(env.Next, "\n")
	if !strings.Contains(next, "stopped") || !strings.Contains(next, "nested layer") || !strings.Contains(next, "journals retained") {
		t.Fatalf("next = %q", env.Next)
	}
	// Immediately: nothing of either server is left.
	for _, s := range []struct {
		socket string
		pid    int
	}{{e.socket, pid}, {child, childPID}} {
		if processExists(s.pid) {
			t.Errorf("server of %s (pid %d) still running when kill returned", s.socket, s.pid)
		}
		if files := serverFiles(t, e, s.socket); len(files) != 0 {
			t.Errorf("server files of %s left when kill returned: %v", s.socket, files)
		}
	}
	if _, err := os.Stat(filepath.Join(endpointDir(e), "a")); err != nil {
		t.Errorf("journal of a not retained: %v", err)
	}

	again, code := pmx(t, e, "kill", "--all", "--server")
	if code != 0 || !again.OK || again.Server != "not_running" || again.Output != "" {
		t.Fatalf("second kill --all --server: code=%d env=%+v", code, again)
	}

	pmx1(t, e, "new", "--name", "c")
	if fresh := serverPID(t, e, e.socket); fresh == pid {
		t.Fatalf("new reused the stopped server's pid %d", pid)
	}
	if env := pmx1(t, e, "peek", "c"); env.Status != "idle" && env.Status != "running" {
		t.Fatalf("peek c on the fresh server: %+v", env)
	}
	if env := pmx1(t, e, "kill", "--all", "--server"); env.Server != "stopped" || env.Output != "c" {
		t.Fatalf("kill on the fresh server: %+v", env)
	}
	if files := serverFiles(t, e, e.socket); len(files) != 0 {
		t.Fatalf("server files left after the fresh server was stopped: %v", files)
	}
}

// TestKillAllServerUsage: --server goes with --all only, and a misuse kills
// nothing.
func TestKillAllServerUsage(t *testing.T) {
	e := killServerEnv(t)
	pmx1(t, e, "new", "--name", "a")
	for _, args := range [][]string{{"kill", "--server"}, {"kill", "a", "--server"}} {
		env, code := pmx(t, e, args...)
		if code != 2 || env.Error == nil || env.Error.Code != output.CodeBadArgs {
			t.Fatalf("%v: code=%d env=%+v", args, code, env)
		}
	}
	if env := pmx1(t, e, "peek", "a"); env.Status == "dead" {
		t.Fatalf("a usage error killed a: %+v", env)
	}
	pmx1(t, e, "kill", "--all", "--server")
}

// TestKillAllServerRefusesForeignTmuxWindows: on tmux, a server holding a
// window a human opened in pairmux's session, or a session of its own, is
// not stopped and nothing is killed; once those are closed, it is.
func TestKillAllServerRefusesForeignTmuxWindows(t *testing.T) {
	requireTmuxBackend(t)
	e := killServerEnv(t)
	pmx1(t, e, "new", "--name", "a")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tmux := func(args ...string) {
		t.Helper()
		if out, err := cleanupTmux(ctx, e, args...); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
	for _, foreign := range []struct {
		open, close []string
		label       string
	}{
		{[]string{"new-window", "-d", "-t", "pairmux", "-n", "human"}, []string{"kill-window", "-t", "pairmux:human"}, "(human)"},
		{[]string{"new-session", "-d", "-s", "work"}, []string{"kill-session", "-t", "work"}, "work:"},
	} {
		tmux(foreign.open...)
		env, code := pmx(t, e, "kill", "--all", "--server")
		if code != 1 || env.Error == nil || env.Error.Code != output.CodeBusy ||
			!strings.Contains(env.Error.Message, foreign.label) || !strings.Contains(env.Error.Message, "nothing was killed") {
			t.Fatalf("%v: code=%d env=%+v", foreign.open, code, env)
		}
		if len(env.Next) == 0 || !strings.HasPrefix(env.Next[0], "pairmux kill --all ") {
			t.Fatalf("%v: next = %q", foreign.open, env.Next)
		}
		if peek := pmx1(t, e, "peek", "a"); peek.Status == "dead" {
			t.Fatalf("%v: refused, yet a was killed: %+v", foreign.open, peek)
		}
		tmux(foreign.close...)
	}
	pid := serverPID(t, e, e.socket)
	env, code := pmx(t, e, "kill", "--all", "--server")
	if code != 0 || env.Server != "stopped" || env.Output != "a" {
		t.Fatalf("kill once the foreign windows are closed: code=%d env=%+v", code, env)
	}
	if processExists(pid) {
		t.Errorf("tmux server (pid %d) still running", pid)
	}
	if files := serverFiles(t, e, e.socket); len(files) != 0 {
		t.Errorf("tmux socket left: %v", files)
	}
}

func TestBuiltinCrashLogOnRestart(t *testing.T) {
	if !builtinIT() {
		t.Skip("built-in server files")
	}
	e := killServerEnv(t)
	restore := withRuntimeRoot(e)
	dir, err := rundir.Ensure()
	restore()
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(dir, e.socket)
	if err := os.WriteFile(base+".log", []byte("previous crash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pmx1(t, e, "new", "--name", "t1")
	if fi, err := os.Stat(base + ".sock"); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("server socket: %v, %v", fi, err)
	}
	doctor, code := pmx(t, e, "doctor")
	if code != 0 || doctor.ServerLogs == nil || doctor.ServerLogs.Current != base+".log" || doctor.ServerLogs.Previous != base+".log.1" {
		t.Fatalf("server logs: %+v", doctor)
	}
	pmx1(t, e, "kill", "--all", "--server")
	if b, err := os.ReadFile(base + ".log.1"); err != nil || string(b) != "previous crash\n" {
		t.Fatalf("crash log after clean shutdown: %q, %v", b, err)
	}
}
