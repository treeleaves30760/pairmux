//go:build integration

package integration

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/output"
)

// A coding agent driven in a tall terminal (new --size 160x200): peek
// --screen folds the empty middle of its screen, tells how to reach what
// scrolled off a program on the alternate screen, and send --key WheelUp
// scrolls such a program back with a wheel event in its own mouse encoding.

// mouseProgram switches to the alternate screen, turns on mouse reports with
// SGR encoding, draws a line at the top and one at the bottom with blank rows
// between, then prints in hex the first 12 bytes it receives (one SGR wheel
// event at the centre of a 100x30 screen is exactly that long).
const mouseProgram = `printf '\033[?1049h\033[?1000h\033[?1006h\033[H'; echo top; printf '\033[25;1H'; echo bottom; ` +
	`stty raw -echo; b=$(dd bs=1 count=12 2>/dev/null | od -An -tx1 | tr -s ' \n' '  '); ` +
	`printf '\033[27;1Hgot%s\r\n' "$b"; sleep 60`

func TestTallScreenWheelAndFold(t *testing.T) {
	unixPrograms(t)
	e := newEnv(t, "")
	if env, code := pmx(t, e, "new", "--name", "agent", "--size", "100x30", "--", "/bin/sh", "-c", mouseProgram); code != 0 {
		t.Fatalf("new: code=%d env=%+v", code, env)
	}
	var env output.Envelope
	deadline := time.Now().Add(10 * time.Second)
	for {
		env = pmx1(t, e, "peek", "agent", "--screen")
		if strings.Contains(env.Output, "bottom") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen never drawn: %q", env.Output)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if want := "top\n… 23 blank rows …\nbottom"; env.Output != want {
		t.Fatalf("peek --screen output %q, want %q", env.Output, want)
	}
	if !containsSubstring(env.Next, "pairmux send agent --key WheelUp") {
		t.Fatalf("no wheel hint for a mouse program on the alternate screen: %q", env.Next)
	}

	if env, code := pmx(t, e, "send", "agent", "--key", "WheelUp"); code != 0 {
		t.Fatalf("send --key WheelUp: code=%d env=%+v", code, env)
	}
	// ESC [ < 6 4 ; 5 0 ; 1 5 M
	want := "got 1b 5b 3c 36 34 3b 35 30 3b 31 35 4d"
	waitScreenContains(t, e, "agent", want)

	// A program with no mouse reports would read the event as typed text.
	if env, code := pmx(t, e, "new", "--name", "plain", "--", "/bin/sh", "-c", "sleep 60"); code != 0 {
		t.Fatalf("new plain: code=%d env=%+v", code, env)
	}
	env, code := pmx(t, e, "send", "plain", "--key", "Enter", "--key", "WheelDown")
	if code == 0 || env.Error == nil || env.Error.Code != output.CodeBadArgs || !strings.Contains(env.Error.Hint, "--key PPage") {
		t.Fatalf("WheelDown without mouse reports: code=%d env=%+v", code, env)
	}
}

func containsSubstring(lines []string, want string) bool {
	for _, l := range lines {
		if strings.Contains(l, want) {
			return true
		}
	}
	return false
}

func waitScreenContains(t *testing.T, e tenv, name, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		env := pmx1(t, e, "peek", name, "--screen")
		if strings.Contains(env.Output, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen of %s never showed %q: %q", name, want, env.Output)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestTmuxSizeSurvivesKilledClient: on tmux a terminal's own size comes back
// after a human's client goes away without detaching (its process killed),
// each sized window keeps its own size, and kill removes the window's detach
// hook entry.
func TestTmuxSizeSurvivesKilledClient(t *testing.T) {
	requireTmuxBackend(t)
	unixPrograms(t)
	e := newEnv(t, "")
	for _, sz := range []struct{ name, size string }{{"tall", "140x200"}, {"wide", "180x40"}} {
		args := append([]string{"new", "--name", sz.name, "--size", sz.size, "--"}, sizeReporter...)
		if env, code := pmx(t, e, args...); code != 0 {
			t.Fatalf("new %s: code=%d env=%+v", sz.name, code, env)
		}
	}
	waitPeekContains(t, e, "tall", "size 200 140", 5*time.Second)
	waitPeekContains(t, e, "wide", "size 40 180", 5*time.Second)

	tmuxCmd := func(socket string, args ...string) *exec.Cmd {
		cmd := exec.Command("tmux", append([]string{"-L", socket}, args...)...)
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		for _, k := range []string{"TMUX", "TMUX_PANE"} {
			cmd.Env = append(cmd.Env, k+"=")
		}
		if e.tmuxTmp != "" {
			cmd.Env = append(cmd.Env, "TMUX_TMPDIR="+e.tmuxTmp)
		}
		return cmd
	}
	if out, err := tmuxCmd(e.socket, "select-window", "-t", "pairmux:tall").CombinedOutput(); err != nil {
		t.Fatalf("select-window: %v %s", err, out)
	}
	// The human: a client of e's server, running in a 100x30 pane of a second
	// tmux server, which is then killed without detaching.
	outer := e.socket + "-outer"
	attach := "unset TMUX TMUX_PANE; exec tmux -L " + e.socket + " attach -t pairmux"
	if out, err := tmuxCmd(outer, "new-session", "-d", "-x", "100", "-y", "30", attach).CombinedOutput(); err != nil {
		t.Fatalf("outer tmux: %v %s", err, out)
	}
	killOuter := func() { _ = tmuxCmd(outer, "kill-server").Run() }
	t.Cleanup(killOuter)
	waitRowSize := func(name string, cols, rows int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			r := lsRow(t, e, name)
			if r.Cols == cols && (rows < 0 || r.Rows == rows) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s is %dx%d, want %dx%d", name, r.Cols, r.Rows, cols, rows)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitRowSize("tall", 100, -1) // the client's width (its height loses status lines)
	killOuter()
	waitRowSize("tall", 140, 200)
	waitRowSize("wide", 180, 40)
	waitPeekContains(t, e, "tall", "size 200 140", 5*time.Second)

	hooks := func() string {
		out, _ := tmuxCmd(e.socket, "show-hooks", "-t", "pairmux", "client-detached").CombinedOutput()
		return string(out)
	}
	if h := hooks(); strings.Count(h, "client-detached[") != 2 {
		t.Fatalf("want one detach hook entry per sized window, got %q", h)
	}
	if env, code := pmx(t, e, "kill", "tall"); code != 0 {
		t.Fatalf("kill: code=%d env=%+v", code, env)
	}
	if h := hooks(); strings.Count(h, "client-detached[") != 1 || strings.Contains(h, "-x 140") {
		t.Fatalf("kill left the hook entry: %q", h)
	}
}
