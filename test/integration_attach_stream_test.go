//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// new --hold-output and attach --stream end to end. On the built-in backend:
// a held program terminal reads nothing until a stream attach, which shows
// the program's output from its first byte, passes its alternate screen
// switch to the real terminal (a host tmux here), forwards input (send still
// works while attached), prints nothing of pairmux's own, and ends when the
// program exits. On tmux both options are refused with E_BAD_ARGS and
// nothing is created.
func TestHoldOutputAndAttachStream(t *testing.T) {
	e := newEnv(t, "/bin/sh")
	marker := filepath.Join(t.TempDir(), "printed")
	prog := []string{"--", "/bin/sh", "-c",
		`stty -echo; printf 'HELLO-STREAM'; : >'` + marker + `'; read x; printf '\033[?1049hALT-SCREEN'; read x; printf '\033[?1049lDONE'; exit 0`}

	env, code := pmx(t, e, append([]string{"new", "--name", "prog", "--hold-output"}, prog...)...)
	if itBackend == mux.BackendTmux {
		if code == 0 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" || !strings.Contains(env.Error.Message, "--hold-output") {
			t.Fatalf("new --hold-output on tmux: %+v", env)
		}
		if env, _ := pmx(t, e, "ls"); len(env.Terminals) != 0 {
			t.Fatalf("terminals after a refused new: %+v", env.Terminals)
		}
		if _, code := pmx(t, e, "new", "--name", "plain", "--", "/bin/sleep", "30"); code != 0 {
			t.Fatal("new plain")
		}
		env, code = pmx(t, e, "attach", "plain", "--stream")
		if code == 0 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" || !strings.Contains(env.Error.Hint, "PAIRMUX_BACKEND=builtin") {
			t.Fatalf("attach --stream on tmux: %+v", env)
		}
		return
	}
	if code != 0 {
		t.Fatalf("new --hold-output: %+v", env)
	}
	dumpJournalOnFailure(t, e, "prog")
	if !strings.Contains(strings.Join(env.Next, "\n"), "attach prog --stream") {
		t.Fatalf("new's next does not say the output is held: %v", env.Next)
	}
	if !env.Held {
		t.Fatalf("new --json does not say held: %+v", env)
	}
	if p := pmx1(t, e, "peek", "prog"); !p.Held {
		t.Fatalf("peek --json does not say held: %+v", p)
	}
	if r := lsRow(t, e, "prog"); !r.Held {
		t.Fatalf("ls --json row does not say held: %+v", r)
	}
	// Not held: a terminal created without --hold-output.
	if env, code := pmx(t, e, "new", "--name", "free", "--", "/bin/sleep", "30"); code != 0 || env.Held {
		t.Fatalf("new without --hold-output: %+v", env)
	}
	if p := pmx1(t, e, "peek", "free"); p.Held || lsRow(t, e, "free").Held {
		t.Fatalf("a terminal created without --hold-output is reported held")
	}
	// It has printed (the marker follows the printf); none of it is journalled.
	deadline := time.Now().Add(10 * time.Second)
	for _, err := os.Stat(marker); err != nil; _, err = os.Stat(marker) {
		if time.Now().After(deadline) {
			t.Fatal("the held program never ran")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if raw, _ := os.ReadFile(filepath.Join(terminalStatePath(e, "prog"), "raw.log")); len(raw) != 0 {
		t.Fatalf("held terminal journalled %q", raw)
	}
	if !haveTmux {
		t.Skip("tmux hosts the attached terminal")
	}
	h := newHost(t)
	s := h.session(e, "viewer", 80, 24, binPath, "attach", "prog", "--stream")
	// The signal an embedding host waits for: held disappears once the
	// stream client is registered, and that client gets the first byte.
	deadline = time.Now().Add(10 * time.Second)
	for pmx1(t, e, "peek", "prog").Held {
		if time.Now().After(deadline) {
			t.Fatal("still held after attach --stream")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r := lsRow(t, e, "prog"); r.Held {
		t.Fatalf("ls still says held after peek stopped: %+v", r)
	}
	s.waitScreen("the program's first output", func(sc string) bool { return strings.HasPrefix(sc, "HELLO-STREAM") })
	if env, code := pmx(t, e, "send", "prog", "--enter"); code != 0 {
		t.Fatalf("send: %+v", env)
	}
	s.waitScreen("the alternate screen", func(sc string) bool {
		return strings.Contains(sc, "ALT-SCREEN") && !strings.Contains(sc, "HELLO-STREAM")
	})
	s.keys("Enter") // typed in the attached window: forwarded verbatim
	got := s.waitScreen("the attach to end", func(sc string) bool { return strings.Contains(sc, "AFTER-ATTACH") })
	// Back on the main screen; pairmux printed nothing after the program.
	if !strings.HasPrefix(got, "HELLO-STREAMDONE") || strings.Contains(got, "[") || strings.Contains(got, "exited") {
		t.Fatalf("host screen after the attach:\n%s", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(terminalStatePath(e, "prog"), "raw.log")); !strings.Contains(string(raw), "DONE") {
		t.Fatalf("journal %q", raw)
	}
}

// --hold-output combines with --env-stdin, --size and --no-log: the program
// starts at once (held is its output, not the program) with its own size and
// exactly the environment given on stdin, and what it printed then reaches
// the stream attach that releases it.
func TestHoldOutputWithProgramOptions(t *testing.T) {
	if !builtinIT() {
		t.Skip("--hold-output is built-in only (TestHoldOutputAndAttachStream covers tmux's refusal)")
	}
	if !haveTmux {
		t.Skip("tmux hosts the attached terminal")
	}
	e := newEnv(t, "/bin/sh")
	stdin := []byte("PATH=/usr/bin:/bin\x00FOO=from-stdin\x00")
	env, code := pmxIn(t, e, stdin, "new", "--name", "opts", "--hold-output", "--size", "100x30", "--no-log", "--env-stdin", "--",
		"/bin/sh", "-c", `printf 'SIZE=%s FOO=%s' "$(stty size)" "$FOO"; read x`)
	if code != 0 {
		t.Fatalf("new: %+v", env)
	}
	if env.Cols != 100 || env.Rows != 30 {
		t.Fatalf("new reported %dx%d", env.Cols, env.Rows)
	}
	h := newHost(t)
	s := h.session(e, "viewer", 70, 20, binPath, "attach", "opts", "--stream")
	s.waitScreen("the program's output", func(sc string) bool { return strings.HasPrefix(sc, "SIZE=30 100 FOO=from-stdin") })
	if env, code := pmx(t, e, "send", "opts", "--enter"); code != 0 {
		t.Fatalf("send: %+v", env)
	}
	s.waitScreen("the attach to end", func(sc string) bool { return strings.Contains(sc, "AFTER-ATTACH") })
}
