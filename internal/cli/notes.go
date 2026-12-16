package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// Notes: messages a human (or another agent) leaves for the agent driving a
// terminal, and when that agent counts as having seen them.

// A command dispatched inside the TUI writes to a buffer. It must never
// compete with the TUI for input, even though the process has a terminal.
var noteInput = func(c *Ctx) (io.Reader, bool) {
	return os.Stdin, c.Stdout == os.Stdout && isTTY() && stdinIsTTY()
}

// cmdNote records a human message for the agent driving a terminal. The agent
// sees it in the notes field of its next run/peek envelope (or via wait --human).
func (c *Ctx) cmdNote(args []string) int {
	pos, err := parseFlags(args, flagSpec{})
	if err != nil {
		return c.usage(noteUsage, err.Error())
	}
	var input io.Reader
	if len(pos) == 1 {
		if r, ok := noteInput(c); ok {
			input = r
		}
	}
	if len(pos) < 2 && input == nil {
		if isNotifyAction(pos0(pos)) && !c.terminalExists(pos[0]) {
			return c.usage(noteUsage, notifyMixupHint(pos[0]))
		}
		return c.usage(noteUsage, `pairmux note build "use the staging token"`)
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	// `note add|test|status ...` with no such terminal is almost certainly a
	// notify command. Decided from state alone, before any multiplexer call, so
	// the hint does not depend on tmux being installed.
	if isNotifyAction(pos[0]) && !c.terminalExists(pos[0]) {
		return c.fail(output.CodeNoTerminal, fmt.Sprintf("no terminal %q", pos[0]), notifyMixupHint(pos[0]))
	}
	name := pos[0]
	if rc, rejected := c.resolveTarget(&name); rejected {
		return rc
	}
	text := strings.Join(pos[1:], " ")

	term, err := state.ResolveAt(c.Mux, c.StateDir, name)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return c.noTerminal(name)
		}
		return c.muxErr(err)
	}
	if input != nil {
		prompt := c.Stdout
		if c.JSON {
			prompt = os.Stderr // keep the one-line JSON reply intact
		}
		fmt.Fprintf(prompt, "note for the agent driving %s: ", c.callerName(name))
		line, err := bufio.NewReader(input).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return c.fail(output.CodeInternal, "read note: "+err.Error(), "pairmux note "+name)
		}
		text = strings.TrimRight(line, "\r\n")
		if text == "" {
			return c.emit(output.Envelope{Status: "cancelled", Terminal: name, Output: "no note recorded"})
		}
	}
	if err := appendNote(term.Dir, text); err != nil {
		return c.fail(output.CodeInternal, err.Error(), "")
	}
	return c.emit(output.Envelope{
		Status: "noted", Terminal: name,
		Next: []string{"the agent sees this note in its next run/peek, or as output from pairmux wait " + name + " --human"},
	})
}

func appendNote(dir, text string) error {
	j, err := journal.Open(dir)
	if err != nil {
		return err
	}
	return j.AppendEvent(core.Event{Type: core.EvNote, Text: text})
}

// pos0 is the first positional, or "".
func pos0(pos []string) string {
	if len(pos) == 0 {
		return ""
	}
	return pos[0]
}

// notifyMixupHint answers `note add|test|status` when no terminal has that
// name: note leaves a message for an agent, notify configures where wait
// --notify reaches the human, and the two are one letter apart.
func notifyMixupHint(action string) string {
	return fmt.Sprintf("there is no terminal %q; to %s off-desk notifications use: pairmux notify %s", action, notifyVerb(action), action)
}

func notifyVerb(action string) string {
	switch action {
	case "add":
		return "add a target for"
	case "test":
		return "test"
	case "status":
		return "show"
	}
	return "configure"
}

// lastActedOn returns when the agent last did something to this terminal:
// finished a command, or delivered input to one. Notes older than that have
// been answered.
//
// EvSent belongs here for the terminals that never finish a command at all. A
// pane holding a long-lived program — a pager, an editor, another agent's
// terminal UI — is driven entirely by send, so its last EvCmdEnd is from
// whatever launched the program, if there ever was one. Without send as a
// boundary a note stays unseen for the life of the terminal, and every wait
// after the first returns it again instantly.
//
// EvApproval counts for the same reason: a command held for approval returns
// the unseen notes in its reply, and the wait --human it then teaches must
// block for the decision rather than hand those notes back. Pure: unit-tested
// directly.
func lastActedOn(evs []core.Event) time.Time {
	var last time.Time
	for _, ev := range evs {
		switch ev.Type {
		case core.EvCmdEnd, core.EvSent, core.EvApproval:
			if ev.TS.After(last) {
				last = ev.TS
			}
		}
	}
	return last
}

// unseenNotes returns the texts of EvNote events recorded after the agent last
// acted on the terminal — human messages it has not had a chance to see. When
// it has never acted, every note is unseen.
func unseenNotes(evs []core.Event) []string {
	acted := lastActedOn(evs)
	var notes []string
	for _, ev := range evs {
		if ev.Type == core.EvNote && (acted.IsZero() || ev.TS.After(acted)) {
			notes = append(notes, ev.Text)
		}
	}
	return notes
}

// readUnseenNotes is unseenNotes over the journal's current event log (best
// effort: an unreadable log means no notes). Used by the read-only commands
// (peek, ls); cmdRun instead snapshots via notesBaseline before it writes.
func readUnseenNotes(j *journal.Journal) []string {
	evs, err := j.Events()
	if err != nil {
		return nil
	}
	return unseenNotes(evs)
}

// notesBaseline returns the current event count and the unseen notes as of
// now. cmdRun calls it before its settlement scan appends anything, so a note
// that arrived while the previous command was unsettled cannot be eclipsed by
// the settlement EvCmdEnd's fresh timestamp.
func notesBaseline(j *journal.Journal) (eventCount int, notes []string) {
	evs, err := j.Events()
	if err != nil {
		return 0, nil
	}
	return len(evs), unseenNotes(evs)
}

// notesArrivedSince returns the texts of EvNote events appended after the
// first baseline events — notes left while the current invocation was working.
// Position-based, so it composes with notesBaseline without double counting.
func notesArrivedSince(j *journal.Journal, baseline int) []string {
	evs, err := j.Events()
	if err != nil || baseline >= len(evs) {
		return nil
	}
	if baseline < 0 {
		baseline = 0
	}
	var out []string
	for _, ev := range evs[baseline:] {
		if ev.Type == core.EvNote {
			out = append(out, ev.Text)
		}
	}
	return out
}
