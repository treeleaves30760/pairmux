package cli

import (
	"errors"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// settleReply attaches the notes closed by a reported completion and keeps
// any recording failure with the result, including on a single gather row.
func (t *waitTarget) settleReply(e *output.Envelope) {
	if t.completionCmd <= 0 || t.completionHit == nil {
		return
	}
	notes, err := settleReported(t.j, t.completionCmd, *t.completionHit)
	if err != nil {
		e.Next = append(e.Next, journalWarning(t.name, "command completion", err))
	}
	for _, n := range notes {
		if n != t.approved { // an approved run attaches its decision separately
			e.Notes = append(e.Notes, n)
		}
	}
}

// settleReported records the end of pending command cmdID, whose completion a
// wait is about to report, and returns the notes that recording marks as seen.
//
// Recording it is what lets --done consume an unreported completion without
// being woken by a reported one: the next wait finds no pending command and
// subscribes to the next. It also puts the end in the index when it is
// observed instead of whenever the next run gets round to it, so cmd_end
// timestamps (and the durations log and the session view derive from them)
// are no longer stretched by however long the terminal then sat idle.
//
// It is best effort and never blocks. The write lock is only tried: when run
// holds it, run settles the same command itself before starting its next one,
// and when another wait holds it, that wait is recording this same end. The
// pending command is re-read under the lock, so several subscribers woken by
// the one mark record it once.
//
// The cmd_end is stamped now, which closes every note left before it (see
// lastActedOn). Those notes are returned so the envelope that reports the
// completion delivers them, as run's envelope does after its own settlement.
func settleReported(j *journal.Journal, cmdID int, res detect.RunResult) ([]string, error) {
	release, err := j.AcquireWriteLock()
	if errors.Is(err, journal.ErrLocked) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer release()
	pending, ok, err := j.PendingCmd()
	if err != nil || !ok || pending.CmdID != cmdID {
		return nil, err
	}
	_, notes := notesBaseline(j)
	ec := res.ExitCode
	if err := j.AppendEvent(core.Event{Type: core.EvCmdEnd, CmdID: cmdID, ExitCode: &ec, Offset: res.MarkStart}); err != nil {
		return nil, err
	}
	return notes, nil
}

// heldAfter reports whether a command was held for approval after pending
// command cmdID started: the caller asked for its next command, so cmdID's
// completion is no longer news to it (see armWaitTarget).
func heldAfter(j *journal.Journal, cmdID int) bool {
	evs, err := j.Events()
	if err != nil {
		return false
	}
	return heldAfterEvents(evs, cmdID)
}

// heldAfterEvents is heldAfter over an event list. Pure: unit-tested directly.
func heldAfterEvents(evs []core.Event, cmdID int) bool {
	started := false
	for _, ev := range evs {
		switch {
		case ev.Type == core.EvCmdStart && ev.CmdID == cmdID:
			started = true
		case started && ev.Type == core.EvApproval:
			return true
		}
	}
	return false
}
