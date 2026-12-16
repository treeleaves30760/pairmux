//go:build integration

package integration

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/pty"
)

// Put a stationary line under the help box. A close must reveal it without
// asking the program to redraw. cat also makes stray keystrokes visible.
func helpTerminal(t *testing.T) (tenv, *hostTmux) {
	t.Helper()
	if !haveTmux {
		t.Skip("tmux hosts the attached terminal")
	}
	t.Setenv("PAIRMUX_ATTACH_HINT", "")
	t.Setenv("PAIRMUX_ATTACH_PARENT", "")
	e := newEnv(t, "/bin/sh")
	if env, code := pmx(t, e, "new", "--name", "build", "--", "/bin/sh", "-c",
		"printf '\\033[9;32HPROGRAM-UNDER-HELP'; exec cat"); code != 0 {
		t.Fatalf("new: %s", envelopeDump(env))
	}
	return e, newHost(t)
}

func (s *hostSession) waitText(text string) string {
	s.h.t.Helper()
	return s.waitScreen(text, func(sc string) bool { return strings.Contains(sc, text) })
}

func TestAttachBuiltinHelp(t *testing.T) {
	if !builtinIT() {
		t.Skip("built-in client")
	}
	for _, mode := range []string{"ordinary", "ignore-size"} {
		t.Run(mode, func(t *testing.T) {
			e, h := helpTerminal(t)
			argv := []string{binPath, "attach", "build"}
			if mode == "ignore-size" {
				argv = append(argv, "--ignore-size")
			}
			s := h.session(e, "viewer", 100, 22, argv...)
			const hint = "pairmux: build | Ctrl-b ? help | Ctrl-b d detach"
			const prog = "PROGRAM-UNDER-HELP"
			initial := s.waitScreen("hint and program", func(sc string) bool { return strings.Contains(sc, hint) && strings.Contains(sc, prog) })
			s.keys("C-b")
			s.waitText("Ctrl-b: d detach | ? help | n note | s manager")
			s.keys("?")
			box := s.waitText("pairmux - attached to build")
			if strings.Contains(box, prog) || !strings.Contains(box, "Ctrl-b n") || !strings.Contains(box, "Ctrl-b r") {
				t.Fatalf("incomplete help:\n%s", box)
			}
			s.keys("Up")
			got := s.waitText(prog)
			if strings.TrimSpace(got) != strings.TrimSpace(strings.Replace(initial, hint, "", 1)) {
				t.Fatalf("screen changed after closing help:\n%s", got)
			}
			s.keys("C-b", "n")
			s.waitText("note for the agent:")
			const note = "token entered"
			s.keys(note, "Enter")
			s.waitText("note left for the agent driving build")
			if env, code := pmx(t, e, "peek", "build"); code != 0 || !slices.Equal(env.Notes, []string{note}) || strings.Contains(env.Output, note) || strings.Contains(env.Output, "[A") {
				t.Fatalf("peek: %s", envelopeDump(env))
			}
			s.keys("C-b", "d")
			if sc := s.waitText("AFTER-ATTACH"); !strings.Contains(sc, "[detached from build]") {
				t.Fatalf("missing detach message:\n%s", sc)
			}
		})
	}
}

func TestAttachSessionManager(t *testing.T) {
	if !builtinIT() {
		t.Skip("built-in client")
	}
	e, h := helpTerminal(t)
	s := h.session(e, "viewer", 100, 22, binPath, "attach", "build")
	s.waitText("Ctrl-b ? help")
	s.keys("C-b", "s")
	s.waitText("terminals")
	s.keys("Enter")
	s.waitText("Ctrl-b ? help")
	s.keys("C-b")
	s.waitText("s back to manager")
	s.keys("s")
	s.waitText("terminals")
	s.keys("q")
	s.waitText("AFTER-ATTACH") // one manager, not a nested one
}

func TestAttachTmuxHelp(t *testing.T) {
	requireTmuxBackend(t)
	e, h := helpTerminal(t)
	s := h.session(e, "viewer", 120, 30, binPath, "attach", "build")
	const hint = "Ctrl-b ? help | Ctrl-b d detach"
	s.waitText(hint)
	// A program can rename its window with an escape sequence. The name must
	// never reach a shell: the popup takes the terminal from pairmux's own
	// pane option and runs pairmux directly.
	planted := filepath.Join(t.TempDir(), "planted")
	hostile := "it's $(touch " + planted + ") `touch " + planted + "` ; touch " + planted
	if out, err := exec.Command("tmux", "-L", e.socket, "rename-window", "-t", core.SessionName+":build", hostile).CombinedOutput(); err != nil {
		t.Fatalf("rename-window: %v: %s", err, out)
	}
	s.keys("C-b", "?")
	s.waitText("Leave a note for the agent")
	s.keys("N")
	s.waitText("note for the agent driving build:")
	const note = "done '$HOME' with spaces"
	s.keys(note, "Enter")
	deadline := time.Now().Add(10 * time.Second)
	for {
		env, code := pmx(t, e, "peek", "build")
		if code == 0 && slices.Equal(env.Notes, []string{note}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("popup note missing: %s\n%s", envelopeDump(env), s.screen())
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.waitScreen("the note popup to close", func(sc string) bool {
		return strings.Contains(sc, hint) && !strings.Contains(sc, "note for the agent driving build:")
	})
	if _, err := os.Stat(planted); err == nil {
		t.Fatal("the window's name was run as a shell command")
	}
	// attach finds a terminal's window by its name: give it back.
	if out, err := exec.Command("tmux", "-L", e.socket, "rename-window", "-t", core.SessionName+":1", "build").CombinedOutput(); err != nil {
		t.Fatalf("rename-window back: %v: %s", err, out)
	}
	s.keys("C-b", "?")
	s.waitText("All tmux keys")
	s.keys("d")
	s.waitText("AFTER-ATTACH")

	// A second attach recognizes our binding and starts with the global
	// status-right again, preserving a single copy of the hint.
	s = h.session(e, "again", 120, 30, binPath, "attach", "build")
	if sc := s.waitText(hint); strings.Count(sc, hint) != 1 {
		t.Fatalf("duplicated hint:\n%s", sc)
	}
	s.keys("C-b", "?")
	s.waitText("Detach")
	s.keys("d")
	s.waitText("AFTER-ATTACH")
}

// A retained journal still accepts notes. Run the prompt on a real PTY,
// independently of any live terminal, host tmux or attach client.
func TestNotePrompt(t *testing.T) {
	if !builtinIT() && !haveTmux {
		t.Skip("tmux backend unavailable")
	}
	root, err := os.MkdirTemp("", "pmn") // short enough for a tmux socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	e := tenv{state: t.TempDir(), home: t.TempDir(), socket: fmt.Sprintf("pmn%d", os.Getpid()), tmuxTmp: root}
	j, err := journal.Open(filepath.Join(endpointDir(e), "build"))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(core.Meta{Name: "build", Socket: e.socket, Mode: core.ModeSentinel}); err != nil {
		t.Fatal(err)
	}
	if env, code := pmx(t, e, "note", "build"); code != 2 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" {
		t.Fatalf("non-interactive note: %s", envelopeDump(env))
	}
	for _, tc := range []struct {
		line     string
		redirect bool
	}{
		{"", false},
		{"checked the key", false},
		{"must not be recorded", true},
	} {
		argv := []string{binPath, "note", "build"}
		if tc.redirect {
			if os.DevNull != "/dev/null" {
				continue
			}
			// A Unix character device can still be a redirected stdout.
			// Supply input so an invisible prompt fails without hanging.
			argv = []string{"/bin/sh", "-c", `exec "$1" note build >/dev/null`, "sh", binPath}
		}
		p, err := pty.Start(pty.Options{Argv: argv, Env: humanEnv(e), Cols: 120, Rows: 24})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		done := make(chan string, 1)
		go func() {
			b, _ := io.ReadAll(p)
			done <- string(b)
		}()
		if _, err := p.Write([]byte(tc.line + "\r")); err != nil {
			_ = p.Kill()
			t.Fatal(err)
		}
		select {
		case out := <-done:
			code, err := p.Wait()
			if tc.redirect {
				if err != nil || code != 2 {
					t.Fatalf("redirected stdout: exit %d, %v, output %q", code, err, out)
				}
			} else if err != nil || code != 0 || !strings.Contains(out, "note for the agent driving build:") ||
				(tc.line == "" && !strings.Contains(out, "no note recorded")) {
				t.Fatalf("note %q: exit %d, %v, output %q", tc.line, code, err, out)
			}
		case <-time.After(10 * time.Second):
			_ = p.Kill()
			t.Fatal("note prompt did not finish")
		}
	}
	if env, code := pmx(t, e, "peek", "build"); code != 0 || !slices.Equal(env.Notes, []string{"checked the key"}) {
		t.Fatalf("peek: %s", envelopeDump(env))
	}
}
