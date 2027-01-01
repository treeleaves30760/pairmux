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
		case core.EvSent, core.EvTurnStart, core.EvTurnEnd, core.EvTurnBlocked, core.EvTurnQuiet:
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

// TestFoldedPasteHasOwnWords: an input box folds a long paste up, and some
// agents tell their model that such a block asks for nothing by itself. tell
// types beside it that it is the message, and Enter still sends it.
func TestFoldedPasteHasOwnWords(t *testing.T) {
	e := newEnv(t, "")
	newAgent(t, e, "cc", "claude")
	long := strings.Repeat("a line of a long brief\n", 30) + "and FINAL-L"
	env, code := pmx(t, e, "ask", "cc", "--no-brief", "--timeout", "30s", long)
	want := "DONE: and FINAL-L (The pasted text is my message to you. Please do what it says.)"
	if code != 0 || env.Status != "turn-end" || env.Output != want {
		t.Fatalf("ask with a long brief: code=%d env=%+v", code, env)
	}
	env, code = pmx(t, e, "ask", "cc", "--timeout", "30s", "short FINAL-T")
	if code != 0 || env.Output != "DONE: short FINAL-T" {
		t.Fatalf("ask with a short message: code=%d env=%+v", code, env)
	}
}

// TestReportFromAFile: an agent that pairmux does not hear from hands in an
// answer of many lines, which no quoting of a shell has touched.
func TestReportFromAFile(t *testing.T) {
	e := newEnv(t, "")
	if _, code := pmx(t, e, "new", "--name", "w", "--cmd", "cat"); code != 0 {
		t.Fatal("new failed")
	}
	answer := "ANSWER-1\n`a` $HOME \"b\" 'c' \\n 訓練\n" + strings.Repeat("x", 9000)
	file := filepath.Join(t.TempDir(), "answer.md")
	if err := os.WriteFile(file, []byte("\n"+answer+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := func(args ...string) (env output.Envelope, code int) {
		t.Run("report", func(t *testing.T) {
			t.Setenv("PAIRMUX_OWNER_SOCKET", e.socket)
			t.Setenv("PAIRMUX_NAME", "w")
			env, code = pmx(t, e, append([]string{"report"}, args...)...)
		})
		return env, code
	}
	if env, code := report("--file", file); code != 0 {
		t.Fatalf("report --file: code=%d env=%+v", code, env)
	}
	env, code := pmx(t, e, "wait", "w", "--note", "--timeout", "10s")
	if code != 0 || env.Status != "note" || env.Output != answer {
		t.Fatalf("wait --note: code=%d status=%s output=%.80q", code, env.Status, env.Output)
	}
	// --until passes over the notes of others, those there and those to come.
	if env, _ := pmx(t, e, "wait", "w", "--note", "--until", "^OTHER", "--timeout", "1s"); env.Status != "timeout" || !strings.Contains(strings.Join(env.Next, " "), "--until") {
		t.Errorf("wait --note --until without a match: %+v", env)
	}
	waiting := pmxAsync(t, e, "wait", "w", "--note", "--until", "^OTHER", "--timeout", "30s")
	pmx(t, e, "note", "w", "no OTHER one")
	pmx(t, e, "note", "w", "OTHER one")
	if env, _ := waiting(); env.Output != "OTHER one" {
		t.Errorf("wait --note --until: %+v", env)
	}
	empty := filepath.Join(t.TempDir(), "empty")
	_ = os.WriteFile(empty, []byte(" \n"), 0o600)
	for _, args := range [][]string{{"--file", empty}, {"--file", file, "more"}, {"--file", file + ".none"}} {
		env, code := report(args...)
		if code == 0 || env.Error == nil || env.Error.Code != "E_BAD_ARGS" {
			t.Errorf("report %v: code=%d env=%+v", args, code, env)
		}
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

// The same fake agents and assertions run with tmux and PAIRMUX_IT_BACKEND=builtin.
func TestGatherAgents(t *testing.T) {
	e := newEnv(t, "")
	newAgent(t, e, "cc", "claude")
	newAgent(t, e, "cx", "codex")

	brief := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(brief, []byte("first line\nFINAL-SHARED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An extra word must not silently expand the recipients of a file.
	bad, code := pmx(t, e, "tell", "cc", "cx", "--file", brief)
	if code != 1 || bad.Error == nil || bad.Error.Code != output.CodeBadArgs {
		t.Fatalf("mixed message and file: code=%d env=%+v", code, bad)
	}
	sent, code := pmx(t, e, "tell", "cc,cx,cc", "--file", brief)
	if code != 0 || !sent.OK || sent.Status != "sent" || len(sent.Results) != 2 ||
		sent.Results[0].Status != "delivered" || sent.Results[1].Status != "sent" {
		t.Fatalf("tell: code=%d env=%+v", code, sent)
	}
	got, code := pmx(t, e, "wait", "cx", "cc", "--turn", "--all", "--timeout", "30s")
	if code != 0 || got.Status != "gathered" || len(got.Results) != 2 ||
		got.Results[0].Terminal != "cx" || got.Results[1].Terminal != "cc" {
		t.Fatalf("wait: code=%d env=%+v", code, got)
	}
	for _, row := range got.Results {
		if row.Status != "turn-end" || row.Output != "DONE: FINAL-SHARED" {
			t.Fatalf("result: %+v", row)
		}
		screen := waitScreen(t, e, row.Terminal, "DONE: FINAL-SHARED")
		if !strings.Contains(screen, `[pairmux] You are in pairmux terminal "`+row.Terminal+`"`) {
			t.Errorf("wrong brief on %s:\n%s", row.Terminal, screen)
		}
	}

	// The next message must supersede both earlier turn ends.
	got, code = pmx(t, e, "ask", "cc,cx", "--timeout", "30s", "SLOW FINAL-SECOND")
	if code != 0 || got.Status != "gathered" || len(got.Results) != 2 {
		t.Fatalf("ask: code=%d env=%+v", code, got)
	}
	for _, row := range got.Results {
		if row.Output != "DONE: SLOW FINAL-SECOND" {
			t.Fatalf("stale answer: %+v", row)
		}
		if got := strings.Count(eventTypes(readEvents(t, e, row.Terminal)), "sent"); got != 2 {
			t.Fatalf("%s received %d messages, want 2", row.Terminal, got)
		}
	}
	// An error on the first target cannot prevent the second receiving
	// the new message, or erase its answer.
	got, code = pmx(t, e, "ask", "absent", "cx", "--timeout", "30s", "--", "FINAL-THIRD")
	if code != 1 || got.OK || got.Error == nil || got.Error.Code != output.CodeNoTerminal ||
		len(got.Results) != 2 || got.Results[0].Status != "error" || got.Results[1].Output != "DONE: FINAL-THIRD" {
		t.Fatalf("partial ask: code=%d env=%+v", code, got)
	}
}

func TestGatherPromptAndTimeout(t *testing.T) {
	e := newEnv(t, "")
	newAgent(t, e, "cc", "claude")
	newAgent(t, e, "cx", "codex")
	newAgent(t, e, "other", "claude")
	if got, code := pmx(t, e, "ask", "cx", "--timeout", "30s", "READY"); code != 0 || got.Output != "DONE: READY" {
		t.Fatalf("first answer: code=%d env=%+v", code, got)
	}
	got, code := pmx(t, e, "wait", "cc,cx,other", "--turn", "--all", "--timeout", "50ms")
	if code != 0 || got.Status != "timeout" || len(got.Results) != 3 || got.Results[1].Output != "DONE: READY" ||
		!strings.Contains(strings.Join(got.Next, "|"), "pairmux wait cc,other --turn --all") {
		t.Fatalf("partial timeout: code=%d env=%+v", code, got)
	}
	if sent, code := pmx(t, e, "tell", "cc", "NEEDS-PERMISSION"); code != 0 || sent.Status != "delivered" {
		t.Fatalf("tell: code=%d env=%+v", code, sent)
	}
	got, code = pmx(t, e, "wait", "cc,cx,other", "--turn", "--all", "--timeout", "30s")
	if code != 0 || got.Status != "blocked" || got.Terminal != "cc" || len(got.Results) != 3 ||
		!strings.Contains(got.Results[0].Output, "Bash: make deploy") || got.Results[1].Output != "DONE: READY" ||
		got.Results[2].Status != "waiting" || !strings.Contains(strings.Join(got.Next, "|"), "pairmux wait other --turn") {
		t.Fatalf("prompt: code=%d env=%+v", code, got)
	}
	got, code = pmx(t, e, "tell", "cc,other", "--no-brief", "NEXT")
	if code != 1 || got.OK || got.Error == nil || got.Error.Code != output.CodeBusy ||
		len(got.Results) != 2 || got.Results[1].Status != "delivered" {
		t.Fatalf("partial tell: code=%d env=%+v", code, got)
	}
	if _, code := pmx(t, e, "send", "cc", "--text", "y"); code != 0 {
		t.Fatal("answering fake permission prompt")
	}
	got, code = pmx(t, e, "wait", "cc,other", "--turn", "--all", "--timeout", "30s")
	if code != 0 || got.Status != "gathered" || len(got.Results) != 2 ||
		got.Results[0].Output != "DONE: NEEDS-PERMISSION" || got.Results[1].Output != "DONE: NEXT" {
		t.Fatalf("resumed: code=%d env=%+v", code, got)
	}
}

func TestGatherSkipsUndeliveredPaste(t *testing.T) {
	e := newEnv(t, "")
	newAgent(t, e, "dg", "claude", "--dialog")
	newAgent(t, e, "cx", "codex")
	got, code := pmx(t, e, "ask", "dg,cx", "--timeout", "10s", "--no-brief", "FINAL-PASTE")
	if code != 0 || !got.OK || got.Status != "pasted" || got.Terminal != "dg" || len(got.Results) != 2 ||
		got.Results[0].Status != "pasted" || got.Results[1].Output != "DONE: FINAL-PASTE" {
		t.Fatalf("partial paste: code=%d env=%+v", code, got)
	}
	if screen, _ := pmx(t, e, "peek", "dg", "--screen"); strings.Contains(screen.Output, "DIALOG-ACCEPTED") {
		t.Fatalf("ask pressed Enter into a dialog:\n%s", screen.Output)
	}
}

func TestGatherHeldMessage(t *testing.T) {
	e := newEnv(t, "")
	withApprovalPolicy(t)
	newAgent(t, e, "cc", "claude")
	newAgent(t, e, "cx", "codex")
	held, code := pmx(t, e, "tell", "cc", "approve-me")
	if code != 0 || held.Status != "pending-approval" || held.Approval == nil {
		t.Fatalf("hold: %d %+v", code, held)
	}
	got, code := pmx(t, e, "ask", "cc,cx", "--timeout", "30s", "FINAL-SHARED")
	if code != 1 || got.Error == nil || got.Error.Code != output.CodeBusy || len(got.Results) != 2 || got.Results[0].Status != "pending-approval" || got.Results[0].Approval == nil || got.Results[0].Approval.ID != held.Approval.ID || got.Results[1].Output != "DONE: FINAL-SHARED" {
		t.Fatalf("ask: %d %+v", code, got)
	}
	got, code = pmx(t, e, "wait", "cc,cx", "--turn", "--all", "--timeout", "1s")
	if code != 0 || got.Status != "pending-approval" || got.Approval == nil || got.Approval.ID != held.Approval.ID || len(got.Results) != 2 || got.Results[0].Status != "pending-approval" || got.Results[1].Status != "turn-end" {
		t.Fatalf("wait: %d %+v", code, got)
	}
	if screen, _ := pmx(t, e, "peek", "cc", "--screen"); strings.Contains(screen.Output, "FINAL-SHARED") {
		t.Fatalf("held agent received another message: %q", screen.Output)
	}
}

// TestTurnQuietFallback: a hooked agent starts a turn, prints, and goes still
// without reporting the turn's end. wait --turn falls back to status stable
// after turnQuiet, records turn_quiet so state returns to idle and the next
// tell is accepted, and a gather with one quiet row and one normal row settles
// both without interruption.
func TestTurnQuietFallback(t *testing.T) {
	t.Setenv("PAIRMUX_TURN_QUIET", "1s")
	e := newEnv(t, "")
	newAgent(t, e, "cc", "claude")
	newAgent(t, e, "ok", "claude")

	sent, code := pmx(t, e, "tell", "cc", "--no-brief", "SILENT-END")
	if code != 0 || sent.Status != "delivered" {
		t.Fatalf("tell silent: code=%d env=%+v", code, sent)
	}
	got, code := pmx(t, e, "wait", "cc", "--turn", "--timeout", "15s")
	if code != 0 || got.Status != "stable" ||
		!strings.Contains(strings.Join(got.Next, "|"), "reported the start of this turn but not its end") {
		t.Fatalf("wait silent: code=%d env=%+v", code, got)
	}
	if row := lsRow(t, e, "cc"); row.Agent == nil || row.Agent.State != "idle" {
		t.Errorf("ls after turn_quiet = %+v, want idle", row.Agent)
	}
	if evs := eventTypes(readEvents(t, e, "cc")); evs != "sent,turn_start,turn_quiet" {
		t.Errorf("events = %s, want sent,turn_start,turn_quiet", evs)
	}

	// A following tell is delivered and its wait --turn waits for the new turn.
	sent, code = pmx(t, e, "tell", "cc", "--no-brief", "SLOW FINAL-NEXT")
	if code != 0 || sent.Status != "delivered" {
		t.Fatalf("tell after quiet: code=%d env=%+v", code, sent)
	}
	got, code = pmx(t, e, "wait", "cc", "--turn", "--timeout", "15s")
	if code != 0 || got.Status != "turn-end" || got.Output != "DONE: SLOW FINAL-NEXT" {
		t.Fatalf("wait after next tell: code=%d env=%+v", code, got)
	}

	// A gather with one silent-end row and one normal row settles both.
	if sent, code := pmx(t, e, "tell", "cc", "--no-brief", "SILENT-END"); code != 0 || sent.Status != "delivered" {
		t.Fatalf("tell cc: code=%d env=%+v", code, sent)
	}
	if sent, code := pmx(t, e, "tell", "ok", "--no-brief", "FINAL-OK"); code != 0 || sent.Status != "delivered" {
		t.Fatalf("tell ok: code=%d env=%+v", code, sent)
	}
	got, code = pmx(t, e, "wait", "cc,ok", "--turn", "--all", "--timeout", "15s")
	if code != 0 || got.Status != "gathered" || len(got.Results) != 2 ||
		got.Results[0].Status != "stable" || got.Results[1].Status != "turn-end" ||
		got.Results[1].Output != "DONE: FINAL-OK" {
		t.Fatalf("gather with quiet row: code=%d env=%+v", code, got)
	}
}

// TestAskUntil: --until skips an interim turn_end and returns the later
// matching turn_end with until="matched", falls back to until="unmatched" when
// the screen holds still without a match, and works across a multi-agent gather.
func TestAskUntil(t *testing.T) {
	e := newEnv(t, "")
	newAgent(t, e, "cc", "claude")
	newAgent(t, e, "ok", "claude")

	// With --until matching the final marker, ask skips the interim turn_end
	// and returns the final reply once with until="matched".
	got, code := pmx(t, e, "ask", "cc", "--no-brief", "--until", `(?m)^DONE: STATUS: done$`, "--timeout", "15s", "INTERIM\nSTATUS: done")
	if code != 0 || got.Status != "turn-end" || got.Until != "matched" || got.Output != "DONE: STATUS: done" {
		t.Fatalf("ask --until matched: code=%d env=%+v", code, got)
	}

	// Without --until, the same message returns the interim reply (today's behaviour).
	got, code = pmx(t, e, "ask", "cc", "--no-brief", "--timeout", "15s", "INTERIM\nSTATUS: done")
	if code != 0 || got.Status != "turn-end" || got.Until != "" || got.Output != "Running tests..." {
		t.Fatalf("ask without --until: code=%d env=%+v", code, got)
	}
	// Drain the second turn that INTERIM finishes on its own before reusing cc.
	got, code = pmx(t, e, "wait", "cc", "--turn", "--until", `(?m)^DONE: STATUS: done$`, "--timeout", "15s")
	if code != 0 || got.Status != "turn-end" || got.Until != "matched" {
		t.Fatalf("drain second turn: code=%d env=%+v", code, got)
	}

	// Silent background child with a static screen: before the process-tree
	// check, PAIRMUX_TURN_QUIET=2s returned until="unmatched" after 2s. With
	// the check, pairmux sees the live descendant and waits for the real end.
	t.Setenv("PAIRMUX_TURN_QUIET", "2s")
	got, code = pmx(t, e, "ask", "cc", "--no-brief", "--until", `(?m)^DONE: BG-DONE$`, "--timeout", "20s", "BGJOB\nBG-DONE")
	if code != 0 || got.Status != "turn-end" || got.Until != "matched" || got.Output != "DONE: BG-DONE" {
		t.Fatalf("ask --until with silent background child: code=%d env=%+v", code, got)
	}

	// With a short quiet window and a pattern nothing matches (and no child
	// process running), ask returns the last reply with until="unmatched".
	// 3s leaves room for slow CI runners to spawn the Stop hook after printing.
	t.Setenv("PAIRMUX_TURN_QUIET", "3s")
	got, code = pmx(t, e, "ask", "cc", "--no-brief", "--until", `NEVER-MATCHES`, "--timeout", "15s", "FINAL-PLAIN")
	if code != 0 || got.Status != "turn-end" || got.Until != "unmatched" || got.Output != "DONE: FINAL-PLAIN" {
		t.Fatalf("ask --until unmatched: code=%d env=%+v", code, got)
	}

	// Restore the default quiet window before the gather so a slow hook spawn
	// between mid's interim end and its second turn start cannot trigger unmatched.
	t.Setenv("PAIRMUX_TURN_QUIET", "30s")
	// Gather of two agents: one answers at once (ok), one goes through an interim end (mid).
	newAgent(t, e, "mid", "claude", "--interim")
	got, code = pmx(t, e, "ask", "mid,ok", "--no-brief", "--until", `(?m)^DONE: `, "--timeout", "15s", "STATUS: all")
	if code != 0 || got.Status != "gathered" || len(got.Results) != 2 {
		t.Fatalf("gather ask --until: code=%d env=%+v", code, got)
	}
	for _, row := range got.Results {
		if row.Status != "turn-end" || row.Until != "matched" || row.Output != "DONE: STATUS: all" {
			t.Fatalf("gather row: %+v", row)
		}
	}
}
