//go:build integration && !windows

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/output"
)

var (
	fakeAgentOnce sync.Once
	fakeAgentDir  string
	fakeAgentErr  error
)

// fakeAgent builds test/fakeagent once and returns the path it has under the
// given CLI's name: pairmux knows an agent by the name of the program started.
func fakeAgent(t *testing.T, tool string) string {
	t.Helper()
	unixPrograms(t)
	fakeAgentOnce.Do(func() {
		fakeAgentDir, fakeAgentErr = os.MkdirTemp("", "pmx-it-agents")
		if fakeAgentErr != nil {
			return
		}
		wd, _ := os.Getwd()
		for _, name := range []string{"claude", "codex"} {
			build := exec.Command("go", "build", "-o", filepath.Join(fakeAgentDir, name), "./test/fakeagent")
			build.Dir = filepath.Dir(wd)
			if out, err := build.CombinedOutput(); err != nil {
				fakeAgentErr = err
				t.Logf("build fakeagent: %s", out)
				return
			}
		}
	})
	if fakeAgentErr != nil {
		t.Fatalf("fake agent: %v", fakeAgentErr)
	}
	return filepath.Join(fakeAgentDir, tool)
}

// newAgent starts a fake agent in a terminal and waits for its input box.
func newAgent(t *testing.T, e tenv, name, tool string, extra ...string) output.Envelope {
	t.Helper()
	args := append([]string{"new", "--name", name, "--", fakeAgent(t, tool)}, extra...)
	env, code := pmx(t, e, args...)
	if code != 0 || !env.OK {
		t.Fatalf("new %s: code=%d env=%+v", name, code, env)
	}
	waitScreen(t, e, name, tool+" ready")
	return env
}

func waitScreen(t *testing.T, e tenv, name, want string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		env, _ := pmx(t, e, "peek", name, "--screen")
		if strings.Contains(env.Output, want) {
			return env.Output
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never showed %q; screen:\n%s", name, want, env.Output)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func eventTypes(evs []core.Event) string {
	var out []string
	for _, ev := range evs {
		switch ev.Type {
		case core.EvSent, core.EvTurnStart, core.EvTurnEnd, core.EvTurnBlocked:
			out = append(out, string(ev.Type))
		}
	}
	return strings.Join(out, ",")
}

// TestAskAgent: ask delivers a multi-line message as one paste, submits it,
// and returns the agent's final message as the CLI itself reported it — for
// Claude Code through per-run hooks, for Codex through its notify program.
func TestAskAgent(t *testing.T) {
	e := newEnv(t, "")
	created := newAgent(t, e, "cc", "claude")
	if created.Agent == nil || created.Agent.Tool != "claude" || created.Agent.Hooks != "active" {
		t.Fatalf("new did not report the agent: %+v", created.Agent)
	}

	env, code := pmx(t, e, "ask", "cc", "--timeout", "30s", "first line\nsecond line\nFINAL-1")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: FINAL-1" {
		t.Fatalf("ask: code=%d env=%+v", code, env)
	}
	if env.DurationMS == nil {
		t.Errorf("a turn the CLI reported starting has a duration")
	}
	if got := eventTypes(readEvents(t, e, "cc")); got != "sent,turn_start,turn_end" {
		t.Errorf("events = %s", got)
	}
	// The first message to an agent says where it is and how to answer; the
	// second does not repeat it.
	env, code = pmx(t, e, "ask", "cc", "--timeout", "30s", "FINAL-2")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: FINAL-2" {
		t.Fatalf("second ask: code=%d env=%+v", code, env)
	}
	screen := waitScreen(t, e, "cc", "DONE: FINAL-2")
	if n := strings.Count(screen, "[pairmux] You are in pairmux terminal"); n != 1 {
		t.Errorf("the brief was shown %d times, want once, with the first message; screen:\n%s", n, screen)
	}
	if row := lsRow(t, e, "cc"); row.Agent == nil || row.Agent.State != "idle" {
		t.Errorf("ls row agent = %+v, want idle", row.Agent)
	}

	// Codex: the thread-title turn it reports first is not the answer.
	created = newAgent(t, e, "cx", "codex")
	if created.Agent == nil || created.Agent.Tool != "codex" || created.Agent.Hooks != "active" {
		t.Fatalf("new did not report the agent: %+v", created.Agent)
	}
	env, code = pmx(t, e, "ask", "cx", "--timeout", "30s", "FINAL-X")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: FINAL-X" {
		t.Fatalf("ask codex: code=%d env=%+v", code, env)
	}
	if got := eventTypes(readEvents(t, e, "cx")); got != "sent,turn_end" {
		t.Errorf("codex events = %s", got)
	}
}

// TestAskAgentStartedWithCmd: an agent started the documented way, as a
// --cmd command line, gets the same hooks when the line is one plain command,
// and none when a shell would have to interpret it.
func TestAskAgentStartedWithCmd(t *testing.T) {
	e := newEnv(t, "")
	claude, codex := fakeAgent(t, "claude"), fakeAgent(t, "codex")

	env, code := pmx(t, e, "new", "--name", "cm", "--cmd", "env -u PMX_NOPE PMX_SET='a b' "+claude)
	if code != 0 || env.Agent == nil || env.Agent.Tool != "claude" || env.Agent.Hooks != "active" {
		t.Fatalf("new --cmd: code=%d env=%+v", code, env)
	}
	waitScreen(t, e, "cm", "claude ready")
	env, code = pmx(t, e, "ask", "cm", "--no-brief", "--timeout", "30s", "FINAL-C")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: FINAL-C" {
		t.Fatalf("ask: code=%d env=%+v", code, env)
	}

	env, code = pmx(t, e, "new", "--name", "cq", "--cmd", codex+" --model 'gpt x'")
	if code != 0 || env.Agent == nil || env.Agent.Tool != "codex" || env.Agent.Hooks != "active" {
		t.Fatalf("new --cmd codex: code=%d env=%+v", code, env)
	}
	waitScreen(t, e, "cq", "codex ready")
	env, code = pmx(t, e, "ask", "cq", "--no-brief", "--timeout", "30s", "FINAL-Q")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: FINAL-Q" {
		t.Fatalf("ask codex: code=%d env=%+v", code, env)
	}

	// More than one plain command: run as written, and not called an agent.
	env, code = pmx(t, e, "new", "--name", "sh", "--cmd", "cd . && "+claude)
	if code != 0 || env.Agent != nil {
		t.Fatalf("new --cmd with a shell operator: code=%d agent=%+v", code, env.Agent)
	}
	waitScreen(t, e, "sh", "claude ready")
}

// TestTellBusyAndBlocked: tell does not type into an agent that is mid-turn
// or stopped at a permission prompt, where the text would be taken as the
// answer to the prompt; wait --turn reports the prompt, and the turn's end
// once the prompt is answered.
func TestTellBusyAndBlocked(t *testing.T) {
	e := newEnv(t, "")
	newAgent(t, e, "cc", "claude")

	env, code := pmx(t, e, "tell", "cc", "--no-brief", "SLOW job FINAL-S")
	if code != 0 || env.Status != "delivered" {
		t.Fatalf("tell: code=%d env=%+v", code, env)
	}
	if row := lsRow(t, e, "cc"); row.Agent == nil || row.Agent.State != "working" {
		t.Errorf("ls row agent = %+v, want working", row.Agent)
	}
	env, code = pmx(t, e, "tell", "cc", "one more thing")
	if code == 0 || env.Error == nil || env.Error.Code != "E_BUSY" {
		t.Fatalf("tell mid-turn: code=%d env=%+v", code, env)
	}
	env, code = pmx(t, e, "wait", "cc", "--turn", "--timeout", "30s")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: SLOW job FINAL-S" {
		t.Fatalf("wait --turn: code=%d env=%+v", code, env)
	}

	env, code = pmx(t, e, "ask", "cc", "--timeout", "30s", "NEEDS-PERMISSION FINAL-P")
	if code != 0 || env.Status != "blocked" || !strings.Contains(env.Output, "Bash: make deploy") {
		t.Fatalf("ask into a permission prompt: code=%d env=%+v", code, env)
	}
	if row := lsRow(t, e, "cc"); row.Agent == nil || row.Agent.State != "blocked" {
		t.Errorf("ls row agent = %+v, want blocked", row.Agent)
	}
	env, code = pmx(t, e, "tell", "cc", "never mind")
	if code == 0 || env.Error == nil || env.Error.Code != "E_BUSY" {
		t.Fatalf("tell into a permission prompt: code=%d env=%+v", code, env)
	}
	if screen := waitScreen(t, e, "cc", "Allow the tool?"); strings.Contains(screen, "never mind") {
		t.Fatalf("the refused message reached the terminal:\n%s", screen)
	}
	if _, code := pmx(t, e, "send", "cc", "--text", "y"); code != 0 {
		t.Fatal("answering the prompt failed")
	}
	env, code = pmx(t, e, "wait", "cc", "--turn", "--timeout", "30s")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: NEEDS-PERMISSION FINAL-P" {
		t.Fatalf("wait --turn after the prompt: code=%d env=%+v", code, env)
	}
	want := "sent,turn_start,turn_end,sent,turn_start,turn_blocked,sent,turn_start,turn_end"
	if got := eventTypes(readEvents(t, e, "cc")); got != want {
		t.Errorf("events:\n got %s\nwant %s", got, want)
	}
}

// TestTellDoesNotAnswerADialog: a dialog swallows a paste, and Enter would
// then answer the dialog. tell sees its text never appeared and stops there.
func TestTellDoesNotAnswerADialog(t *testing.T) {
	e := newEnv(t, "")
	newAgent(t, e, "dg", "claude", "--dialog")
	waitScreen(t, e, "dg", "Trust this folder?")

	env, code := pmx(t, e, "tell", "dg", "--no-brief", "please start on the parser")
	if code != 0 || env.Status != "pasted" {
		t.Fatalf("tell into a dialog: code=%d env=%+v", code, env)
	}
	time.Sleep(300 * time.Millisecond)
	screen, _ := pmx(t, e, "peek", "dg", "--screen")
	if strings.Contains(screen.Output, "DIALOG-ACCEPTED") {
		t.Fatalf("tell pressed Enter on a dialog:\n%s", screen.Output)
	}
	// The driver decides: here, accept the dialog and send again.
	if _, code := pmx(t, e, "send", "dg", "--key", "Enter"); code != 0 {
		t.Fatal("send --key Enter failed")
	}
	waitScreen(t, e, "dg", "DIALOG-ACCEPTED")
	env, code = pmx(t, e, "ask", "dg", "--timeout", "30s", "FINAL-D")
	if code != 0 || env.Status != "turn-end" || env.Output != "DONE: FINAL-D" {
		t.Fatalf("ask after the dialog: code=%d env=%+v", code, env)
	}
}

// TestAskWithoutHooks: with no hooks there is no turn end to wait for. ask
// says so and falls back to the screen going quiet.
func TestAskWithoutHooks(t *testing.T) {
	e := newEnv(t, "")
	env, code := pmx(t, e, "new", "--name", "plain", "--no-agent-hooks", "--", fakeAgent(t, "claude"))
	if code != 0 || env.Agent == nil || env.Agent.Hooks != "none" {
		t.Fatalf("new --no-agent-hooks: code=%d agent=%+v", code, env.Agent)
	}
	waitScreen(t, e, "plain", "claude ready")
	env, code = pmx(t, e, "ask", "plain", "--no-brief", "--timeout", "30s", "FINAL-N")
	if code != 0 || env.Status == "turn-end" || !strings.Contains(env.Output, "DONE: FINAL-N") {
		t.Fatalf("ask without hooks: code=%d env=%+v", code, env)
	}
	if got := eventTypes(readEvents(t, e, "plain")); got != "sent" {
		t.Errorf("events = %s", got)
	}
}

// TestBareAgentHooks: a host that starts its agents bare (alc does, with
// --no-log) gets no hooks unless it asks; when it asks, the hooks find the
// terminal without anything in the program's environment, and a --no-log
// terminal's turns are recorded without the agent's words.
func TestBareAgentHooks(t *testing.T) {
	e := newEnv(t, "")
	claude := fakeAgent(t, "claude")
	env, code := pmx(t, e, "new", "--name", "asis", "--bare", "--no-log", "--", claude)
	if code != 0 || env.Agent == nil || env.Agent.Hooks != "none" {
		t.Fatalf("new --bare: code=%d agent=%+v", code, env.Agent)
	}
	// A host can keep updating its own settings at the original path.
	settings := filepath.Join(t.TempDir(), "host settings.json")
	const original = `{"model":"host-model"}`
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	env, code = pmx(t, e, "new", "--name", "host", "--bare", "--no-log", "--agent-hooks", "--", claude,
		"--settings", settings, "--plugin-dir", filepath.Join(t.TempDir(), "missing"))
	if code != 0 || env.Agent == nil || env.Agent.Hooks != "active" {
		t.Fatalf("new --bare --agent-hooks: code=%d agent=%+v", code, env.Agent)
	}
	waitScreen(t, e, "host", "claude ready")
	if got, err := os.ReadFile(settings); err != nil || string(got) != original {
		t.Fatalf("host settings changed: %q, %v", got, err)
	}
	for _, path := range []string{".claude-plugin/plugin.json", "hooks/hooks.json"} {
		if _, err := os.Stat(filepath.Join(terminalStatePath(e, "host"), "claude-plugin", path)); err != nil {
			t.Fatalf("missing plugin file: %v", err)
		}
	}
	env, code = pmx(t, e, "ask", "host", "--no-brief", "--timeout", "30s", "SECRET-WORDS")
	if code != 0 || env.Status != "turn-end" || strings.Contains(env.Output, "SECRET-WORDS") {
		t.Fatalf("ask a --no-log agent: code=%d env=%+v", code, env)
	}
	if row := lsRow(t, e, "host"); row.Agent == nil || row.Agent.State != "idle" {
		t.Errorf("ls row agent = %+v, want idle", row.Agent)
	}
	// A host that polls its one terminal with peek reads the same there.
	if env, code := pmx(t, e, "peek", "host"); code != 0 || env.Agent == nil || env.Agent.Tool != "claude" || env.Agent.Hooks != "active" || env.Agent.State != "idle" {
		t.Errorf("peek: code=%d agent=%+v, want claude, active, idle", code, env.Agent)
	}
	if env, _ := pmx(t, e, "peek", "asis"); env.Agent == nil || env.Agent.Hooks != "none" || env.Agent.State != "" {
		t.Errorf("peek without hooks: agent=%+v", env.Agent)
	}
	for _, ev := range readEvents(t, e, "host") {
		if strings.Contains(ev.Text, "SECRET-WORDS") || ev.File != "" {
			t.Errorf("a --no-log terminal kept the agent's words: %+v", ev)
		}
	}
	if env, code := pmx(t, e, "new", "--name", "both", "--agent-hooks", "--no-agent-hooks", "--", claude); code == 0 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" {
		t.Fatalf("both flags: code=%d env=%+v", code, env)
	}
}
