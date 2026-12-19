package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// turnDir makes a terminal state directory a hook can write to.
func turnDir(t *testing.T) (string, *journal.Journal) {
	t.Helper()
	dir := t.TempDir()
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(core.Meta{Name: "w", Agent: agents.Claude, AgentHooks: hooksActive}); err != nil {
		t.Fatal(err)
	}
	return dir, j
}

func evs(types ...core.EventType) []core.Event {
	out := make([]core.Event, len(types))
	base := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for i, ty := range types {
		out[i] = core.Event{Type: ty, TS: base.Add(time.Duration(i) * time.Second), Text: string(ty)}
	}
	return out
}

func TestUnansweredTurn(t *testing.T) {
	const (
		sent, start, end, blocked, note = core.EvSent, core.EvTurnStart, core.EvTurnEnd, core.EvTurnBlocked, core.EvNote
	)
	for _, tc := range []struct {
		name    string
		events  []core.Event
		at      int // index of the turn end expected, -1 for none
		dur     time.Duration
		earlier int // turns that ended before it since the same send
	}{
		{"nothing yet", evs(core.EvCreated), -1, 0, 0},
		{"sent, still working", evs(sent, start), -1, 0, 0},
		{"answered", evs(sent, start, end), 2, time.Second, 0},
		{"the latest end after the send, when the agent went on by itself", evs(sent, start, end, start, end), 4, time.Second, 1},
		{"a later end with no start reported", evs(sent, start, end, end), 3, 0, 1},
		{"a newer turn is under way", evs(sent, start, end, start), -1, 0, 0},
		{"a newer turn stopped at a prompt", evs(sent, start, end, blocked), -1, 0, 0},
		{"steered: the turn it interrupted ended, its own has begun", evs(sent, start, sent, end, start), -1, 0, 0},
		{"steered: its own turn ended", evs(sent, start, sent, end, start, end), 5, time.Second, 1},
		{"an old turn is not the answer to a new send", evs(sent, start, end, sent), -1, 0, 0},
		{"a new send, answered", evs(sent, start, end, sent, start, note, end), 6, 2 * time.Second, 0},
		{"an end with no start reported (notify only)", evs(sent, end), 1, 0, 0},
		{"a turn nobody sent for", evs(core.EvCreated, start, end), 2, time.Second, 0},
		{"blocked on the way", evs(sent, start, blocked, start, end), 4, 3 * time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			end, started, earlier, ok := unansweredTurn(tc.events)
			if ok && earlier != tc.earlier {
				t.Errorf("earlier = %d, want %d", earlier, tc.earlier)
			}
			if ok != (tc.at >= 0) {
				t.Fatalf("ok = %v", ok)
			}
			if !ok {
				return
			}
			if !end.TS.Equal(tc.events[tc.at].TS) {
				t.Errorf("turn end = %v, want event %d", end.TS, tc.at)
			}
			if got := end.TS.Sub(started); !started.IsZero() && got != tc.dur || started.IsZero() && tc.dur != 0 {
				t.Errorf("duration = %v, want %v", got, tc.dur)
			}
		})
	}
}

func TestBlockedNowAndAgentState(t *testing.T) {
	const (
		sent, start, end, blocked = core.EvSent, core.EvTurnStart, core.EvTurnEnd, core.EvTurnBlocked
	)
	for _, tc := range []struct {
		name    string
		events  []core.Event
		blocked bool
		state   string
	}{
		{"before the CLI said anything", evs(core.EvCreated), false, ""},
		{"working", evs(sent, start), false, agentWorking},
		{"idle", evs(sent, start, end), false, agentIdle},
		{"blocked", evs(sent, start, blocked), true, agentBlocked},
		{"a note does not answer a prompt", evs(sent, start, blocked, core.EvNote), true, agentBlocked},
		{"answered by the driver", evs(sent, start, blocked, sent), false, agentWorking},
		{"answered in the pane", evs(sent, start, blocked, start), false, agentWorking},
		{"ended after a block", evs(sent, start, blocked, start, end), false, agentIdle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := blockedNow(tc.events); ok != tc.blocked {
				t.Errorf("blockedNow = %v", ok)
			}
			for _, meta := range []core.Meta{{Agent: agents.Claude}, {Agent: agents.Codex, AgentStarts: true}} {
				if got := agentState(tc.events, meta); got != tc.state {
					t.Errorf("%s agentState = %q, want %q", meta.Agent, got, tc.state)
				}
			}
		})
	}
	// Only a Codex with notify alone needs to infer starts from sends.
	meta := core.Meta{Agent: agents.Codex, AgentHooks: hooksActive}
	codex := evs(sent, end, sent)
	codex[1].Tool = agents.Codex
	if got := agentState(codex, meta); got != agentWorking {
		t.Errorf("codex after a send = %q", got)
	}
	if got := agentState(codex[:2], meta); got != agentIdle {
		t.Errorf("codex after a turn end = %q", got)
	}
	codex[0].Text = "tell+brief+unsubmitted"
	if got := agentState(codex[:1], meta); got != "" {
		t.Errorf("codex after a paste without Enter = %q", got)
	}
	codex[0].Text = "tell+brief"
	if got := agentState(codex[:1], meta); got != agentWorking {
		t.Errorf("notify only, first tell = %q", got)
	}
	meta.AgentStarts = true
	if got := agentState(codex[:1], meta); got != "" {
		t.Errorf("native hooks, first tell before a start = %q", got)
	}
	if got := agentState(codex, meta); got != agentIdle {
		t.Errorf("native hooks, send after an end = %q", got)
	}
}

func TestRecordTurn(t *testing.T) {
	dir, j := turnDir(t)
	long := strings.Repeat("變更摘要 ", 200) // multi-byte, longer than the preview
	for _, sig := range []agents.Signal{
		{Kind: agents.TurnStart},
		{Kind: agents.TurnBlocked, Message: "  Claude needs your permission  "},
		{Kind: agents.TurnStart, Reason: agents.Resumed},
		{Kind: agents.TurnEnd, Message: long, Turn: "u1"},
		{Kind: agents.TurnEnd, Reason: "error"},
		{Kind: agents.None},
	} {
		if err := recordTurn(dir, agents.Claude, sig); err != nil {
			t.Fatal(err)
		}
	}
	got, err := j.Events()
	if err != nil || len(got) != 5 {
		t.Fatalf("events = %d, %v", len(got), err)
	}
	if got[1].Type != core.EvTurnBlocked || got[1].Text != "Claude needs your permission" {
		t.Errorf("blocked = %+v", got[1])
	}
	if got[2].Reason != agents.Resumed {
		t.Errorf("resumed = %+v", got[2])
	}
	end := got[3]
	if end.Type != core.EvTurnEnd || end.Tool != agents.Claude || end.Turn != "u1" || end.File == "" {
		t.Fatalf("turn end = %+v", end)
	}
	if len(end.Text) > turnPreview || !strings.HasPrefix(long, end.Text) || !json.Valid([]byte(`"`+end.Text+`"`)) {
		t.Errorf("preview is not a clean prefix: %d bytes", len(end.Text))
	}
	msg, path := turnMessage(dir, end)
	if msg != strings.TrimSpace(long) || path != filepath.Join(dir, end.File) {
		t.Errorf("turnMessage = %d bytes at %q", len(msg), path)
	}
	if fi, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Errorf("turn file: %v %v", fi, err)
	}
	// Without its file a turn end still has the part the event kept.
	_ = os.Remove(path)
	if msg, path := turnMessage(dir, end); msg != end.Text || path != "" {
		t.Errorf("without the file: %q, %q", msg, path)
	}
	if got[4].File != "" || got[4].Reason != "error" {
		t.Errorf("failed turn = %+v", got[4])
	}
	// An event cannot name a file outside the terminal's directory.
	if msg, path := turnMessage(dir, core.Event{Text: "kept", File: "../../etc/passwd"}); msg != "kept" || path != "" {
		t.Errorf("escaping file: %q, %q", msg, path)
	}
}

func TestRecordTurnNeedsItsTerminal(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "pruned")
	if err := recordTurn(gone, agents.Claude, agents.Signal{Kind: agents.TurnEnd, Message: "x"}); err == nil {
		t.Error("a hook wrote to a terminal that is gone")
	}
	if _, err := os.Stat(gone); err == nil {
		t.Error("a hook recreated a pruned terminal's directory")
	}
	// A directory that is no terminal's gets nothing from a hook that names
	// it: no marker, no state file, no event.
	stray := t.TempDir()
	c := newTestCtx(&bytes.Buffer{}, false)
	old := hookStdin
	defer func() { hookStdin = old }()
	for _, run := range [][]string{
		{"claude", "Notification", "--dir", stray},
		{"agy", "statusline", "--dir", stray},
		{"codex", "notify", "--dir", stray, `{"type":"agent-turn-complete","last-assistant-message":"x"}`},
	} {
		hookStdin = func() io.Reader {
			return strings.NewReader(`{"hook_event_name":"Notification","notification_type":"permission_prompt","message":"m","agent_state":"working"}`)
		}
		if rc := c.cmdHook(run); rc != 0 {
			t.Errorf("hook %v = %d", run, rc)
		}
	}
	if left, _ := os.ReadDir(stray); len(left) != 0 {
		t.Errorf("a hook wrote %d file(s) into a directory that is no terminal's", len(left))
	}
	// A terminal whose meta cannot be read may be one that keeps nothing its
	// program says: nothing is written for it.
	dir, j := turnDir(t)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recordTurn(dir, agents.Claude, agents.Signal{Kind: agents.TurnEnd, Message: "words"}); err == nil {
		t.Error("a turn was recorded for a terminal whose meta cannot be read")
	}
	if all, _ := j.Events(); len(all) != 0 {
		t.Errorf("events = %+v", all)
	}
}

// Two turns ending in one tick of the clock each keep their message, and a
// terminal keeps only its latest turns' files.
func TestTurnFiles(t *testing.T) {
	dir, _ := turnDir(t)
	ts := time.Date(2026, 12, 17, 1, 2, 3, 4, time.UTC)
	a, err := writeTurnFile(dir, ts, "one")
	if err != nil {
		t.Fatal(err)
	}
	b, err := writeTurnFile(dir, ts, "two")
	if err != nil || a == b {
		t.Fatalf("second file in the same tick: %q, %q (%v)", a, b, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, b)); string(got) != "two\n" {
		t.Errorf("second file = %q", got)
	}
	for i := 0; i < turnFilesKept+5; i++ {
		if _, err := writeTurnFile(dir, ts.Add(time.Duration(i+1)*time.Second), "x"); err != nil {
			t.Fatal(err)
		}
	}
	left, _ := os.ReadDir(filepath.Join(dir, turnsDir))
	if len(left) != turnFilesKept {
		t.Fatalf("%d turn files kept, want %d", len(left), turnFilesKept)
	}
	if _, err := os.Stat(filepath.Join(dir, a)); err == nil {
		t.Error("the oldest turn file is still there")
	}
}

func TestTurnEndEnvelope(t *testing.T) {
	dir, j := turnDir(t)
	target := &waitTarget{name: "w", j: j}
	big := strings.Repeat("0123456789", turnOutputMax/10+500)
	if err := recordTurn(dir, agents.Codex, agents.Signal{Kind: agents.TurnEnd, Message: big}); err != nil {
		t.Fatal(err)
	}
	all, _ := j.Events()
	e := turnEndEnvelope(target, all[0], all[0].TS.Add(-1500*time.Millisecond), 0)
	if e.Status != "turn-end" || e.DurationMS == nil || *e.DurationMS != 1500 {
		t.Errorf("envelope = %+v", e)
	}
	if e.Truncated == nil || len(e.Output) > turnOutputMax+200 || !strings.Contains(e.Truncated.GetFull, filepath.Join(dir, all[0].File)) {
		t.Errorf("a long message was not cut with a pointer to its file: %d bytes, %+v", len(e.Output), e.Truncated)
	}
	if !strings.HasPrefix(e.Output, "0123456789") || !strings.HasSuffix(e.Output, "0123456789") {
		t.Errorf("the cut lost the message's start or end")
	}
	failed := turnEndEnvelope(target, core.Event{Type: core.EvTurnEnd, Reason: "error", Text: "rate limited"}, time.Time{}, 0)
	if failed.Status != "turn-failed" || failed.Output != "rate limited" || failed.DurationMS != nil {
		t.Errorf("failed turn = %+v", failed)
	}
	silent := turnEndEnvelope(target, core.Event{Type: core.EvTurnEnd}, time.Time{}, 2)
	if len(silent.Next) == 0 || !strings.Contains(silent.Next[len(silent.Next)-1], "2 earlier turn(s)") {
		t.Errorf("earlier turns are not mentioned: %q", silent.Next)
	}
	if silent.Status != "turn-end" || !strings.Contains(strings.Join(silent.Next, "\n"), "peek w --screen") {
		t.Errorf("a turn with no message = %+v", silent)
	}
}

func hookRunner(t *testing.T) func(string, ...string) {
	return func(stdin string, args ...string) {
		t.Helper()
		old := hookStdin
		hookStdin = func() io.Reader { return strings.NewReader(stdin) }
		defer func() { hookStdin = old }()
		var out bytes.Buffer
		c := &Ctx{Stdout: &out}
		if rc := c.cmdHook(args); rc != 0 || out.Len() != 0 {
			t.Fatalf("hook %v: rc=%d output=%q (a hook prints nothing and exits 0)", args, rc, out.String())
		}
	}
}

func TestHookCommand(t *testing.T) {
	dir, j := turnDir(t)
	t.Setenv(TerminalDirEnv, dir)
	run := hookRunner(t)
	run(`{"hook_event_name":"UserPromptSubmit","prompt":"hi"}`, "claude", "UserPromptSubmit")
	run(`{"notification_type":"permission_prompt","message":"Claude needs your permission"}`, "claude", "Notification")
	if _, err := os.Stat(filepath.Join(dir, agents.BlockedMarker)); err != nil {
		t.Fatalf("a blocked turn left no marker: %v", err)
	}
	run(`{"tool_name":"Bash"}`, "claude", "PostToolUse")
	if _, err := os.Stat(filepath.Join(dir, agents.BlockedMarker)); err == nil {
		t.Fatal("the marker outlived the prompt")
	}
	run(`{"tool_name":"Bash"}`, "claude", "PostToolUse") // not blocked: nothing resumed
	run(`{"hook_event_name":"Stop","last_assistant_message":"DONE"}`, "claude", "Stop")
	run(`not json`, "claude", "Stop")
	run(``, "claude")
	run(``)

	var spawned [][]string
	oldSpawn := hookSpawn
	hookSpawn = func(argv []string) { spawned = append(spawned, argv) }
	defer func() { hookSpawn = oldSpawn }()
	payload := `{"type":"agent-turn-complete","turn-id":"u1","last-assistant-message":"codex done"}`
	run(``, "codex", "notify", "--then", `["/bin/notifier","turn-ended"]`, payload)
	run(``, "codex", "notify", `{"type":"agent-turn-complete","last-assistant-message":"{\"title\":\"T\"}"}`)
	if len(spawned) != 1 || strings.Join(spawned[0], "|") != "/bin/notifier|turn-ended|"+payload {
		t.Errorf("chained notify = %q", spawned)
	}

	got, _ := j.Events()
	var kinds []string
	for _, ev := range got {
		kinds = append(kinds, string(ev.Type)+":"+ev.Tool+":"+ev.Reason)
	}
	want := "turn_start:claude:,turn_blocked:claude:,turn_start:claude:resumed,turn_end:claude:,turn_end:claude:,turn_end:codex:"
	if strings.Join(kinds, ",") != want {
		t.Errorf("events:\n got %s\nwant %s", strings.Join(kinds, ","), want)
	}
	if got[3].Text != "DONE" || got[5].Text != "codex done" || got[5].Turn != "u1" {
		t.Errorf("messages = %q, %q", got[3].Text, got[5].Text)
	}

	// Outside a pairmux terminal a hook has nowhere to write, and says nothing.
	t.Setenv(TerminalDirEnv, "")
	run(`{"hook_event_name":"Stop","last_assistant_message":"lost"}`, "claude", "Stop")
	if after, _ := j.Events(); len(after) != len(got) {
		t.Error("a hook with no terminal wrote an event")
	}
	// A hook that names its terminal needs nothing from the environment: that
	// is how a --bare program's hooks reach it.
	run(`{"hook_event_name":"Stop","last_assistant_message":"named"}`, "claude", "Stop", "--dir", dir)
	run(``, "codex", "notify", "--dir", dir, "--then", `["/bin/notifier"]`, `{"type":"agent-turn-complete","last-assistant-message":"named too"}`)
	after, _ := j.Events()
	if len(after) != len(got)+2 || after[len(after)-2].Text != "named" || after[len(after)-1].Text != "named too" || len(spawned) != 2 {
		t.Errorf("hooks naming their terminal: %d events (had %d), chained %q", len(after), len(got), spawned)
	}
}

func TestReportsTurnStart(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"agent":"claude","agent_hooks":"active"}`, true},
		{`{"agent":"claude","agent_hooks":"none"}`, false},
		{`{"agent":"agy","agent_hooks":"active"}`, true},
		{`{"agent":"codex","agent_hooks":"active"}`, false},
		{`{"agent":"codex","agent_hooks":"active","agent_starts":true}`, true},
		{`{}`, false},
	} {
		var meta core.Meta
		if err := json.Unmarshal([]byte(tc.body), &meta); err != nil {
			t.Fatal(err)
		}
		if got := reportsTurnStart(meta); got != tc.want {
			t.Errorf("%s: reportsTurnStart = %v", tc.body, got)
		}
	}
}

func TestNewCodexRecordsStarts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native Codex hooks need sh")
	}
	t.Setenv(AgentHooksEnv, "")
	withPolicy(t, "")
	bin := t.TempDir()
	program := filepath.Join(bin, "codex")
	if err := os.WriteFile(program, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	oldProbe, oldStdin := agentProbe, envStdin
	defer func() { agentProbe, envStdin = oldProbe, oldStdin }()
	envStdin = func() (io.Reader, bool) {
		return strings.NewReader("PATH=/elsewhere\x00PAIRMUX_CODEX_HOOKS=notify\x00"), false
	}
	agentProbe = func(got, cwd string, env []string) string {
		if got != program || cwd != bin || strings.Join(env, "|") != "PATH="+bin {
			t.Fatal("version probe did not use the program's directory and environment")
		}
		return "codex-cli 0.177.3"
	}
	for name, prefix := range map[string]string{"native": "env -u PAIRMUX_CODEX_HOOKS ", "legacy": ""} {
		var buf bytes.Buffer
		c := builtinCtx(t, &buf)
		line := prefix + "PATH='" + bin + "' codex"
		if rc := c.cmdNew([]string{"--name", name, "--env-stdin", "--no-log", "--cwd", bin, "--cmd", line}); rc != 0 {
			t.Fatalf("new %s: %s", name, buf.String())
		}
		meta, err := (&journal.Journal{Dir: c.terminalDir(name)}).ReadMeta()
		if err != nil || meta.Agent != agents.Codex || meta.AgentHooks != hooksActive || meta.AgentStarts != (name == "native") {
			t.Errorf("new %s: meta = %+v, %v", name, meta, err)
		}
	}
}

func TestCodexHookCommand(t *testing.T) {
	dir, j := turnDir(t)
	run := hookRunner(t)
	hook := func(event, payload string) { run(payload, "codex", event, "--dir", dir) }
	marker := filepath.Join(dir, agents.BlockedMarker)
	hook("user_prompt_submit", `{"turn_id":"a","prompt":"hi"}`)
	hook("post_tool_use", `{"turn_id":"a"}`) // the sandboxed attempt
	hook("permission_request", `{"turn_id":"a","tool_input":{"description":"Allow it?"}}`)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("no blocked marker: %v", err)
	}
	hook("post_tool_use", `{"turn_id":"a"}`)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the marker outlived the approval")
	}
	hook("post_tool_use", `{"turn_id":"a"}`)
	hook("stop", `{"turn_id":"a","last_assistant_message":"DONE"}`)

	// Even if the next turn is already blocked, the duplicate only runs
	// the user's program. It cannot answer or unblock the new turn.
	hook("user_prompt_submit", `{"turn_id":"b"}`)
	hook("permission_request", `{"turn_id":"b","tool_input":{"command":"touch x"}}`)
	var spawned []string
	old := hookSpawn
	hookSpawn = func(args []string) { spawned = args }
	defer func() { hookSpawn = old }()
	const payload = `{"type":"agent-turn-complete","turn-id":"a","last-assistant-message":"duplicate"}`
	run("", "codex", "notify", "--dir", dir, "--then", `["mine","arg"]`, payload)
	if strings.Join(spawned, "|") != "mine|arg|"+payload {
		t.Errorf("chained notify = %q", spawned)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("a duplicate notify cleared the next turn's marker")
	}
	hook("interrupt", `{"turn_id":"b"}`)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the marker outlived the refusal")
	}
	hook("post_tool_use", `{"turn_id":"b"}`)
	got, err := j.Events()
	if err != nil || len(got) != 7 {
		t.Fatalf("events = %+v, %v", got, err)
	}
	if got[0].Type != core.EvTurnStart || got[1].Text != "Allow it?" || got[2].Reason != agents.Resumed ||
		got[3].Type != core.EvTurnEnd || got[3].Turn != "a" || got[3].Text != "DONE" || got[3].Tool != agents.Codex ||
		got[4].Type != core.EvTurnStart || got[5].Text != "touch x" || got[6].Reason != "interrupted" || got[6].File != "" {
		t.Fatalf("events = %+v", got)
	}
	if files, _ := os.ReadDir(filepath.Join(dir, turnsDir)); len(files) != 1 {
		t.Errorf("got %d turn files, want only the Stop message", len(files))
	}
	// With no Stop, notify remains enough to finish a new turn.
	run("", "codex", "notify", "--dir", dir, `{"type":"agent-turn-complete","turn-id":"c","last-assistant-message":"fallback"}`)
	if all, _ := j.Events(); len(all) != 8 || all[7].Text != "fallback" {
		t.Fatalf("notify without Stop: %+v", all)
	}
}

// The test pane acknowledges a tell synchronously so the actual tell and
// wait commands can run against a journal without a terminal or a CLI.
type codexPane struct {
	*fakeBuiltin
	onEnter func()
}

func (p *codexPane) SendKeys(_ string, keys ...string) error {
	if len(keys) == 1 && keys[0] == "Enter" && p.onEnter != nil {
		p.onEnter()
	}
	return nil
}

func TestCodexTellAndWait(t *testing.T) {
	withPolicy(t, "")
	var buf bytes.Buffer
	c := builtinCtx(t, &buf, "w")
	pane := &codexPane{fakeBuiltin: c.Mux.(*fakeBuiltin)}
	c.Mux = pane
	dir := c.terminalDir("w")
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	meta := core.Meta{Name: "w", Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true}
	if err := j.WriteMeta(meta); err != nil {
		t.Fatal(err)
	}
	run := hookRunner(t)
	pane.onEnter = func() { run(`{"turn_id":"a"}`, "codex", "user_prompt_submit", "--dir", dir) }
	tell := func() output.Envelope {
		buf.Reset()
		c.cmdTell([]string{"w", "do the work"}, false)
		return decode(t, &buf)
	}
	wait := func() output.Envelope {
		buf.Reset()
		c.cmdWait([]string{"w", "--turn", "--timeout", "100ms"})
		return decode(t, &buf)
	}
	if e := tell(); e.Status != "delivered" || e.Agent == nil || e.Agent.State != agentWorking {
		t.Fatalf("new turn = %+v", e)
	}
	if e := tell(); e.Error == nil || e.Error.Code != output.CodeBusy {
		t.Fatalf("working = %+v", e)
	}
	run(`{"turn_id":"a","tool_input":{"description":"Allow it?"}}`, "codex", "permission_request", "--dir", dir)
	if e := wait(); e.Status != "blocked" || e.Output != "Allow it?" || !strings.Contains(strings.Join(e.Next, " "), "wait w --turn") {
		t.Fatalf("waiting at prompt = %+v", e)
	}
	if e := tell(); e.Error == nil || e.Error.Code != output.CodeBusy {
		t.Fatalf("blocked = %+v", e)
	}
	run(`{"turn_id":"a"}`, "codex", "interrupt", "--dir", dir)
	if e := wait(); e.Status != "turn-failed" || e.Output != "" || !strings.Contains(strings.Join(e.Next, " "), "interrupted") {
		t.Fatalf("interrupted = %+v", e)
	}
	if got := agentInfo(meta, true, j).State; got != agentIdle {
		t.Errorf("after interruption = %q", got)
	}
}

func TestAgyStatusline(t *testing.T) {
	dir, j := turnDir(t)
	transcript := filepath.Join(t.TempDir(), "transcript.jsonl")
	status := func(state string, pending bool) []byte {
		b, _ := json.Marshal(map[string]any{"agent_state": state, "transcript_path": transcript, "tool_confirmation_pending": pending})
		return b
	}
	write := func(lines ...string) {
		t.Helper()
		f, err := os.OpenFile(transcript, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for _, l := range lines {
			_, _ = f.WriteString(l + "\n")
		}
	}
	reply := func(s string) string {
		return `{"type":"PLANNER_RESPONSE","source":"MODEL","content":"` + s + `"}`
	}
	agyStatusline(dir, status("authenticating", false))
	agyStatusline(dir, status("idle", false)) // the first idle is not a turn ending
	write(reply("an earlier session's answer"))
	agyStatusline(dir, status("working", false))
	agyStatusline(dir, status("working", false)) // no change, no event
	agyStatusline(dir, status("working", true))
	agyStatusline(dir, status("tool_use", false))
	write(reply("first"), reply("the answer"))
	agyStatusline(dir, status("idle", false))
	agyStatusline(dir, status("idle", false))

	got, _ := j.Events()
	var kinds []string
	for _, ev := range got {
		kinds = append(kinds, string(ev.Type))
	}
	if want := "turn_start,turn_blocked,turn_start,turn_end"; strings.Join(kinds, ",") != want {
		t.Fatalf("events = %s, want %s", strings.Join(kinds, ","), want)
	}
	if msg, _ := turnMessage(dir, got[3]); msg != "the answer" {
		t.Errorf("final message = %q", msg)
	}
}

// agy starts its status-line command again before the last run has ended:
// runs that overlap on one change of state report it once.
func TestAgyStatuslineOverlapping(t *testing.T) {
	dir, j := turnDir(t)
	transcript := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"type":"PLANNER_RESPONSE","source":"MODEL","content":"done"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status := func(state string) []byte {
		b, _ := json.Marshal(map[string]any{"agent_state": state, "transcript_path": transcript})
		return b
	}
	for round := 0; round < 5; round++ {
		for _, state := range []string{"working", "idle"} {
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					agyStatusline(dir, status(state))
				}()
			}
			wg.Wait()
		}
	}
	got, _ := j.Events()
	var kinds []string
	for _, ev := range got {
		kinds = append(kinds, string(ev.Type))
	}
	if want := strings.TrimSuffix(strings.Repeat("turn_start,turn_end,", 5), ","); strings.Join(kinds, ",") != want {
		t.Fatalf("events = %s\nwant     %s", strings.Join(kinds, ","), want)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) != 0 {
		t.Errorf("temporary files left behind: %q", left)
	}
}

func TestAgentHints(t *testing.T) {
	_, j := turnDir(t)
	generic := []string{"pairmux peek w", "pairmux send w --text ... --enter"}
	got := agentHints(generic, j, "w")
	if len(got) != 2 || !strings.HasPrefix(got[1], `pairmux ask w "..."`) || generic[1] != "pairmux send w --text ... --enter" {
		t.Errorf("agent terminal: %q (input %q)", got, generic)
	}
	plain, err := journal.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.WriteMeta(core.Meta{Name: "w"}); err != nil {
		t.Fatal(err)
	}
	if got := agentHints(generic, plain, "w"); got[1] != generic[1] {
		t.Errorf("a terminal with no agent: %q", got)
	}
}

// --no-log keeps nothing the program says: a turn is recorded, its words are not.
func TestRecordTurnNoLog(t *testing.T) {
	dir := t.TempDir()
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(core.Meta{Name: "w", Agent: agents.Claude, AgentHooks: hooksActive, NoLog: true}); err != nil {
		t.Fatal(err)
	}
	for _, sig := range []agents.Signal{
		{Kind: agents.TurnBlocked, Message: "Claude needs your permission to read secrets.env"},
		{Kind: agents.TurnEnd, Message: "the token is hunter2"},
	} {
		if err := recordTurn(dir, agents.Claude, sig); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := j.Events()
	if len(got) != 2 || got[0].Type != core.EvTurnBlocked || got[1].Type != core.EvTurnEnd {
		t.Fatalf("events = %+v", got)
	}
	for _, ev := range got {
		if ev.Text != "" || ev.File != "" {
			t.Errorf("a --no-log terminal kept the agent's words: %+v", ev)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, turnsDir)); len(entries) != 0 {
		t.Errorf("turn files written for a --no-log terminal: %d", len(entries))
	}
}

// The dashboard a person watches says what each agent is doing, and flags
// one that waits at a permission prompt like any terminal that needs them.
func TestWatchTableAgents(t *testing.T) {
	var b strings.Builder
	writeWatchTable(&b, []watchRow{
		{name: "api", status: core.StatusRunning, mode: "sentinel", agent: "claude working"},
		{name: "web", status: core.StatusRunning, mode: "sentinel", agent: "agy blocked", blocked: true},
		{name: "old", status: core.StatusDead, mode: "sentinel", agent: "codex", blocked: true},
		{name: "sh", status: core.StatusIdle, mode: "hooks"},
	})
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("table:\n%s", b.String())
	}
	for i, want := range []struct{ prefix, suffix string }{
		{"   api", "-  [claude working]"},
		{"!! web", "-  [agy blocked]"},
		{"xx old", "-  [codex]"},
		{"   sh ", " -"},
	} {
		if got := lines[i+1]; !strings.HasPrefix(got, want.prefix) || !strings.HasSuffix(got, want.suffix) {
			t.Errorf("row %d = %q, want %q … %q", i, got, want.prefix, want.suffix)
		}
	}
}

// Claude Code reports one permission prompt twice: as it draws it, and in a
// notification some seconds later. That is one blocked turn, told with what
// is asked for.
func TestClaudePromptReportedTwice(t *testing.T) {
	dir, j := turnDir(t)
	t.Setenv(TerminalDirEnv, dir)
	run := hookRunner(t)
	run(`{"hook_event_name":"UserPromptSubmit","prompt":"hi"}`, "claude", "UserPromptSubmit")
	run(`{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"touch x"}}`, "claude", "PermissionRequest")
	run(`{"hook_event_name":"Notification","notification_type":"permission_prompt","message":"Claude needs your permission"}`, "claude", "Notification")
	evs, err := j.Events()
	if err != nil {
		t.Fatal(err)
	}
	var blocked []string
	for _, ev := range evs {
		if ev.Type == core.EvTurnBlocked {
			blocked = append(blocked, ev.Text)
		}
	}
	if len(blocked) != 1 || blocked[0] != "Bash: touch x" {
		t.Fatalf("blocked events = %q, want the one that names the request", blocked)
	}
	// Answered, and then a second prompt in the same turn is a new block.
	run(`{"tool_name":"Bash"}`, "claude", "PostToolUse")
	run(`{"hook_event_name":"PermissionRequest","tool_name":"Write","tool_input":{"file_path":"/tmp/a"}}`, "claude", "PermissionRequest")
	evs, _ = j.Events()
	if last := evs[len(evs)-1]; last.Type != core.EvTurnBlocked || last.Text != "Write: /tmp/a" {
		t.Fatalf("last event = %+v, want the second prompt", last)
	}
}

// A driver that refuses a prompt with a key leaves the marker behind and the
// agent in its turn. The next prompt is a new one, and the notification that
// follows it still is not.
func TestClaudePromptAfterAKeyRefusal(t *testing.T) {
	dir, j := turnDir(t)
	t.Setenv(TerminalDirEnv, dir)
	run := hookRunner(t)
	const notification = `{"hook_event_name":"Notification","notification_type":"permission_prompt","message":"Claude needs your permission"}`
	run(`{"hook_event_name":"UserPromptSubmit","prompt":"hi"}`, "claude", "UserPromptSubmit")
	run(`{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"rm a"}}`, "claude", "PermissionRequest")
	if err := j.AppendEvent(core.Event{TS: time.Now().UTC(), Type: core.EvSent, Text: "Escape"}); err != nil {
		t.Fatal(err)
	}
	run(`{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"rm b"}}`, "claude", "PermissionRequest")
	run(notification, "claude", "Notification")
	got, _ := j.Events()
	if n := len(got); n != 4 || got[n-1].Type != core.EvTurnBlocked || got[n-1].Text != "Bash: rm b" {
		t.Fatalf("events = %+v, want the second prompt recorded once", got)
	}
	// A CLI that tells of a prompt only in its notification (a terminal
	// made before PermissionRequest was listened to) is heard the same way.
	if err := j.AppendEvent(core.Event{TS: time.Now().UTC(), Type: core.EvSent, Text: "Escape"}); err != nil {
		t.Fatal(err)
	}
	run(notification, "claude", "Notification")
	got, _ = j.Events()
	if n := len(got); n != 6 || got[n-1].Type != core.EvTurnBlocked {
		t.Fatalf("events = %+v, want the notification alone to record a prompt", got)
	}
}

// Codex starts notify without waiting for it. One that arrives after the
// next turn has ended is still the turn Stop already reported.
func TestCodexLateNotify(t *testing.T) {
	dir, j := turnDir(t)
	run := hookRunner(t)
	hook := func(event, payload string) { run(payload, "codex", event, "--dir", dir) }
	hook("user_prompt_submit", `{"turn_id":"a"}`)
	hook("stop", `{"turn_id":"a","last_assistant_message":"first"}`)
	hook("user_prompt_submit", `{"turn_id":"b"}`)
	hook("stop", `{"turn_id":"b","last_assistant_message":"second"}`)
	run("", "codex", "notify", "--dir", dir, `{"type":"agent-turn-complete","turn-id":"a","last-assistant-message":"first"}`)
	got, _ := j.Events()
	if n := len(got); n != 4 || got[n-1].Text != "second" {
		t.Fatalf("events = %+v, want the late notify dropped", got)
	}
}

// Hooks are separate processes and some are not waited for: whatever order
// they run in, the marker and the events must tell the same story.
func TestTurnHooksRunOneAtATime(t *testing.T) {
	dir, j := turnDir(t)
	marker := filepath.Join(dir, agents.BlockedMarker)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				turnHook(dir, agents.Codex, agents.Signal{Kind: agents.TurnBlocked, Message: "Allow it?"})
			} else {
				turnHook(dir, agents.Codex, agents.Signal{Kind: agents.TurnStart, Reason: agents.Resumed})
			}
		}(i)
	}
	wg.Wait()
	got, err := j.Events()
	if err != nil {
		t.Fatal(err)
	}
	_, blocked := blockedNow(got)
	_, statErr := os.Stat(marker)
	if blocked != (statErr == nil) {
		t.Fatalf("events say blocked=%v, marker present=%v: %+v", blocked, statErr == nil, got)
	}
}
