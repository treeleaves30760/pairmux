package cli

import (
	"bytes"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/state"
)

type scriptScreenMux struct {
	fakeBuiltin
	frames []string
	idx    int
}

func (m *scriptScreenMux) CapturePane(string, int) (string, error) {
	if len(m.frames) == 0 {
		return "idle prompt\n> \n", nil
	}
	i := m.idx
	if i >= len(m.frames) {
		i = len(m.frames) - 1
	}
	m.idx++
	return m.frames[i], nil
}

func quietTestTarget(t *testing.T, tool string, meta core.Meta, frames []string) (*Ctx, *waitTarget, *scriptScreenMux) {
	t.Helper()
	t.Setenv("PAIRMUX_TURN_QUIET", "")
	stateDir := t.TempDir()
	dir := t.TempDir()
	if meta.Name == "" {
		meta.Name = "w"
	}
	if meta.PaneID == "" {
		meta.PaneID = "%1"
	}
	if meta.Agent == "" {
		meta.Agent = tool
	}
	if meta.AgentHooks == "" {
		meta.AgentHooks = hooksActive
	}
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(meta); err != nil {
		t.Fatal(err)
	}
	m := &scriptScreenMux{
		fakeBuiltin: fakeBuiltin{panes: []mux.PaneInfo{{PaneID: "%1", Window: "w", Name: "w"}}},
		frames:      frames,
	}
	c := &Ctx{Mux: m, JSON: true, StateDir: stateDir, Stdout: &bytes.Buffer{}}
	tg := &waitTarget{
		name:      "w",
		term:      &state.Terminal{Name: "w", PaneID: "%1", Dir: dir, Alive: true, Meta: meta},
		j:         j,
		turn:      true,
		stable:    &stableState{},
		turnQuiet: &stableSpec{window: 500 * time.Millisecond},
	}
	return c, tg, m
}

func TestTurnQuietDecision(t *testing.T) {
	old := turnQuiet
	turnQuiet = 500 * time.Millisecond
	t.Cleanup(func() { turnQuiet = old })

	t.Run("open turn still for window fires stable and records turn_quiet", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true},
			[]string{"Codex idle\n> \n"})
		if err := tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"}); err != nil {
			t.Fatal(err)
		}
		if err := tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Codex, Turn: "turn-42"}); err != nil {
			t.Fatal(err)
		}
		if _, done := tg.pollTurn(); done {
			t.Fatal("open turn ended prematurely")
		}
		if !tg.turnOpen {
			t.Fatal("expected turnOpen=true")
		}
		now := time.Unix(1000, 0)
		if _, done, _, failed := c.pollTurnQuiet(tg, now); done || failed {
			t.Fatalf("first sample ended wait: done=%v failed=%v", done, failed)
		}
		env, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Second))
		if !done || failed || env.Status != "stable" {
			t.Fatalf("second sample: done=%v failed=%v env=%+v", done, failed, env)
		}
		if len(env.Next) < 3 ||
			!strings.Contains(env.Next[0], "codex reported the start of this turn but not its end") ||
			!strings.Contains(env.Next[0], "This is the screen, not the agent's final message.") ||
			!strings.Contains(env.Next[1], "pairmux peek w --screen") ||
			!strings.Contains(env.Next[2], "--steer") {
			t.Fatalf("unexpected next: %q", env.Next)
		}
		evs, err := tg.j.Events()
		if err != nil {
			t.Fatal(err)
		}
		last := evs[len(evs)-1]
		if last.Type != core.EvTurnQuiet || last.Tool != agents.Codex || last.Turn != "turn-42" {
			t.Fatalf("recorded event = %+v, want turn_quiet codex turn-42", last)
		}
		// ask populates Output with the screen.
		c.asking = true
		res := c.waitResult(tg, env)
		if !strings.Contains(res.Output, "Codex idle") {
			t.Fatalf("ask output = %q, want screen text", res.Output)
		}
	})

	t.Run("screen changing within window keeps waiting", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true},
			[]string{"Working 1s\n", "Working 2s\n", "Working 3s\n"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Codex, Turn: "t1"})
		tg.pollTurn()
		now := time.Unix(1000, 0)
		for i := 0; i < 3; i++ {
			if env, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Duration(i)*time.Second)); done || failed {
				t.Fatalf("tick %d: done=%v failed=%v env=%+v", i, done, failed, env)
			}
		}
	})

	t.Run("turn_end arriving first returns turn-end without turn_quiet", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true},
			[]string{"idle\n"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Codex, Turn: "t1"})
		tg.pollTurn()
		now := time.Unix(1000, 0)
		c.pollTurnQuiet(tg, now)
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnEnd, Tool: agents.Codex, Turn: "t1", Text: "DONE: ok"})
		env, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Second))
		if !done || failed || env.Status != "turn-end" || env.Output != "DONE: ok" {
			t.Fatalf("got done=%v failed=%v env=%+v", done, failed, env)
		}
		evs, _ := tg.j.Events()
		for _, ev := range evs {
			if ev.Type == core.EvTurnQuiet {
				t.Fatalf("unexpected turn_quiet when turn_end arrived first: %+v", evs)
			}
		}
	})

	t.Run("raw bytes arriving with unchanged rendered text still fires", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true},
			[]string{"Codex prompt\n> \n"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Codex, Turn: "t-anim"})
		tg.pollTurn()
		now := time.Unix(1000, 0)
		c.pollTurnQuiet(tg, now)
		// Simulate Codex's idle Kitty graphics animation writing raw bytes.
		if err := os.WriteFile(tg.j.RawPath(), []byte("\x1b_Ga=T,frame_043.png\x1b\\"), 0o600); err != nil {
			t.Fatal(err)
		}
		env, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Second))
		if !done || failed || env.Status != "stable" {
			t.Fatalf("raw bytes prevented quiet fallback: done=%v failed=%v env=%+v", done, failed, env)
		}
	})

	t.Run("no open turn does not fire", func(t *testing.T) {
		c, tg, m := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true},
			[]string{"idle\n"})
		tg.pollTurn()
		now := time.Unix(1000, 0)
		for i := 0; i < 3; i++ {
			if _, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Duration(i)*time.Second)); done || failed {
				t.Fatalf("fired without open turn at tick %d", i)
			}
		}
		if m.idx != 0 {
			t.Fatalf("captured screen %d times without an open turn", m.idx)
		}
	})

	t.Run("later wait repeats stable until a new tell is sent", func(t *testing.T) {
		_, tg, _ := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true},
			[]string{"idle\n"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Codex, Turn: "t1"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnQuiet, Tool: agents.Codex, Turn: "t1"})
		env, done := tg.pollTurn()
		if !done || env.Status != "stable" || !strings.Contains(env.Next[0], "reported the start of this turn") {
			t.Fatalf("repeat wait: done=%v env=%+v", done, env)
		}
		// After a new tell, pollTurn waits for the new turn.
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		if env, done := tg.pollTurn(); done {
			t.Fatalf("wait after new tell returned early: %+v", env)
		}
		if !tg.turnOpen {
			t.Fatal("expected turnOpen=true after new tell")
		}
	})
}

func TestTurnQuietJournalReadersAndLateEnd(t *testing.T) {
	dir, j := turnDir(t)
	meta := core.Meta{Name: "w", Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true}
	if err := j.WriteMeta(meta); err != nil {
		t.Fatal(err)
	}
	// Keep raw.log freshly modified so stillPrinting(j) is true (like Codex idle animation).
	if err := writeFileAt(j.RawPath(), "anim", time.Now()); err != nil {
		t.Fatal(err)
	}
	const (
		sent, start, quiet, end, blocked = core.EvSent, core.EvTurnStart, core.EvTurnQuiet, core.EvTurnEnd, core.EvTurnBlocked
	)
	seq := evs(sent, start, quiet)
	seq[0].Text = "tell"
	seq[1].Tool, seq[1].Turn = agents.Codex, "t-late"
	seq[2].Tool, seq[2].Turn = agents.Codex, "t-late"

	if turnInProgress(seq, j, meta) {
		t.Fatal("turnInProgress = true after turn_quiet")
	}
	c := &Ctx{JSON: true, Stdout: &bytes.Buffer{}}
	if _, busy := c.tellBusy("w", meta, seq, j); busy {
		t.Fatal("tellBusy refused a message after turn_quiet")
	}
	if got := agentState(seq, meta); got != agentIdle {
		t.Fatalf("agentState = %q, want idle", got)
	}
	if _, ok := blockedNow(append(evs(sent, start, blocked), core.Event{Type: quiet})); ok {
		t.Fatal("blockedNow = true after turn_quiet")
	}
	if _, _, _, open := openTurn(seq); open {
		t.Fatal("openTurn = true after turn_quiet")
	}
	if got, started, earlier, ok := unansweredTurn(seq); !ok || got.Type != quiet || started.IsZero() || earlier != 0 {
		t.Fatalf("unansweredTurn = (%+v, %v, %d, %v)", got, started, earlier, ok)
	}
	// Notify-only Codex also becomes idle after turn_quiet and working again on the next tell.
	notifyMeta := core.Meta{Name: "w", Agent: agents.Codex, AgentHooks: hooksActive}
	notifySeq := []core.Event{{Type: sent, Text: "tell"}, {Type: quiet, Tool: agents.Codex}}
	if turnInProgress(notifySeq, j, notifyMeta) {
		t.Fatal("notify-only turnInProgress = true after turn_quiet")
	}
	if got := agentState(notifySeq, notifyMeta); got != agentIdle {
		t.Fatalf("notify-only agentState = %q, want idle", got)
	}
	if got := agentState(append(notifySeq, core.Event{Type: sent, Text: "tell"}), notifyMeta); got != agentWorking {
		t.Fatalf("notify-only agentState after next tell = %q, want working", got)
	}

	// Late turn_end with nothing since turn_quiet (Codex-style turn id):
	// recorded so the agent's real message supersedes the screen fallback,
	// with started preserved from turn_start and earlier still 0.
	for _, ev := range seq {
		if err := j.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	turnHook(dir, agents.Codex, agents.Signal{Kind: agents.TurnEnd, Turn: "t-late", Message: "real final answer"})
	gotEvs, err := j.Events()
	if err != nil {
		t.Fatal(err)
	}
	if last := gotEvs[len(gotEvs)-1]; last.Type != end || last.Turn != "t-late" || last.Text != "real final answer" {
		t.Fatalf("late turn_end with nothing since turn_quiet not recorded: %+v", gotEvs)
	}
	if got, started, earlier, ok := unansweredTurn(gotEvs); !ok || got.Type != end || got.Text != "real final answer" ||
		!started.Equal(gotEvs[1].TS) || earlier != 0 {
		t.Fatalf("unansweredTurn after late turn_end = (%+v, %v, %d, %v), want started=%v earlier=0", got, started, earlier, ok, gotEvs[1].TS)
	}
	if got := agentState(gotEvs, meta); got != agentIdle {
		t.Fatalf("agentState after late turn_end = %q, want idle", got)
	}

	// A duplicate turn_end with the same id is still dropped.
	beforeDup := len(gotEvs)
	turnHook(dir, agents.Codex, agents.Signal{Kind: agents.TurnEnd, Turn: "t-late", Message: "duplicate"})
	if afterDup, _ := j.Events(); len(afterDup) != beforeDup {
		t.Fatalf("duplicate turn_end was recorded: %+v", afterDup)
	}

	// Late turn_end for a quieted turn after a new tell must be dropped.
	dir2, j2 := turnDir(t)
	if err := j2.WriteMeta(meta); err != nil {
		t.Fatal(err)
	}
	seq2 := append(evs(sent, start, quiet), core.Event{Type: sent, Text: "tell"})
	seq2[0].Text = "tell"
	seq2[1].Tool, seq2[1].Turn = agents.Codex, "t-old"
	seq2[2].Tool, seq2[2].Turn = agents.Codex, "t-old"
	for _, ev := range seq2 {
		if err := j2.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	turnHook(dir2, agents.Codex, agents.Signal{Kind: agents.TurnEnd, Turn: "t-old", Message: "stale"})
	gotEvs2, err := j2.Events()
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range gotEvs2 {
		if ev.Type == end {
			t.Fatalf("late turn_end after new tell was recorded: %+v", gotEvs2)
		}
	}
	if _, _, _, ok := unansweredTurn(gotEvs2); ok {
		t.Fatal("next tell's wait saw a stale answer from the late turn_end")
	}

	// No-id CLI (Claude Code): late turn_end with nothing since turn_quiet
	// behaves the same way — recorded, with started preserved and earlier 0.
	dir3, j3 := turnDir(t)
	claudeMeta := core.Meta{Name: "w", Agent: agents.Claude, AgentHooks: hooksActive, AgentStarts: true}
	if err := j3.WriteMeta(claudeMeta); err != nil {
		t.Fatal(err)
	}
	seq3 := evs(sent, start, quiet)
	seq3[0].Text = "tell"
	seq3[1].Tool = agents.Claude
	seq3[2].Tool = agents.Claude
	for _, ev := range seq3 {
		if err := j3.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	turnHook(dir3, agents.Claude, agents.Signal{Kind: agents.TurnEnd, Message: "claude real answer"})
	gotEvs3, err := j3.Events()
	if err != nil {
		t.Fatal(err)
	}
	if got, started, earlier, ok := unansweredTurn(gotEvs3); !ok || got.Type != end || got.Text != "claude real answer" ||
		!started.Equal(gotEvs3[1].TS) || earlier != 0 {
		t.Fatalf("no-id unansweredTurn after late turn_end = (%+v, %v, %d, %v), want started=%v earlier=0", got, started, earlier, ok, gotEvs3[1].TS)
	}
	if got := agentState(gotEvs3, claudeMeta); got != agentIdle {
		t.Fatalf("no-id agentState after late turn_end = %q, want idle", got)
	}
}

func TestTurnQuietSampleCount(t *testing.T) {
	t.Setenv("PAIRMUX_TURN_QUIET", "")
	dir := t.TempDir()
	meta := core.Meta{Name: "w", PaneID: "%1", Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true}
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(meta); err != nil {
		t.Fatal(err)
	}
	_ = j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
	_ = j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Codex, Turn: "t-count"})

	cm := &countingMux{fakeBuiltin: fakeBuiltin{panes: []mux.PaneInfo{{PaneID: "%1", Window: "w", Name: "w"}}}}
	c := &Ctx{Mux: cm, JSON: true, StateDir: t.TempDir(), Stdout: &bytes.Buffer{}}
	tg := &waitTarget{
		name: "w",
		term: &state.Terminal{Name: "w", PaneID: "%1", Dir: dir, Alive: true, Meta: meta},
		j:    j,
	}
	armTurns([]*waitTarget{tg}, true, nil)
	// Deterministic RNG so jitter is repeatable in the test.
	tg.turnQuiet.rnd = rand.New(rand.NewSource(1))
	tg.pollTurn()

	now := time.Unix(1000, 0)
	var fired bool
	for i := 0; i < 400; i++ {
		env, done, _, failed := c.pollTurnQuiet(tg, now)
		if failed {
			t.Fatalf("unexpected failure at %v", now)
		}
		if done {
			if env.Status != "stable" {
				t.Fatalf("status = %q, want stable", env.Status)
			}
			fired = true
			break
		}
		now = now.Add(200 * time.Millisecond)
	}
	if !fired {
		t.Fatal("quiet watch did not fire within 80s of fake time")
	}
	// Default 30s window samples every 3s (±20% jitter): expect ~10-12 captures,
	// nowhere near the ~60 captures a 500ms cap would take.
	if cm.captures < 8 || cm.captures > 16 {
		t.Fatalf("captures over 30s window = %d, want ~10 (8..16)", cm.captures)
	}
}

func TestGatherWithQuietTurnRow(t *testing.T) {
	old := turnQuiet
	turnQuiet = 100 * time.Millisecond
	t.Cleanup(func() { turnQuiet = old })
	t.Setenv("PAIRMUX_TURN_QUIET", "")

	c, buf := gatherCtx(t, "a", "b")
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnEnd, Text: "from hook"})
	gatherEvents(t, c, "b",
		core.Event{Type: core.EvSent, Text: "tell"},
		core.Event{Type: core.EvTurnStart, Tool: agents.Claude, Turn: "tb1"},
	)
	c.Mux = &gatherScreen{fakeBuiltin: c.Mux.(*fakeBuiltin)}
	c.asking = true
	if rc := c.cmdWait([]string{"a,b", "--turn", "--all", "--timeout", "6s"}); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	checkRows(t, e, "a=turn-end b=stable")
	if e.Status != "gathered" || e.Results[0].Output != "from hook" || e.Results[1].Output != "plain screen" ||
		!strings.Contains(strings.Join(e.Results[1].Next, "|"), "reported the start of this turn but not its end") {
		t.Fatal(buf.String())
	}
}
