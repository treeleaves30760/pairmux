package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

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

// lastActionIndex returns the last journal position at which the driver
// acted, or -1 if it never has. Only notes and turns after it can be
// unanswered. Timestamps can tie or go backwards, and concurrent writers
// can timestamp events in a different order from their appends.
//
// A long-lived program may only receive sends, with no completed commands.
// A request held for approval also returns the unseen notes to the caller,
// so its next wait should see the decision, not those same notes again.
func lastActionIndex(evs []core.Event) int {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Type {
		case core.EvCmdEnd, core.EvSent, core.EvApproval:
			return i
		}
	}
	return -1
}

// unseenNotes returns the notes recorded since the driver last acted.
func unseenNotes(evs []core.Event) []string {
	return noteTexts(evs[lastActionIndex(evs)+1:])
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

// notesBaseline snapshots the event count and unseen notes before run or
// wait appends a cmd_end that would mark those notes seen.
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
	return noteTexts(evs[baseline:])
}

func noteTexts(evs []core.Event) []string {
	var out []string
	for _, ev := range evs {
		if ev.Type == core.EvNote {
			out = append(out, ev.Text)
		}
	}
	return out
}
