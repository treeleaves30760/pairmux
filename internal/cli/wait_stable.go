package cli

import (
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/screen"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// wait --stable: the rendered screen has stopped changing.
//
// --idle measures the byte stream, and a full-screen program writes bytes
// while nothing a reader would call a change happens: it repaints an identical
// frame, refreshes a status line, moves the cursor. So --idle may never fire on
// it, and --pattern matches redrawn frames as readily as new ones. --stable
// samples what the multiplexer has rendered instead, and fires once the
// screen's text has been identical for the whole window.
//
// What counts as a change is deliberately plain: the text of any row. A visible
// spinner or elapsed-time counter therefore keeps the screen unstable, which is
// usually the right answer — it is how an agent's terminal UI says it is still
// working. A row that changes forever while the program is idle (a clock) is
// excluded explicitly, with --ignore-rows or --ignore; nothing guesses which
// rows are volatile. Colour, attributes and the cursor are not part of a
// capture, so a cursor that moves or blinks never counts.

// stableSpec is --stable and its masks, shared by every target of one wait.
// sample, when positive, overrides screen.SampleInterval(window).
type stableSpec struct {
	window time.Duration
	sample time.Duration
	mask   screen.Mask
	rnd    *rand.Rand
}

// stableState is one terminal's sampling state.
type stableState struct {
	tracker screen.Tracker
	next    time.Time // when the next capture is due
}

// parseStable validates --stable and its masks. It returns a nil spec when
// --stable was not given; the masks without it are a usage error, since they
// would silently do nothing.
func (c *Ctx) parseStable(usageLine string, seen map[string]bool, stableS, rowsS, ignoreS string) (*stableSpec, int, bool) {
	if !seen["stable"] {
		if seen["ignore-rows"] || seen["ignore"] {
			return nil, c.usage(usageLine, "--ignore-rows and --ignore refine --stable; add --stable MS"), true
		}
		return nil, 0, false
	}
	ms, err := strconv.Atoi(stableS)
	if err != nil || ms <= 0 {
		return nil, c.usage(usageLine, "bad --stable (milliseconds): "+stableS), true
	}
	spec := &stableSpec{
		window: time.Duration(ms) * time.Millisecond,
		rnd:    rand.New(rand.NewSource(time.Now().UnixNano())),
	}
	if seen["ignore-rows"] {
		rows, err := screen.ParseRows(rowsS)
		if err != nil {
			return nil, c.usage(usageLine, "bad --ignore-rows: "+err.Error()+` (e.g. --ignore-rows -1 or 1..2,-3..-1)`), true
		}
		spec.mask.Rows = rows
	}
	if seen["ignore"] {
		re, err := regexp.Compile(ignoreS)
		if err != nil {
			return nil, c.fail(output.CodeBadArgs, "bad --ignore: "+err.Error(),
				`RE2 syntax, e.g. --ignore "[0-9]+" to ignore every number on screen`), true
		}
		spec.mask.Pattern = re
	}
	return spec, 0, false
}

// pollStable takes a sample when one is due and reports whether the screen has
// now been unchanged for the window.
func (c *Ctx) pollStable(t *waitTarget, spec *stableSpec, now time.Time) (output.Envelope, bool, int, bool) {
	st := t.stable
	if now.Before(st.next) {
		return output.Envelope{}, false, 0, false
	}
	iv := spec.sample
	if iv <= 0 {
		iv = screen.SampleInterval(spec.window)
	}
	st.next = now.Add(screen.Jitter(iv, spec.rnd))
	capture, err := c.Mux.CapturePane(t.term.PaneID, 0)
	if err != nil {
		// A pane that has gone cannot be captured; say it died rather than
		// reporting the multiplexer error the death caused.
		if env, dead, rc, failed := c.stableDeadCheck(t); dead || failed {
			return env, dead, rc, failed
		}
		return output.Envelope{}, false, c.muxErr(err), true
	}
	frame := spec.mask.Apply(screen.Parse(capture))
	if st.tracker.Observe(screen.Hash(frame), now) < spec.window {
		return output.Envelope{}, false, 0, false
	}
	// The screen of a pane whose program has just exited is perfectly still,
	// and a multiplexer that keeps dead panes (tmux remain-on-exit) still
	// captures it. Confirm liveness once, at the moment of returning, so a
	// death is reported as one rather than as a settled screen.
	if env, dead, rc, failed := c.stableDeadCheck(t); dead || failed {
		return env, dead, rc, failed
	}
	return output.Envelope{
		Status: "stable",
		Next: []string{
			fmt.Sprintf("pairmux peek %s --diff", t.name),
			fmt.Sprintf("pairmux send %s --text ... --enter", t.name),
		},
	}, true, 0, false
}

// waitSleep is how long the wait loop sleeps before its next round: the usual
// poll, shortened so a jittered screen sample is taken when it falls due rather
// than on the next 200ms tick (which would undo the jitter), and so a held
// completion is accepted when its grace ends rather than up to a tick later.
func waitSleep(targets []*waitTarget, now time.Time) time.Duration {
	d := waitPoll
	for _, t := range targets {
		if until, held := t.completionHeld(); held {
			if rem := until.Sub(now); rem < d {
				d = rem
			}
		}
		if t.stable == nil || t.stable.next.IsZero() {
			continue
		}
		if until := t.stable.next.Sub(now); until < d {
			d = until
		}
	}
	if d < 10*time.Millisecond {
		d = 10 * time.Millisecond
	}
	return d
}

// stableRetryFlags reproduces --stable and its masks in a timed-out wait's
// retry hint. Pure: unit-tested directly.
func stableRetryFlags(seen map[string]bool, stableS, rowsS, ignoreS string) []string {
	if !seen["stable"] {
		return nil
	}
	flags := []string{"--stable", stableS}
	if seen["ignore-rows"] {
		flags = append(flags, "--ignore-rows", quoteToken(rowsS))
	}
	if seen["ignore"] {
		flags = append(flags, "--ignore", quoteToken(ignoreS))
	}
	return flags
}

// stableDeadCheck re-resolves the terminal and, when its pane is gone or dead,
// returns the dead envelope. failed reports a multiplexer error.
func (c *Ctx) stableDeadCheck(t *waitTarget) (output.Envelope, bool, int, bool) {
	current, err := state.ResolveAt(c.Mux, c.StateDir, t.name)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return output.Envelope{}, false, c.muxErr(err), true
	}
	if err == nil && current.Alive {
		return output.Envelope{}, false, 0, false
	}
	return t.deadResult(), true, 0, false
}

func (t *waitTarget) deadResult() output.Envelope {
	return output.Envelope{Status: string(core.StatusDead), Output: waitCurrentTail(t.j), Next: []string{
		fmt.Sprintf("pairmux log %s", t.name), "pairmux new",
	}}
}

// stableHeld reports that the screen holding still is not news on this
// terminal right now, and restarts the stability clock so it is measured from
// when it is news again. Two cases:
//
//   - A command is pending approval. Nothing was typed and nothing will happen
//     until a person decides, so the screen is still by construction; reporting
//     "stable" would read as "the command ran and settled". The decision itself
//     wakes a --human or --note wait; after it, the screen is sampled again.
//   - The wait is following an approved run to completion (see onNote). The
//     agent asked for that run's result; a pause in its output is not it.
func (t *waitTarget) stableHeld() bool {
	if t.approved == "" && !approval.Pending(t.term.Dir) {
		return false
	}
	t.stable = &stableState{}
	return true
}
