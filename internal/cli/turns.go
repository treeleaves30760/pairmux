package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// Turns: what a coding agent's own CLI says about its work, and what the
// rest of pairmux makes of it.
//
// A terminal holding an agent's terminal UI never finishes a command, so
// nothing in its output says the agent is done: the screen holding still is
// a guess, and a slow tool call, a long think or a permission prompt all
// look the same. The agent's CLI knows. When `new` starts one it recognises,
// it hands that run a hook configuration (package agents), and the hooks run
// `pairmux hook`, which writes what they say into the terminal's own event
// log: the agent took a prompt (turn_start), finished answering it
// (turn_end, with its final message), or stopped for a permission
// (turn_blocked). `wait --turn` and `ask` block on those events, and ls shows
// the state they add up to.

// Agent hook states, as Meta.AgentHooks and the agent field report them.
const (
	hooksActive = "active"
	hooksNone   = "none"
)

// Agent states (output.AgentInfo.State).
const (
	agentWorking = "working"
	agentIdle    = "idle"
	agentBlocked = "blocked"
)

// AgentHooksEnv turns the hooks off for every new of a process tree when set
// to 0 (new --no-agent-hooks does it for one).
const AgentHooksEnv = "PAIRMUX_AGENT_HOOKS"

const (
	// turnsDir holds the final message of each turn, one file a turn, in the
	// terminal's directory.
	turnsDir = "turns"
	// turnPreview bounds the part of a final message kept in the event
	// itself; the whole of it is in the turn's file.
	turnPreview = 400
	// blockedTextMax bounds a blocked turn's wording.
	blockedTextMax = 600
	// turnOutputMax bounds the final message an envelope carries. A longer
	// one is cut in the middle and the envelope names the file.
	turnOutputMax = 24 << 10
	// turnFilesKept is how many turns' final messages a terminal keeps; an
	// older turn's event still has the start of its message.
	turnFilesKept = 200
)

// clipBytes cuts s to at most max bytes on a rune boundary.
func clipBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// recordTurn writes one hook signal to the event log of the terminal whose
// state directory is dir. It is what `pairmux hook` does, and all it does.
func recordTurn(dir, tool string, sig agents.Signal) error {
	// A hook outlives nothing: when its terminal's state is gone (pruned,
	// or the name reused), there is no log to write to and none is made.
	// The same read says whether the terminal keeps what its program says:
	// one that cannot be read is not written for.
	j := &journal.Journal{Dir: dir}
	meta, err := j.ReadMeta()
	if err != nil {
		return err
	}
	// A terminal created with --no-log keeps none of what its program says,
	// and what an agent says in its final message or its permission request
	// is exactly that: only the fact of the turn is recorded.
	if meta.NoLog {
		sig.Message = ""
	}
	ev := core.Event{TS: time.Now().UTC(), Tool: tool, Turn: sig.Turn, Reason: sig.Reason, Offset: j.Size()}
	switch sig.Kind {
	case agents.TurnStart:
		ev.Type = core.EvTurnStart
	case agents.TurnBlocked:
		ev.Type = core.EvTurnBlocked
		ev.Text = clipBytes(strings.TrimSpace(sig.Message), blockedTextMax)
	case agents.TurnEnd:
		ev.Type = core.EvTurnEnd
		if msg := strings.TrimSpace(sig.Message); msg != "" {
			ev.Text = clipBytes(msg, turnPreview)
			if file, err := writeTurnFile(dir, ev.TS, msg); err == nil {
				ev.File = file
			}
		}
	default:
		return nil
	}
	return j.AppendEvent(ev)
}

// writeTurnFile stores a turn's final message and returns the file's path
// relative to the terminal's directory.
func writeTurnFile(dir string, ts time.Time, msg string) (string, error) {
	if err := os.MkdirAll(filepath.Join(dir, turnsDir), 0o700); err != nil {
		return "", err
	}
	base := ts.Format("20060102T150405.000000000Z")
	var f *os.File
	var rel string
	// Two turns can end inside one tick of a coarse clock: the second takes
	// the next free name.
	for n := 0; ; n++ {
		name := base
		if n > 0 {
			name += "-" + strconv.Itoa(n)
		}
		rel = filepath.Join(turnsDir, name+".md")
		var err error
		if f, err = os.OpenFile(filepath.Join(dir, rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) || n >= 9 {
			return "", err
		}
	}
	defer f.Close()
	if _, err := f.WriteString(msg + "\n"); err != nil {
		return "", err
	}
	pruneTurnFiles(filepath.Join(dir, turnsDir), turnFilesKept)
	return rel, nil
}

// pruneTurnFiles removes the oldest turn files past keep. Their names sort
// by time.
func pruneTurnFiles(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= keep {
		return
	}
	for _, e := range entries[:len(entries)-keep] {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// turnMessage returns a turn end's final message — the whole of it when its
// file is still there, else the part the event kept — and the file's path.
func turnMessage(dir string, ev core.Event) (msg, path string) {
	if ev.File != "" && !filepath.IsAbs(ev.File) && !strings.Contains(ev.File, "..") {
		path = filepath.Join(dir, ev.File)
		if b, err := os.ReadFile(path); err == nil {
			return strings.TrimRight(string(b), "\n"), path
		}
	}
	return ev.Text, ""
}

// isTurnEvent reports the turn-lifecycle events recorded in index.jsonl.
func isTurnEvent(t core.EventType) bool {
	return t == core.EvTurnStart || t == core.EvTurnEnd || t == core.EvTurnBlocked || t == core.EvTurnQuiet
}

// openTurn reports an agent turn that started (a turn_start, or a submitted
// tell) and has not ended, gone quiet, or stopped at a permission prompt.
// started reports whether the CLI itself reported the start (turn_start)
// rather than pairmux inferring it from a submitted tell.
func openTurn(evs []core.Event) (turn, tool string, started, ok bool) {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Type {
		case core.EvTurnEnd, core.EvTurnQuiet, core.EvTurnBlocked:
			return "", "", false, false
		case core.EvTurnStart:
			return evs[i].Turn, evs[i].Tool, true, true
		case core.EvSent:
			if submittedTell(evs[i].Text) {
				return "", "", false, true
			}
			return "", "", false, false
		}
	}
	return "", "", false, false
}

// unansweredTurn finds the turn end the terminal's driver has not acted on:
// the latest one recorded after its last send, unless the agent's CLI has
// since reported going on. It stays unanswered — every wait --turn returns
// it again — until the driver sends something else or the agent starts
// another turn, as a note stays unseen. started is when that turn began,
// when the CLI said.
//
// The latest, not the first: an agent ends more than one turn for one
// message when it goes on by itself (a background job reporting in, a
// steering message taken as a turn of its own), and the turn before a
// steering message can end just after it was sent. earlier counts the turns
// that ended before this one since the same send.
func unansweredTurn(evs []core.Event) (end core.Event, started time.Time, earlier int, ok bool) {
	_, end, started, earlier, ok = unansweredTurnAt(evs)
	return end, started, earlier, ok
}

// unansweredTurnAt is unansweredTurn returning the event's index in evs so
// --until can remember passed-over turn ends without counting one twice.
func unansweredTurnAt(evs []core.Event) (at int, end core.Event, started time.Time, earlier int, ok bool) {
	first := lastActionIndex(evs) + 1
	at = -1
	for i := len(evs) - 1; i >= first && at < 0; i-- {
		switch evs[i].Type {
		case core.EvTurnStart, core.EvTurnBlocked:
			return -1, core.Event{}, time.Time{}, 0, false // a newer turn is under way
		case core.EvTurnEnd, core.EvTurnQuiet:
			at = i
		}
	}
	if at < 0 {
		return -1, core.Event{}, time.Time{}, 0, false
	}
	seenOtherQuiet := false
	for i := at - 1; i >= first; i-- {
		switch evs[i].Type {
		case core.EvTurnStart:
			if earlier == 0 && !seenOtherQuiet {
				started = evs[i].TS
			}
		case core.EvTurnEnd:
			earlier++
		case core.EvTurnQuiet:
			if evs[i].Turn != evs[at].Turn {
				seenOtherQuiet = true
			}
		}
	}
	return at, evs[at], started, earlier, true
}

// blockedNow reports the blocked turn the agent is still stopped at: a
// turn_blocked that is the last thing its CLI said, with nothing sent since.
// Approval brings a resumed turn_start, refusal in Codex an interrupted
// turn_end. Claude Code can go silent on refusal in the pane, leaving the
// block in place until the next message is sent.
func blockedNow(evs []core.Event) (core.Event, bool) {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Type {
		case core.EvSent, core.EvApproval, core.EvTurnStart, core.EvTurnEnd, core.EvTurnQuiet:
			return core.Event{}, false
		case core.EvTurnBlocked:
			return evs[i], true
		}
	}
	return core.Event{}, false
}

// agentState is what the turn events add up to: working after a turn began,
// idle after one ended, blocked while the agent waits for a decision, and ""
// before the CLI has said anything or a notify-only agent was told to work.
func agentState(evs []core.Event, meta core.Meta) string {
	if _, ok := blockedNow(evs); ok {
		return agentBlocked
	}
	endOnly := meta.Agent != "" && !reportsTurnStart(meta)
	sent := false
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Type {
		case core.EvSent:
			// Even before the first turn ends, a submitted tell is evidence
			// of work on a run that never reports starts.
			if endOnly && submittedTell(evs[i].Text) {
				return agentWorking
			}
			sent = true
		case core.EvTurnStart, core.EvTurnBlocked:
			return agentWorking
		case core.EvTurnEnd, core.EvTurnQuiet:
			if sent && endOnly {
				return agentWorking
			}
			return agentIdle
		}
	}
	return ""
}

// agentInfo describes the agent on a terminal for ls, new and peek, or nil
// for a terminal that holds none.
func agentInfo(meta core.Meta, alive bool, j *journal.Journal) *output.AgentInfo {
	if meta.Agent == "" {
		return nil
	}
	info := &output.AgentInfo{Tool: meta.Agent, Hooks: meta.AgentHooks}
	if info.Hooks == "" {
		info.Hooks = hooksNone
	}
	if alive && info.Hooks == hooksActive {
		if evs, err := j.Events(); err == nil {
			info.State = agentState(evs, meta)
		}
	}
	return info
}

// turnEndEnvelope renders a turn end as wait --turn and ask return it.
func turnEndEnvelope(t *waitTarget, end core.Event, started time.Time, earlier int) output.Envelope {
	msg, path := turnMessage(t.j.Dir, end)
	e := output.Envelope{Status: "turn-end"}
	if !started.IsZero() && end.TS.After(started) {
		ms := end.TS.Sub(started).Milliseconds()
		e.DurationMS = &ms
	}
	if len(msg) > turnOutputMax && path != "" {
		head, tail := clipBytes(msg, turnOutputMax*2/3), msg[len(msg)-turnOutputMax/3:]
		for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
			tail = tail[1:]
		}
		omitted := int64(len(msg) - len(head) - len(tail))
		e.Output = head + "\n… " + fmt.Sprint(omitted) + " bytes omitted …\n" + tail
		e.Truncated = &output.TruncInfo{OmittedBytes: omitted, GetFull: "read the file " + path}
	} else {
		e.Output = msg
	}
	switch {
	case end.Reason != "":
		e.Status = "turn-failed"
		e.Next = []string{
			"the agent's turn ended without completing (" + end.Reason + "): look before sending more",
			fmt.Sprintf("pairmux peek %s --screen", t.name),
		}
	case msg == "":
		e.Next = []string{
			"the turn ended and its CLI gave no final message: read the screen",
			fmt.Sprintf("pairmux peek %s --screen", t.name),
		}
	default:
		e.Next = []string{
			"this is the agent's own final message; check what it claims before relying on it",
			fmt.Sprintf(`pairmux ask %s "..."   # its next task, or drop %s from the wait`, t.name, t.name),
		}
		e.RoutineNextStart = 0
		e.RoutineNextCount = 2
	}
	if earlier > 0 {
		e.Next = append(e.Next, fmt.Sprintf("%d earlier turn(s) ended since your last message; this is the latest. Each final message is a file in %s",
			earlier, filepath.Join(t.j.Dir, turnsDir)))
	}
	return e
}

// turnQuietEnvelope renders a hooked agent whose open turn went still on
// screen without its CLI reporting a turn end.
func turnQuietEnvelope(t *waitTarget, ev core.Event, started bool) output.Envelope {
	tool := ev.Tool
	if tool == "" {
		tool = t.term.Meta.Agent
	}
	if tool == "" {
		tool = "the agent"
	}
	dur := timeoutArg(turnQuietWindow())
	lead := fmt.Sprintf("%s: %s did not report the end of this turn, and the screen has been still for %s. This is the screen, not the agent's final message.", t.name, tool, dur)
	if started {
		lead = fmt.Sprintf("%s: %s reported the start of this turn but not its end, and the screen has been still for %s. This is the screen, not the agent's final message.", t.name, tool, dur)
	}
	return output.Envelope{
		Status: "stable",
		Next: []string{
			lead,
			fmt.Sprintf("pairmux peek %s --screen", t.name),
			fmt.Sprintf(`pairmux ask %s "..."   # send the next message normally; add --steer only if the screen shows it is still working`, t.name),
		},
	}
}

// A missing prompt can mean the tool was approved and is still running.
// Only Claude Code needs a way past a refusal it never reports.
func blockedHint(name, tool string) string {
	if tool == agents.Claude {
		return fmt.Sprintf("pairmux peek %s --screen   # if the prompt was refused and the input box is ready, resend with --steer", name)
	}
	return fmt.Sprintf("pairmux peek %s --screen   # if the prompt has gone, resume with pairmux wait %s --turn", name, name)
}

// blockedEnvelope renders an agent stopped at a permission prompt.
func blockedEnvelope(t *waitTarget, ev core.Event) output.Envelope {
	return output.Envelope{Status: "blocked", Output: ev.Text, Next: []string{
		"the agent is waiting for a decision only its terminal can take: look at what it asks",
		blockedHint(t.name, ev.Tool),
		fmt.Sprintf("pairmux send %s --key Enter   # the highlighted choice, when that choice is yours to make", t.name),
		fmt.Sprintf("pairmux wait %s --human --notify   # when it is the human's", t.name),
	}}
}

// agentHints rewrites the generic "type into it" next step for a terminal
// that runs a coding agent: text sent with --enter is not reliably submitted
// by an agent's input box, and ask is how its answer comes back.
func agentHints(next []string, j *journal.Journal, name string) []string {
	generic := fmt.Sprintf("pairmux send %s --text ... --enter", name)
	for i, n := range next {
		if n != generic {
			continue
		}
		if meta, err := j.ReadMeta(); err != nil || meta.Agent == "" {
			return next
		}
		out := append([]string(nil), next...)
		out[i] = fmt.Sprintf(`pairmux ask %s "..."   # message the agent and get its final message`, name)
		return out
	}
	return next
}
