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
		{"an end with no start reported (Codex)", evs(sent, end), 1, 0, 0},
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
			if got := agentState(tc.events); got != tc.state {
				t.Errorf("agentState = %q, want %q", got, tc.state)
			}
		})
	}
	// Codex says nothing when a turn begins: a send after its last turn end
	// is all there is to go by.
	codex := evs(sent, end, sent)
	codex[1].Tool = agents.Codex
	if got := agentState(codex); got != agentWorking {
		t.Errorf("codex after a send = %q", got)
	}
	if got := agentState(codex[:2]); got != agentIdle {
		t.Errorf("codex after a turn end = %q", got)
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

func TestHookCommand(t *testing.T) {
	dir, j := turnDir(t)
	t.Setenv(TerminalDirEnv, dir)
	run := func(stdin string, args ...string) {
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
