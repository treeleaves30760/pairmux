package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/shape"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// tell and ask: a message for the agent in a terminal, delivered so that it
// arrives.
//
// `send --text S --enter` types S key by key and presses Enter at once. An
// agent's terminal UI reads a burst of keys as a paste and takes the Enter
// that follows as part of it: measured on 2026-12-16, Codex kept every such
// message in its input box unsent, and Claude Code did the same with long
// ones. tell instead hands the text over as one paste the program itself
// asked to have marked, waits until the input box shows it, and only then
// presses Enter — so a message is not typed into a dialog that happens to
// have the keyboard, and Enter is never pressed on something else.
//
// ask is tell followed by wait --turn: one call that returns the agent's own
// final message.

const (
	tellUsage = `pairmux tell <name>[,<name>...] (<text...> | --file F) [--steer] [--no-brief]`
	askUsage  = `pairmux ask <name>[,<name>...] (<text...> | --file F) [--steer] [--no-brief] [--until RE] [--timeout 300s]`
)

const (
	// pasteShowTimeout is how long tell waits for a paste to appear in the
	// program's input box before it gives up on pressing Enter.
	pasteShowTimeout = 6 * time.Second
	pastePoll        = 60 * time.Millisecond
	// pasteSettle is the pause between the paste being visible and Enter.
	pasteSettle = 150 * time.Millisecond
	// wordsSettle is that pause after words that were typed at once. Codex
	// takes them for a paste, and an Enter that comes soon after as a new line.
	wordsSettle = 600 * time.Millisecond
	// turnStartTimeout is how long tell waits for the agent's CLI to say
	// that it took the message.
	turnStartTimeout = 4 * time.Second
	// busyQuiet: an agent that is working keeps its screen moving. One whose
	// CLI last said "turn started" but whose terminal has printed nothing
	// for this long is not in the middle of anything tell would interrupt
	// (some CLIs say nothing when a turn is interrupted).
	busyQuiet = 5 * time.Second
	// ownWords follow a message that the input box has folded up as a paste.
	// Some agents tell their model that such a block is material the user
	// handed over and asks for nothing by itself (Qwen Code 0.36), or that it
	// may not be the user's words (Claude Code): what is typed beside it is.
	// It is the driver's message, and this says so.
	ownWords = " (The pasted text is my message to you. Please do what it says.)"
	// maxTellBytes bounds one message.
	maxTellBytes = 1 << 20
)

// tellBrief is prepended to the first message a terminal's agent is sent
// with tell or ask: who is talking to it, and what its final message is for.
func tellBrief(name string) string {
	return fmt.Sprintf("[pairmux] You are in pairmux terminal %q. This message comes from whoever drives it, "+
		"usually another coding agent, and the final message of each of your turns is returned to them as your answer. "+
		"Begin that message with DONE, BLOCKED or QUESTION, then say what you changed and how you checked it. "+
		"Do not pause for confirmation along the way: if you cannot go on, end the turn with QUESTION.\n\n", name)
}

// tellStdin is where --file - reads from; a variable for tests.
var tellStdin io.Reader = os.Stdin

// readMessage is what --file names: a file, or stdin for -. It stops just past
// maxTellBytes, which the caller refuses.
func readMessage(file string) (string, error) {
	in := tellStdin
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	b, err := io.ReadAll(io.LimitReader(in, maxTellBytes+1))
	return string(b), err
}

func (c *Ctx) cmdTell(args []string, ask bool) int {
	usageLine, verb := tellUsage, "tell"
	if ask {
		usageLine, verb = askUsage, "ask"
	}
	var file, timeoutS, untilS string
	var steer, noBrief bool
	beforeDash := -1
	seen := map[string]bool{}
	spec := flagSpec{
		bools:      map[string]*bool{"steer": &steer, "no-brief": &noBrief},
		vals:       map[string]*string{"file": &file},
		seen:       seen,
		beforeDash: &beforeDash,
	}
	if ask {
		spec.vals["timeout"] = &timeoutS
		spec.vals["until"] = &untilS
	}
	pos, err := parseFlags(args, spec)
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	if len(pos) == 0 {
		return c.usage(usageLine, fmt.Sprintf(`pairmux %s worker "run the tests and fix what fails"`, verb))
	}
	timeout := 300 * time.Second
	if seen["timeout"] {
		if timeout, err = time.ParseDuration(timeoutS); err != nil {
			return c.usage(usageLine, "bad --timeout: "+err.Error())
		}
	}
	var untilRE *regexp.Regexp
	if ask && seen["until"] {
		if untilRE, err = regexp.Compile(untilS); err != nil {
			return c.fail(output.CodeBadArgs, "bad --until: "+err.Error(),
				`RE2 syntax, e.g. pairmux ask worker --until '(?m)^STATUS:' "..."`)
		}
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	// Without an explicit boundary, trailing words are the message, even
	// if they happen to be terminal names. A file supplies the entire text.
	n := 1
	if beforeDash > 0 {
		n = beforeDash
	} else if strings.HasSuffix(strings.TrimSpace(pos[0]), ",") {
		return c.usage(usageLine, "give the names as one comma list without spaces, e.g. a,b")
	}
	names, err := waitNames(pos[:n])
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	refs := strings.Join(names, ",")
	if rc, rejected := c.resolveTargets(names); rejected {
		return rc
	}
	text := strings.Join(pos[n:], " ")
	if seen["file"] {
		if n != len(pos) {
			return c.fail(output.CodeBadArgs, "give the message as arguments or with --file, not both",
				fmt.Sprintf("pairmux %s %s --file brief.md", verb, refs))
		}
		if text, err = readMessage(file); err != nil {
			return c.fail(output.CodeBadArgs, "read the message: "+err.Error(), fmt.Sprintf("pairmux %s %s --file brief.md", verb, refs))
		}
	}
	text = strings.TrimSpace(mux.PasteText(text))
	if text == "" {
		return c.fail(output.CodeBadArgs, "the message is empty", fmt.Sprintf(`pairmux %s %s "..."`, verb, refs))
	}
	if len(text) > maxTellBytes {
		return c.fail(output.CodeBadArgs, fmt.Sprintf("the message is over %d bytes", maxTellBytes),
			"put the detail in a file the agent can read, and send its path")
	}

	rows := make([]output.Envelope, len(names))
	deliver := func(i int) {
		one := *c
		one.result = &rows[i]
		one.tellOne(names[i], text, steer, noBrief)
	}
	if len(names) == 1 {
		deliver(0)
		r := rows[0]
		if submitted(r) {
			if ask {
				c.asking = true
				waitArgs := []string{names[0], "--turn"}
				if seen["until"] {
					waitArgs = append(waitArgs, "--until", untilS)
				}
				if seen["timeout"] {
					waitArgs = append(waitArgs, "--timeout", timeoutS)
				}
				return c.cmdWait(waitArgs)
			}
			r.Next = append(r.Next, fmt.Sprintf("pairmux wait %s --turn   # the agent's answer", names[0]))
		}
		return c.emit(r)
	}

	// A slow input box or a missing turn-start acknowledgement must not
	// delay every other submission. Bound the number of simultaneous pastes
	// (and, on tmux, child processes). No send lock spans the gather.
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range names {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			deliver(i)
			row := &rows[i]
			row.Terminal = names[i] // errors too
			// E_BUSY refuses this delivery. The request in the row is the
			// earlier one, which the caller still needs to hand off.
			if row.Error != nil && row.Error.Code == output.CodeBusy && row.Approval != nil {
				row.Status = "pending-approval"
			}
		}()
	}
	wg.Wait()
	if ask {
		for _, r := range rows {
			if submitted(r) {
				c.asking = true
				return c.gatherUntil(names, rows, true, timeout, untilRE, untilS)
			}
		}
	}
	return c.emitMany(rows, emitManyOpts{timeout: timeout})
}

// tellOne checks, pastes and submits exactly one message. Its reply, even
// when held or refused, is the delivery result for this terminal.
func (c *Ctx) tellOne(name, text string, steer, noBrief bool) int {
	term, err := state.ResolveAt(c.Mux, c.StateDir, name)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return c.noTerminal(name)
		}
		return c.muxErr(err)
	}
	if !term.Alive {
		return c.fail(output.CodeDead, fmt.Sprintf("terminal %q is dead", name), "pairmux new")
	}
	j, err := journal.Open(term.Dir)
	if err != nil {
		return c.fail(output.CodeInternal, err.Error(), "")
	}
	evs, _ := j.Events()
	hooks := term.Meta.AgentHooks == hooksActive

	// An agent in the middle of a turn takes a new message into that turn,
	// or queues it, depending on its CLI; either way the reply to it is no
	// longer a turn of its own. Say so instead of doing it silently.
	if hooks && !steer {
		if rc, busy := c.tellBusy(name, term.Meta, evs, j); busy {
			return rc
		}
	}
	if rc, stop := c.gate(name, term, heldInput{
		kind:  approval.KindSend,
		text:  text,
		enter: true,
		tell:  &approval.TellOptions{Steer: steer, NoBrief: noBrief, Name: c.callerName(name)},
	}); stop {
		return rc
	}

	releaseSend, err := j.AcquireSendLock()
	if err != nil {
		return c.fail(output.CodeBusy, "another send is in flight: "+err.Error(),
			fmt.Sprintf("retry, or pairmux peek %s --screen to see what landed", name))
	}
	released := false
	release := func() {
		if !released {
			released = true
			releaseSend()
		}
	}
	defer release()

	// The checks above ran before this caller had the terminal to itself.
	// What another caller sent meanwhile, and what the agent's CLI reported,
	// is in the log now: a second message is not typed into the first one's
	// turn, and the brief is not given twice.
	if now, err := j.Events(); err == nil && len(now) != len(evs) {
		evs = now
		if hooks && !steer {
			if rc, busy := c.tellBusy(name, term.Meta, evs, j); busy {
				return rc
			}
		}
	}

	briefed := false
	if !noBrief && !toldBefore(evs) {
		text, briefed = tellBrief(c.callerName(name))+text, true
	}

	before, _ := c.Mux.CapturePane(term.PaneID, 0)
	bracketed, err := mux.SendPaste(c.Mux, term.PaneID, text)
	if err != nil {
		return c.muxErr(err)
	}
	parts := "tell"
	if briefed {
		parts = "tell+brief"
	}
	shown, folded := true, false
	if bracketed {
		shown, folded = c.pasteVisible(term.PaneID, before, text)
	}
	if !shown {
		// Nothing was submitted. The paste is recorded all the same: the
		// driver acted, and what it typed is on that screen somewhere.
		env := output.Envelope{Status: "pasted", Terminal: name, Mode: string(term.Mode),
			Agent: agentInfo(term.Meta, true, j), Next: []string{
				"the message was pasted but did not show up in an input box, so Enter was NOT pressed: a dialog, a menu or a still-starting program may have the keyboard",
				fmt.Sprintf("pairmux peek %s --screen", name),
				fmt.Sprintf("pairmux send %s --enter   # only if the screen shows the message waiting to be sent", name),
			}}
		if err := j.AppendEvent(core.Event{Type: core.EvSent, Offset: j.Size(), Text: parts + "+unsubmitted"}); err != nil {
			env.Next = append(env.Next, journalWarning(name, "unsubmitted paste", err))
		}
		return c.emit(env)
	}
	// Recorded before Enter, so whatever the agent's CLI reports about the
	// turn this starts is recorded after it.
	sentAt := len(evs)
	if now, err := j.Events(); err == nil {
		sentAt = len(now)
	}
	if err := j.AppendEvent(core.Event{Type: core.EvSent, Offset: j.Size(), Text: parts}); err != nil {
		return c.fail(output.CodeInternal, "message pasted but could not record it, Enter was NOT pressed: "+err.Error(),
			fmt.Sprintf("pairmux peek %s --screen   # inspect the input before doing anything else, do not paste again", name))
	}
	if err := c.submit(term.PaneID, bracketed, folded); err != nil {
		return c.muxErr(err)
	}
	release()

	status := "sent"
	var next []string
	switch {
	case hooks && reportsTurnStart(term.Meta) && !steer:
		if waitTurnStart(j, sentAt, turnStartTimeout) {
			status = "delivered"
		} else {
			next = append(next, fmt.Sprintf("%s has not said it took the message yet: pairmux peek %s --screen", term.Meta.Agent, name))
		}
	case !bracketed:
		next = append(next, "typed as keystrokes (the program did not ask for pastes to be marked): check that it was taken as one message")
	}
	return c.emit(output.Envelope{Status: status, Terminal: name, Mode: string(term.Mode),
		Agent: agentInfo(term.Meta, true, j), Next: next})
}

// tellBusy refuses a message to an agent that would not take it as a turn
// of its own: one stopped at a prompt, or in the middle of a turn.
func (c *Ctx) tellBusy(name string, meta core.Meta, evs []core.Event, j *journal.Journal) (int, bool) {
	ev, blocked := blockedNow(evs)
	if !blocked && !turnInProgress(evs, j, meta) {
		return 0, false
	}
	// A held request still needs a decision even if the agent is also
	// busy. Point to that request before suggesting --steer or a turn wait.
	if rc, pending := c.checkPendingApproval(name, j.Dir); pending {
		return rc, true
	}
	if blocked {
		return c.fail(output.CodeBusy,
			fmt.Sprintf("%s is stopped at a prompt of its own (%s): a message would be typed into it", name, firstLine(ev.Text)),
			blockedHint(name, ev.Tool)), true
	}
	return c.fail(output.CodeBusy,
		fmt.Sprintf("%s is in the middle of a turn", name),
		fmt.Sprintf("pairmux wait %s --turn   # then send; or add --steer to put this into the turn it is working on", name)), true
}

// toldBefore reports whether the terminal's agent has already been sent a
// message with tell or ask, and so has had the brief.
func toldBefore(evs []core.Event) bool {
	for _, ev := range evs {
		if ev.Type == core.EvSent && strings.HasPrefix(ev.Text, "tell") {
			return true
		}
	}
	return false
}

// Before agent_starts was recorded, Claude Code and agy already reported
// starts. Codex terminals from then have only notify.
func reportsTurnStart(meta core.Meta) bool {
	if meta.AgentHooks == hooksNone {
		return false
	}
	return meta.AgentStarts || meta.Agent == agents.Claude || meta.Agent == agents.Agy
}

func submittedTell(text string) bool {
	return strings.HasPrefix(text, "tell") && !strings.HasSuffix(text, "+unsubmitted")
}

// turnInProgress reports an agent its CLI says is working: the last thing
// it reported is a turn starting, nothing has been sent to it since (a
// driver may have interrupted it with a key), and its terminal is still
// printing.
//
// With notify alone, a submitted tell stands in for a start until the turn
// ends or the terminal goes quiet.
func turnInProgress(evs []core.Event, j *journal.Journal, meta core.Meta) bool {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Type {
		case core.EvTurnEnd, core.EvTurnQuiet, core.EvTurnBlocked:
			return false
		case core.EvSent:
			return submittedTell(evs[i].Text) && meta.Agent != "" && !reportsTurnStart(meta) && stillPrinting(j)
		case core.EvTurnStart:
			return stillPrinting(j)
		}
	}
	return false
}

// stillPrinting reports a terminal whose program wrote something within
// busyQuiet: an agent at work keeps a spinner or a clock moving. One with no
// output history is taken at its CLI's word.
func stillPrinting(j *journal.Journal) bool {
	mt, ok := j.LastModified()
	return !ok || time.Since(mt) < busyQuiet
}

// waitTurnStart waits for the agent's CLI to report a turn starting after
// the first from events.
func waitTurnStart(j *journal.Journal, from int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if evs, err := j.Events(); err == nil {
			for i := from; i < len(evs); i++ {
				if evs[i].Type == core.EvTurnStart || evs[i].Type == core.EvTurnEnd {
					return true
				}
			}
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(waitPoll / 2)
	}
}

// pasteVisible waits for a paste of text to show on the pane's screen, and
// reports whether the input box has folded it up behind a placeholder.
func (c *Ctx) pasteVisible(paneID, before, text string) (shown, folded bool) {
	deadline := time.Now().Add(pasteShowTimeout)
	for {
		time.Sleep(pastePoll)
		if after, err := c.Mux.CapturePane(paneID, 0); err == nil && pasteShown(before, after, text) {
			return true, pasteFolded(before, after, text)
		}
		if !time.Now().Before(deadline) {
			return false, false
		}
	}
}

// submit presses Enter on a message that stands in the input box.
func (c *Ctx) submit(paneID string, bracketed, folded bool) error {
	if bracketed {
		time.Sleep(pasteSettle)
	}
	if folded {
		if err := c.Mux.SendLiteral(paneID, ownWords); err != nil {
			return err
		}
		time.Sleep(wordsSettle)
	}
	return c.Mux.SendKeys(paneID, "Enter")
}

// pastePlaceholder matches what an agent's input box shows in place of a
// long paste: "[Pasted text #2 +14 lines]" (Claude Code), "[Pasted Content
// 2899 chars]" (Codex), "[Pasted text #1 2899 chars]" (agy).
var pastePlaceholder = regexp.MustCompile(`(?i)\[pasted [^\]\n]{1,60}\]`)

// pasteNeedle is how many characters of a message are looked for on screen.
const pasteNeedle = 12

// pasteNeedleMin is the shortest stretch of a message trusted to be the
// message wherever on the screen it shows. A shorter message ("1", "ok") is
// on any screen already, in a clock or a counter that moves by itself.
const pasteNeedleMin = 6

// pasteFolded reports whether a placeholder has appeared between two captures
// for a paste of text. Words of the text that look like one are not one.
func pasteFolded(before, after, text string) bool {
	count := func(screen string) (n int) {
		for _, found := range pastePlaceholder.FindAllString(screen, -1) {
			if !strings.Contains(text, found) {
				n++
			}
		}
		return n
	}
	return count(after) > count(before)
}

// pasteShown reports whether a paste of text became visible between two
// captures of a screen: a paste placeholder appeared, or a stretch of the
// text is on screen more often than it was. Only "more often" counts,
// because the same words may already be there from an earlier message.
func pasteShown(before, after, text string) bool {
	if pasteFolded(before, after, text) {
		return true
	}
	needles := pasteNeedles(text)
	if len(needles) == 1 && utf8.RuneCountInString(needles[0]) < pasteNeedleMin {
		return shortPasteShown(before, after, text)
	}
	b, a := squash(before), squash(after)
	for _, n := range needles {
		if strings.Count(a, n) > strings.Count(b, n) {
			return true
		}
	}
	return false
}

// shortPasteShown is pasteShown for a message too short to be told from the
// rest of a screen by its letters: it must end a line that was not there
// before, as words of its own, the way an input box shows what was typed
// into it. A dialog that took the paste shows no such line, and Enter is
// not pressed into it.
func shortPasteShown(before, after, text string) bool {
	want := strings.Join(strings.Fields(text), " ")
	had := map[string]int{}
	for _, l := range strings.Split(before, "\n") {
		had[boxLine(l)]++
	}
	for _, l := range strings.Split(after, "\n") {
		l = boxLine(l)
		if had[l] > 0 {
			had[l]--
			continue
		}
		if l == want || strings.HasSuffix(l, " "+want) {
			return true
		}
	}
	return false
}

// boxLine is a screen line as its words, without the frame an input box
// draws around them.
func boxLine(l string) string {
	return strings.Join(strings.FieldsFunc(l, func(r rune) bool {
		return unicode.IsSpace(r) || (r >= 0x2500 && r <= 0x257f)
	}), " ")
}

// squash drops everything a wrapped input box puts between two characters
// of a message: white space, and the frame lines some boxes draw.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || (r >= 0x2500 && r <= 0x257f) {
			return -1
		}
		return r
	}, s)
}

// pasteNeedles are the stretches of a message looked for on screen: its
// end (an input box that scrolls shows the end), its start and its middle,
// so one that straddles a line the box decorates does not decide alone.
func pasteNeedles(text string) []string {
	r := []rune(squash(text))
	if len(r) == 0 {
		return nil
	}
	if len(r) <= pasteNeedle {
		return []string{string(r)}
	}
	mid := (len(r) - pasteNeedle) / 2
	return []string{string(r[len(r)-pasteNeedle:]), string(r[:pasteNeedle]), string(r[mid : mid+pasteNeedle])}
}

// askScreen is the screen an ask returns when its terminal's agent reports
// no turns: without it the caller would have to peek to see the answer.
func (c *Ctx) askScreen(paneID string) string {
	out, err := c.Mux.CapturePane(paneID, 0)
	if err != nil {
		return ""
	}
	return collapseBlankRuns(trimTrailingBlank(shape.StripBoundary(out)))
}
