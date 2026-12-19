package cli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
)

func TestTurnUntilMatchingAndPassingOver(t *testing.T) {
	old := turnQuiet
	turnQuiet = 500 * time.Millisecond
	t.Cleanup(func() { turnQuiet = old })

	t.Run("matching end returns until=matched including full turn file", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Claude, core.Meta{Agent: agents.Claude, AgentHooks: hooksActive, AgentStarts: true}, []string{"idle\n"})
		tg.untilRE = regexp.MustCompile(`(?m)^STATUS: done$`)
		tg.passedIdx = -1

		// Put the match in the middle of a >24 KiB message so it would be
		// omitted from the clipped envelope Output, proving matching reads the
		// whole turn file.
		full := strings.Repeat("a", turnOutputMax) + "\nSTATUS: done\n" + strings.Repeat("b", turnOutputMax)
		rel, err := writeTurnFile(tg.j.Dir, time.Now().UTC(), full)
		if err != nil {
			t.Fatal(err)
		}
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Claude})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnEnd, Tool: agents.Claude, Text: clipBytes(full, turnPreview), File: rel})

		env, done := tg.pollTurn()
		if !done || env.Status != "turn-end" || env.Until != "matched" || env.Truncated == nil {
			t.Fatalf("got done=%v env=%+v", done, env)
		}
		// Plain-text output includes until=matched.
		var humanBuf bytes.Buffer
		output.Emit(&humanBuf, false, c.waitResult(tg, env))
		if !strings.Contains(humanBuf.String(), "until=matched") {
			t.Fatalf("human output missing until=matched:\n%s", humanBuf.String())
		}
	})

	t.Run("non-matching end is passed over and later matching end is returned", func(t *testing.T) {
		_, tg, _ := quietTestTarget(t, agents.Claude, core.Meta{Agent: agents.Claude, AgentHooks: hooksActive, AgentStarts: true}, []string{"idle\n"})
		tg.untilRE = regexp.MustCompile(`(?m)^STATUS:`)
		tg.passedIdx = -1

		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Claude})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnEnd, Tool: agents.Claude, Text: "cargo test is now running."})

		if env, done := tg.pollTurn(); done {
			t.Fatalf("interim end returned early: %+v", env)
		}
		if tg.passedCount != 1 || tg.passedEnd == nil {
			t.Fatalf("passedCount=%d passedEnd=%v, want 1 and non-nil", tg.passedCount, tg.passedEnd)
		}
		// Polling again with no new events must not double-count.
		if env, done := tg.pollTurn(); done || tg.passedCount != 1 {
			t.Fatalf("repeat poll: done=%v passedCount=%d env=%+v", done, tg.passedCount, env)
		}

		// Agent starts a second turn and finishes with a matching message.
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Claude})
		if env, done := tg.pollTurn(); done || tg.passedEnd != nil || !tg.turnOpen {
			t.Fatalf("after second start: done=%v passedEnd=%v turnOpen=%v env=%+v", done, tg.passedEnd, tg.turnOpen, env)
		}
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnEnd, Tool: agents.Claude, Text: "DONE\nSTATUS: done"})
		env, done := tg.pollTurn()
		if !done || env.Status != "turn-end" || env.Until != "matched" || !strings.Contains(env.Output, "STATUS: done") {
			t.Fatalf("second end: done=%v env=%+v", done, env)
		}
	})

	t.Run("non-matching end followed by still screen returns until=unmatched without writing journal", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Claude, core.Meta{Agent: agents.Claude, AgentHooks: hooksActive, AgentStarts: true}, []string{"prompt\n> \n"})
		tg.untilRE = regexp.MustCompile(`(?m)^STATUS:`)
		tg.passedIdx = -1

		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Claude})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnEnd, Tool: agents.Claude, Text: "finished without status line"})
		beforeEvs, _ := tg.j.Events()

		if _, done := tg.pollTurn(); done {
			t.Fatal("non-matching end returned before quiet window")
		}
		now := time.Unix(2000, 0)
		if _, done, _, failed := c.pollTurnQuiet(tg, now); done || failed {
			t.Fatalf("first sample ended wait: done=%v failed=%v", done, failed)
		}
		env, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Second))
		if !done || failed || env.Status != "turn-end" || env.Until != "unmatched" || env.Output != "finished without status line" {
			t.Fatalf("quiet unmatched: done=%v failed=%v env=%+v", done, failed, env)
		}
		if len(env.Next) < 2 ||
			!strings.Contains(env.Next[0], "the final message does not match --until and the screen has been still for") ||
			!strings.Contains(env.Next[0], "the agent looks finished without writing what you asked for") ||
			!strings.Contains(env.Next[1], `set PAIRMUX_TURN_QUIET=5m in the environment and wait again: pairmux wait w --turn --until '(?m)^STATUS:'`) {
			t.Fatalf("unexpected unmatched next: %q", env.Next)
		}
		afterEvs, _ := tg.j.Events()
		if len(afterEvs) != len(beforeEvs) {
			t.Fatalf("journal grew from %d to %d events on unmatched return", len(beforeEvs), len(afterEvs))
		}
	})
}

func TestTurnUntilImmediateNonNormalStatuses(t *testing.T) {
	re := regexp.MustCompile(`(?m)^STATUS:`)

	t.Run("turn-failed", func(t *testing.T) {
		_, tg, _ := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true}, nil)
		tg.untilRE, tg.passedIdx = re, -1
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnEnd, Tool: agents.Codex, Reason: "interrupted"})
		env, done := tg.pollTurn()
		if !done || env.Status != "turn-failed" || env.Until != "" {
			t.Fatalf("turn-failed: done=%v env=%+v", done, env)
		}
	})

	t.Run("blocked", func(t *testing.T) {
		_, tg, _ := quietTestTarget(t, agents.Claude, core.Meta{Agent: agents.Claude, AgentHooks: hooksActive, AgentStarts: true}, nil)
		tg.untilRE, tg.passedIdx = re, -1
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnBlocked, Tool: agents.Claude, Text: "Bash: rm"})
		env, done := tg.pollTurn()
		if !done || env.Status != "blocked" || env.Until != "" {
			t.Fatalf("blocked: done=%v env=%+v", done, env)
		}
	})

	t.Run("stable from turn_quiet", func(t *testing.T) {
		_, tg, _ := quietTestTarget(t, agents.Codex, core.Meta{Agent: agents.Codex, AgentHooks: hooksActive, AgentStarts: true}, nil)
		tg.untilRE, tg.passedIdx = re, -1
		_ = tg.j.AppendEvent(core.Event{Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Codex, Turn: "t1"})
		_ = tg.j.AppendEvent(core.Event{Type: core.EvTurnQuiet, Tool: agents.Codex, Turn: "t1"})
		env, done := tg.pollTurn()
		if !done || env.Status != "stable" || env.Until != "" {
			t.Fatalf("turn_quiet: done=%v env=%+v", done, env)
		}
	})

	t.Run("pending-approval in gather", func(t *testing.T) {
		c, buf := gatherCtx(t, "a", "b")
		if err := approval.Save(c.terminalDir("a"), &approval.Request{ID: "r1", Kind: "send", Command: "hi", Action: "ask"}); err != nil {
			t.Fatal(err)
		}
		if rc := c.cmdWait([]string{"a,b", "--turn", "--all", "--until", `(?m)^STATUS:`, "--timeout", "1s"}); rc != 0 {
			t.Fatal(buf.String())
		}
		e := decode(t, buf)
		if e.Status != "pending-approval" || e.Until != "" || e.Results[0].Status != "pending-approval" || e.Results[0].Until != "" {
			t.Fatalf("pending-approval: %+v", e)
		}
	})
}

func TestTurnUntilValidationAndNoSendOnBadAsk(t *testing.T) {
	t.Run("wait without --turn is E_BAD_ARGS", func(t *testing.T) {
		var buf bytes.Buffer
		c := newTestCtx(&buf, true)
		rc := c.cmdWait([]string{"w", "--until", "DONE"})
		e := decode(t, &buf)
		if rc == 0 || e.Error == nil || e.Error.Code != output.CodeBadArgs {
			t.Fatalf("rc=%d env=%+v", rc, e)
		}
	})

	t.Run("wait bad regex is E_BAD_ARGS", func(t *testing.T) {
		var buf bytes.Buffer
		c := newTestCtx(&buf, true)
		rc := c.cmdWait([]string{"w", "--turn", "--until", "("})
		e := decode(t, &buf)
		if rc == 0 || e.Error == nil || e.Error.Code != output.CodeBadArgs {
			t.Fatalf("rc=%d env=%+v", rc, e)
		}
	})

	t.Run("ask bad regex is E_BAD_ARGS and sends nothing", func(t *testing.T) {
		c, buf, panes := deliveryCtx(t)
		rc := c.cmdTell([]string{"a", "--until", "(", "hello"}, true)
		e := decode(t, buf)
		if rc == 0 || e.Error == nil || e.Error.Code != output.CodeBadArgs || len(panes.messages) != 0 {
			t.Fatalf("rc=%d env=%+v pastes=%v", rc, e, panes.messages)
		}
	})

	t.Run("tell rejects --until", func(t *testing.T) {
		c, buf, panes := deliveryCtx(t)
		rc := c.cmdTell([]string{"a", "--until", "DONE", "hello"}, false)
		if rc != 2 || len(panes.messages) != 0 {
			t.Fatalf("rc=%d out=%s pastes=%v", rc, buf.String(), panes.messages)
		}
	})
}

func TestTurnUntilTimeoutAndPlainWaitFollowup(t *testing.T) {
	old := turnQuiet
	turnQuiet = 10 * time.Second
	t.Cleanup(func() { turnQuiet = old })
	t.Setenv("PAIRMUX_TURN_QUIET", "")

	c, buf := gatherCtx(t, "a")
	c.Mux = &gatherScreen{fakeBuiltin: c.Mux.(*fakeBuiltin)}
	gatherEvents(t, c, "a",
		core.Event{Type: core.EvSent, Text: "tell"},
		core.Event{Type: core.EvTurnStart, Tool: agents.Claude},
		core.Event{Type: core.EvTurnEnd, Tool: agents.Claude, Text: "interim reply"},
	)

	if rc := c.cmdWait([]string{"a", "--turn", "--until", `(?m)^STATUS: done$`, "--timeout", "100ms"}); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	nextJoined := strings.Join(e.Next, "\n")
	if e.Status != "timeout" ||
		!strings.Contains(nextJoined, "1 turn end(s) arrived without matching --until") ||
		!strings.Contains(nextJoined, "pairmux wait a --turn") ||
		!strings.Contains(nextJoined, `--until '(?m)^STATUS: done$'`) {
		t.Fatalf("timeout reply: %+v", e)
	}

	// Plain wait --turn afterwards returns the passed-over end immediately.
	buf.Reset()
	if rc := c.cmdWait([]string{"a", "--turn", "--timeout", "100ms"}); rc != 0 {
		t.Fatal(buf.String())
	}
	e2 := decode(t, buf)
	if e2.Status != "turn-end" || e2.Output != "interim reply" || e2.Until != "" {
		t.Fatalf("plain wait followup: %+v", e2)
	}

	// Second timeout case: a non-matching end arrived, then the agent started
	// another turn before timeout. The note must say it is still working, not
	// that plain wait --turn returns at once.
	c2, buf2 := gatherCtx(t, "a")
	c2.Mux = &gatherScreen{fakeBuiltin: c2.Mux.(*fakeBuiltin)}
	gatherEvents(t, c2, "a",
		core.Event{Type: core.EvSent, Text: "tell"},
		core.Event{Type: core.EvTurnStart, Tool: agents.Claude},
		core.Event{Type: core.EvTurnEnd, Tool: agents.Claude, Text: "interim reply"},
	)
	// Start the second turn during the wait so passedCount==1 and
	// passedEnd==nil. The wait is given far longer than the append needs: a
	// loaded runner must not turn this into the first case.
	appended := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		j := &journal.Journal{Dir: c2.terminalDir("a")}
		appended <- j.AppendEvent(core.Event{Type: core.EvTurnStart, Tool: agents.Claude})
	}()
	rc := c2.cmdWait([]string{"a", "--turn", "--until", `(?m)^STATUS: done$`, "--timeout", "2s"})
	if err := <-appended; err != nil {
		t.Fatal(err)
	}
	if rc != 0 {
		t.Fatal(buf2.String())
	}
	e3 := decode(t, buf2)
	next3 := strings.Join(e3.Next, "\n")
	if e3.Status != "timeout" ||
		!strings.Contains(next3, "a: 1 turn end(s) arrived without matching --until, and the agent has started another turn since: it is still working") ||
		strings.Contains(next3, "returns the latest one at once") {
		t.Fatalf("timeout with newer turn open: %+v", e3)
	}
}

func TestTurnUntilRetryHintAndHooklessGather(t *testing.T) {
	old := turnQuiet
	turnQuiet = 100 * time.Millisecond
	t.Cleanup(func() { turnQuiet = old })
	t.Setenv("PAIRMUX_TURN_QUIET", "")

	// Pure retry hint quoting check.
	hint := waitRetryHint([]string{"a", "b"}, turnRetryFlags(true, true, `(?m)^STATUS: done`), time.Minute)
	if hint != `pairmux wait a,b --turn --until '(?m)^STATUS: done' --timeout 1m` {
		t.Fatalf("hint = %q", hint)
	}

	// Mixed gather: hooked terminal matches; hookless terminal reports --until not applied.
	c, buf := gatherCtx(t, "a", "b")
	termAt(t, c.StateDir, "b", "", "plain", false)
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnEnd, Text: "all done\nSTATUS: ok"})
	c.Mux = &gatherScreen{fakeBuiltin: c.Mux.(*fakeBuiltin)}
	c.asking = true
	if rc := c.cmdWait([]string{"a,b", "--turn", "--all", "--until", `(?m)^STATUS:`, "--timeout", "6s"}); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	checkRows(t, e, "a=turn-end b=stable")
	if e.Status != "gathered" || e.Results[0].Until != "matched" || e.Results[1].Until != "" ||
		!strings.Contains(strings.Join(e.Results[1].Next, "|"), "reports no turns, so --until was not applied") {
		t.Fatalf("mixed gather: %+v", e)
	}

	// Verify JSON omits "until" on the hookless row and includes it on the matched row.
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"until":"matched"`) {
		t.Fatalf("JSON missing until=matched: %s", raw)
	}
	// Verify human output keeps the two unmatched explanation lines and any
	// trailing context, while dropping the two routine turn-end hints.
	var hbuf bytes.Buffer
	output.Emit(&hbuf, false, output.Envelope{
		OK:     true,
		Status: "gathered",
		Results: output.Results{
			{
				Terminal:         "a",
				Status:           "turn-end",
				Until:            "unmatched",
				Output:           "some text",
				RoutineNextStart: 2,
				RoutineNextCount: 2,
				Next: []string{
					"the final message does not match --until and the screen has been still for 30s since: the agent looks finished without writing what you asked for",
					"if it left a job running that prints nothing, set PAIRMUX_TURN_QUIET=5m in the environment and wait again: pairmux wait a,b --turn --all --until '(?m)^STATUS:'",
					"this is the agent's own final message; check what it claims before relying on it",
					`pairmux ask a "..."   # its next task, or drop a from the wait`,
					"1 earlier turn(s) ended since your last message",
				},
			},
		},
	})
	hs := hbuf.String()
	if !strings.Contains(hs, "until=unmatched") ||
		!strings.Contains(hs, "the final message does not match --until") ||
		!strings.Contains(hs, "wait again: pairmux wait a,b --turn --all --until") ||
		!strings.Contains(hs, "1 earlier turn(s) ended") ||
		strings.Contains(hs, "this is the agent's own final message") {
		t.Fatalf("human gather unmatched hints wrong:\n%s", hs)
	}
}

func TestTurnUntilProcessCheck(t *testing.T) {
	oldQuiet := turnQuiet
	turnQuiet = 500 * time.Millisecond
	t.Cleanup(func() { turnQuiet = oldQuiet })
	oldDesc := descendantsSince
	t.Cleanup(func() { descendantsSince = oldDesc })

	t.Run("live descendant holds unmatched until gone, then returns 1-line lead", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Agy, core.Meta{Agent: agents.Agy, AgentHooks: hooksActive, AgentStarts: true}, []string{"static screen\n"})
		tg.term.Pid = 88711
		tg.untilRE = regexp.MustCompile(`(?m)^STATUS: done$`)
		tg.passedIdx = -1

		sentTS := time.Date(2026, 12, 18, 20, 0, 46, 0, time.UTC)
		_ = tg.j.AppendEvent(core.Event{TS: sentTS, Type: core.EvSent, Text: "tell"})
		_ = tg.j.AppendEvent(core.Event{TS: sentTS.Add(time.Second), Type: core.EvTurnStart, Tool: agents.Agy})
		_ = tg.j.AppendEvent(core.Event{TS: sentTS.Add(24 * time.Second), Type: core.EvTurnEnd, Tool: agents.Agy, Text: "Waiting for the command to finish."})
		tg.pollTurn()

		var gotRoot int
		var gotSince time.Time
		live := []detect.Proc{{Pid: 94424, Name: "sleep", Started: sentTS.Add(5 * time.Second)}}
		descendantsSince = func(root int, since time.Time) ([]detect.Proc, bool) {
			gotRoot, gotSince = root, since
			return live, true
		}

		now := time.Unix(3000, 0)
		c.pollTurnQuiet(tg, now)
		// Quiet window reached, but live descendant holds unmatched and resets clock.
		if env, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Second)); done || failed {
			t.Fatalf("held by process: done=%v failed=%v env=%+v", done, failed, env)
		}
		if gotRoot != 88711 || !gotSince.Equal(sentTS.Add(-time.Second)) {
			t.Fatalf("probe called with root=%d since=%v, want 88711 and %v", gotRoot, gotSince, sentTS.Add(-time.Second))
		}
		// Timeout note while held names the pid and name.
		note := passedOverNote(tg.name, tg.passedCount, tg.passedEnd != nil, tg.passedProcs)
		if !strings.Contains(note, "a process the agent started is still running (pid 94424 sleep)") ||
			!strings.Contains(note, "returns the latest turn end at once") {
			t.Fatalf("timeout note while held = %q", note)
		}

		// Once the child exits, the next quiet window returns unmatched with the
		// single-line verified lead and no PAIRMUX_TURN_QUIET hint.
		live = nil
		now2 := now.Add(2 * time.Second)
		c.pollTurnQuiet(tg, now2)
		env, done, _, failed := c.pollTurnQuiet(tg, now2.Add(time.Second))
		if !done || failed || env.Status != "turn-end" || env.Until != "unmatched" {
			t.Fatalf("after child exit: done=%v failed=%v env=%+v", done, failed, env)
		}
		joined := strings.Join(env.Next, "\n")
		if !strings.Contains(env.Next[0], "nothing the agent started since your message is still running") ||
			strings.Contains(joined, "PAIRMUX_TURN_QUIET") {
			t.Fatalf("unexpected next after verified quiet: %q", env.Next)
		}
		// Plain-text gather output keeps the 1 lead line and drops the routine pair.
		var hbuf bytes.Buffer
		env.Terminal = tg.name
		output.Emit(&hbuf, false, output.Envelope{OK: true, Status: "gathered", Results: output.Results{env}})
		hs := hbuf.String()
		if !strings.Contains(hs, "nothing the agent started since your message is still running") ||
			strings.Contains(hs, "this is the agent's own final message") {
			t.Fatalf("human gather 1-lead unmatched wrong:\n%s", hs)
		}
	})

	t.Run("probe not ok falls back to two-line lead and drops routine pair in human gather", func(t *testing.T) {
		c, tg, _ := quietTestTarget(t, agents.Agy, core.Meta{Agent: agents.Agy, AgentHooks: hooksActive, AgentStarts: true}, []string{"static\n"})
		tg.term.Pid = 88711
		tg.untilRE = regexp.MustCompile(`(?m)^STATUS:`)
		tg.passedIdx = -1

		startTS := time.Date(2026, 12, 18, 20, 0, 50, 0, time.UTC)
		// No sent event: since must fall back to passedStarted minus 1s.
		_ = tg.j.AppendEvent(core.Event{TS: startTS, Type: core.EvTurnStart, Tool: agents.Agy})
		_ = tg.j.AppendEvent(core.Event{TS: startTS.Add(10 * time.Second), Type: core.EvTurnEnd, Tool: agents.Agy, Text: "interim"})
		tg.pollTurn()

		var gotSince time.Time
		descendantsSince = func(root int, since time.Time) ([]detect.Proc, bool) {
			gotSince = since
			return nil, false
		}

		now := time.Unix(4000, 0)
		c.pollTurnQuiet(tg, now)
		env, done, _, failed := c.pollTurnQuiet(tg, now.Add(time.Second))
		if !done || failed || env.Status != "turn-end" || env.Until != "unmatched" {
			t.Fatalf("probe !ok: done=%v failed=%v env=%+v", done, failed, env)
		}
		if !gotSince.Equal(startTS.Add(-time.Second)) {
			t.Fatalf("fallback since = %v, want %v", gotSince, startTS.Add(-time.Second))
		}
		if len(env.Next) < 4 ||
			!strings.Contains(env.Next[0], "the final message does not match --until and the screen has been still for") ||
			!strings.Contains(env.Next[1], "set PAIRMUX_TURN_QUIET=5m in the environment and wait again:") {
			t.Fatalf("unexpected 2-line next: %q", env.Next)
		}
		var hbuf bytes.Buffer
		env.Terminal = tg.name
		output.Emit(&hbuf, false, output.Envelope{OK: true, Status: "gathered", Results: output.Results{env}})
		hs := hbuf.String()
		if !strings.Contains(hs, "set PAIRMUX_TURN_QUIET=5m") ||
			strings.Contains(hs, "this is the agent's own final message") {
			t.Fatalf("human gather 2-lead unmatched wrong:\n%s", hs)
		}
	})

	t.Run("formatProcs caps at two and omits missing names", func(t *testing.T) {
		if got := formatProcs([]detect.Proc{{Pid: 42}}); got != "pid 42" {
			t.Fatalf("nameless = %q", got)
		}
		got := formatProcs([]detect.Proc{{Pid: 1, Name: "sh"}, {Pid: 2}, {Pid: 3, Name: "sleep"}, {Pid: 4, Name: "cat"}})
		if got != "pid 1 sh, pid 2 and 2 more" {
			t.Fatalf("capped = %q", got)
		}
	})
}
