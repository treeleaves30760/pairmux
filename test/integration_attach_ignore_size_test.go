//go:build integration

package integration

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// hostSession is one named session of a host tmux (see hostTmux): a terminal
// window a person runs a pairmux command in, at a size the test controls.
type hostSession struct {
	h    *hostTmux
	name string
}

func (h *hostTmux) session(e tenv, name string, w, hgt int, argv ...string) *hostSession {
	h.t.Helper()
	env := []string{"env", "-u", "CLAUDECODE", "-u", "PAIRMUX_SCOPE", "-u", "PAIRMUX_NAME", "-u", "CODEX_SANDBOX", "-u", "TMUX",
		"PAIRMUX_STATE_DIR=" + e.state, "PAIRMUX_SOCKET=" + e.socket, "HOME=" + e.home, "PAIRMUX_BACKEND=" + itBackend}
	if e.tmuxTmp != "" {
		env = append(env, runtimeRootEnv(e)...)
	}
	cmd := strings.Join(append(env, argv...), " ") + "; echo AFTER-ATTACH; sleep 60"
	if out, err := h.run("new-session", "-d", "-s", name, "-x", strconv.Itoa(w), "-y", strconv.Itoa(hgt), cmd); err != nil {
		h.t.Fatalf("host new-session: %v\n%s", err, out)
	}
	return &hostSession{h: h, name: name}
}

func (s *hostSession) keys(k ...string) {
	if out, err := s.h.run(append([]string{"send-keys", "-t", s.name}, k...)...); err != nil {
		s.h.t.Fatalf("host send-keys: %v\n%s", err, out)
	}
}

func (s *hostSession) resize(w, hgt int) {
	if out, err := s.h.run("resize-window", "-t", s.name, "-x", strconv.Itoa(w), "-y", strconv.Itoa(hgt)); err != nil {
		s.h.t.Fatalf("host resize-window: %v\n%s", err, out)
	}
}

func (s *hostSession) screen() string {
	out, _ := s.h.run("capture-pane", "-p", "-t", s.name)
	return out
}

func (s *hostSession) waitScreen(what string, ok func(string) bool) string {
	s.h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var got string
	for time.Now().Before(deadline) {
		if got = s.screen(); ok(got) {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.h.t.Fatalf("host %s never showed %s; screen:\n%s", s.name, what, got)
	return ""
}

// holdSize asserts that the program keeps drawing for want for a while.
func holdSize(t *testing.T, e tenv, name, want string) {
	t.Helper()
	for range 6 {
		time.Sleep(100 * time.Millisecond)
		if got := progSize(t, e, name); got != want {
			t.Fatalf("%s drew for %s, want it to stay %s", name, got, want)
		}
	}
}

// An ignore-size attach never resizes the terminal — attaching, resizing its
// window and detaching, alone or next to a sizing attach — while the sizing
// attach's size still wins; it sees the screen clipped to its own window, and
// a resize by the sizing attach reaches it as a redraw.
func TestAttachIgnoreSize(t *testing.T) {
	if !haveTmux {
		t.Skip("tmux hosts the attached terminals")
	}
	e := newEnv(t, "/bin/sh")
	script := filepath.Join(t.TempDir(), "prog.sh")
	if err := os.WriteFile(script, []byte(sizeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if env, code := pmx(t, e, "new", "--name", "prog", "--cmd", "/bin/sh "+script); code != 0 {
		t.Fatalf("new prog: %+v", env)
	}
	dumpJournalOnFailure(t, e, "prog")
	h := newHost(t)
	waitSize(t, e, "prog", "220x50", h)

	// Alone, in a window narrower than the first line: clipped, and no resize.
	viewer := h.session(e, "viewer", 20, 10, binPath, "attach", "prog", "--ignore-size")
	if itBackend == mux.BackendTmux {
		// Deviation: tmux ignores an ignore-size client's size only while a
		// client without the flag is attached; alone, it sizes the window.
		waitSize(t, e, "prog", "20x9", h)
		viewer.resize(60, 20)
		waitSize(t, e, "prog", "60x19", h)
	} else {
		viewer.waitScreen("the clipped first line", func(s string) bool {
			return strings.HasPrefix(s, "PROG rows=50 cols=22\n")
		})
		holdSize(t, e, "prog", "220x50")
		viewer.resize(60, 20)
		viewer.waitScreen("the first line at the new width", func(s string) bool {
			return strings.HasPrefix(s, "PROG rows=50 cols=220\n")
		})
		holdSize(t, e, "prog", "220x50")
	}

	// A sizing attach takes the size; the viewer is redrawn for it.
	human := h.session(e, "human", 100, 30, binPath, "attach", "prog")
	full := "100x30"
	if itBackend == mux.BackendTmux {
		full = "100x29" // the host keeps a row for its status line
	}
	waitSize(t, e, "prog", full, h)
	viewer.waitScreen("the redraw after the resize", func(s string) bool {
		return strings.HasPrefix(s, "PROG rows="+strings.Split(full, "x")[1]+" cols=100\n")
	})
	viewer.resize(30, 8)
	holdSize(t, e, "prog", full)
	viewer.keys("C-b", "d")
	viewer.waitScreen("the end of the attach", func(s string) bool { return strings.Contains(s, "AFTER-ATTACH") })
	holdSize(t, e, "prog", full)

	// The sizing attach still follows its window.
	human.resize(90, 26)
	if itBackend == mux.BackendTmux {
		full = "90x25"
	} else {
		full = "90x26"
	}
	waitSize(t, e, "prog", full, h)

	// A viewer next to it, then the sizing attach leaves: the terminal gets
	// the size it has with nobody sizing it, as if the viewer were not there.
	viewer = h.session(e, "viewer2", 40, 12, binPath, "attach", "prog", "--ignore-size")
	viewer.waitScreen("the second viewer", func(s string) bool { return strings.HasPrefix(s, "PROG rows=") })
	holdSize(t, e, "prog", full)
	human.keys("C-b", "d")
	human.waitScreen("the end of the sizing attach", func(s string) bool { return strings.Contains(s, "AFTER-ATTACH") })
	if itBackend == mux.BackendBuiltin {
		waitSize(t, e, "prog", "220x50", h)
		viewer.waitScreen("the redraw at the default size", func(s string) bool {
			return strings.HasPrefix(s, "PROG rows=50 cols=220\n")
		})
	} else {
		waitSize(t, e, "prog", "40x11", h) // the deviation above: alone again
	}
	viewer.keys("C-b", "d")
	viewer.waitScreen("the end of the second viewer", func(s string) bool { return strings.Contains(s, "AFTER-ATTACH") })
	if itBackend == mux.BackendBuiltin {
		holdSize(t, e, "prog", "220x50")
	} else {
		holdSize(t, e, "prog", "40x11") // tmux keeps a window at its last client's size
	}
}

// attach --quiet prints nothing of pairmux's own when the attach ends; without
// it, the detach line is printed.
func TestAttachQuiet(t *testing.T) {
	if !haveTmux {
		t.Skip("tmux hosts the attached terminals")
	}
	e := newEnv(t, "/bin/sh")
	if env, code := pmx(t, e, "new", "--name", "q"); code != 0 {
		t.Fatalf("new: %+v", env)
	}
	h := newHost(t)
	for _, quiet := range []bool{false, true} {
		argv := []string{binPath, "attach", "q"}
		if quiet {
			argv = append(argv, "--quiet")
		}
		s := h.session(e, fmt.Sprint("quiet-", quiet), 80, 20, argv...)
		time.Sleep(500 * time.Millisecond)
		s.keys("C-b", "d")
		got := s.waitScreen("the end of the attach", func(s string) bool { return strings.Contains(s, "AFTER-ATTACH") })
		detached := strings.Contains(got, "[detached")
		if quiet && detached || !quiet && !detached {
			t.Errorf("quiet=%v: screen after the attach:\n%s", quiet, got)
		}
		if quiet && strings.TrimSpace(got) != "AFTER-ATTACH" {
			t.Errorf("--quiet printed something:\n%s", got)
		}
	}
}

// send --hex delivers exact bytes: the prefix key, a lone 0xff, a split UTF-8
// character, and 64 KiB of binary across several arguments.
func TestSendHexExactBytes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses stty and cat")
	}
	e := newEnv(t, "/bin/sh")
	out := filepath.Join(t.TempDir(), "received")
	cmd := fmt.Sprintf("/bin/sh -c 'stty raw -echo -iexten; printf READY; exec cat > %s'", out)
	if env, code := pmx(t, e, "new", "--name", "raw", "--cmd", cmd); code != 0 {
		t.Fatalf("new: %+v", env)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		env, _ := pmx(t, e, "peek", "raw", "--screen")
		if strings.Contains(env.Output, "READY") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("raw never got ready: %q", env.Output)
		}
		time.Sleep(50 * time.Millisecond)
	}
	big := make([]byte, 64<<10)
	for i := range big {
		big[i] = byte(i*31 + i/256)
	}
	var bigArgs []string
	for off := 0; off < len(big); off += 16 << 10 { // a Linux argument is at most 128 KiB
		bigArgs = append(bigArgs, hex.EncodeToString(big[off:off+16<<10]))
	}
	var want []byte
	for _, c := range []struct {
		args []string
		b    []byte
	}{
		{[]string{"02", "3a"}, []byte{0x02, 0x3a}},
		{[]string{"ff"}, []byte{0xff}},
		{[]string{"E4B8"}, []byte{0xe4, 0xb8}},
		{[]string{"ad0a0d", "1b5b41"}, []byte{0xad, 0x0a, 0x0d, 0x1b, '[', 'A'}},
		{bigArgs, big},
	} {
		env, code := pmx(t, e, append([]string{"send", "raw", "--hex"}, c.args...)...)
		if code != 0 || env.Status != "sent" {
			t.Fatalf("send --hex %.40q: %d %s", c.args, code, envelopeDump(env))
		}
		want = append(want, c.b...)
		deadline := time.Now().Add(10 * time.Second)
		var got []byte
		for {
			got, _ = os.ReadFile(out)
			if len(got) >= len(want) || time.Now().After(deadline) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		got, _ = os.ReadFile(out)
		if !bytes.Equal(got, want) {
			t.Fatalf("after --hex %.40q the program read %d bytes, want %d; first difference at %d",
				c.args, len(got), len(want), firstDiff(got, want))
		}
	}

	// Usage errors name the offending argument and send nothing.
	env, code := pmx(t, e, "send", "raw", "--hex", "02", "zz")
	if code == 0 || env.Error == nil || !strings.Contains(env.Error.Message, `"zz"`) {
		t.Fatalf("invalid hex: %d %s", code, envelopeDump(env))
	}
	env, code = pmx(t, e, "send", "raw", "--hex", "02", "--enter")
	if code != 2 || env.Error == nil || !strings.Contains(env.Error.Hint, "cannot be combined") {
		t.Fatalf("--hex with --enter: %d %s", code, envelopeDump(env))
	}
	time.Sleep(200 * time.Millisecond)
	if got, _ := os.ReadFile(out); !bytes.Equal(got, want) {
		t.Fatalf("a refused send delivered bytes")
	}
}

func firstDiff(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// On a terminal created with --size, the size it has with
// nobody sizing it is that size: an ignore-size attach alone keeps it, and
// when the sizing attach leaves while a viewer stays, the terminal returns
// to it, not to 220x50, and the viewer is redrawn for it.
func TestAttachIgnoreSizeHomeSize(t *testing.T) {
	if !haveTmux {
		t.Skip("tmux hosts the attached terminals")
	}
	if !builtinIT() {
		t.Skip("tmux sizes a window from an ignore-size client attached alone (see TestAttachIgnoreSize)")
	}
	e := newEnv(t, "/bin/sh")
	script := filepath.Join(t.TempDir(), "prog.sh")
	if err := os.WriteFile(script, []byte(sizeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if env, code := pmx(t, e, "new", "--name", "prog", "--size", "100x30", "--", "/bin/sh", script); code != 0 {
		t.Fatalf("new prog: %+v", envelopeDump(env))
	}
	dumpJournalOnFailure(t, e, "prog")
	h := newHost(t)
	waitSize(t, e, "prog", "100x30", h)

	viewer := h.session(e, "viewer", 50, 12, binPath, "attach", "prog", "--ignore-size")
	viewer.waitScreen("the first line", func(s string) bool { return strings.HasPrefix(s, "PROG rows=30 cols=100\n") })
	viewer.resize(30, 8)
	holdSize(t, e, "prog", "100x30")

	human := h.session(e, "human", 70, 20, binPath, "attach", "prog")
	waitSize(t, e, "prog", "70x20", h)
	human.keys("C-b", "d")
	human.waitScreen("the end of the sizing attach", func(s string) bool { return strings.Contains(s, "AFTER-ATTACH") })
	waitSize(t, e, "prog", "100x30", h)
	viewer.waitScreen("the redraw at the home size", func(s string) bool { return strings.HasPrefix(s, "PROG rows=30 cols=100\n") })
	viewer.keys("C-b", "d")
	viewer.waitScreen("the end of the viewer", func(s string) bool { return strings.Contains(s, "AFTER-ATTACH") })
	holdSize(t, e, "prog", "100x30")
}
