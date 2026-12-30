package cli

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// gather is wait --all and the wait half of a multi-terminal ask. In the
// latter case rows already holds the deliveries. Only submitted messages
// can have an answer. In particular, never wait for an earlier turn on a
// terminal where the new message was refused.
func (c *Ctx) gather(names []string, rows []output.Envelope, turn bool, timeout time.Duration) int {
	return c.gatherUntil(names, rows, turn, timeout, nil, "")
}

func (c *Ctx) gatherUntil(names []string, rows []output.Envelope, turn bool, timeout time.Duration, untilRE *regexp.Regexp, untilS string) int {
	condition := "--turn"
	if !turn {
		condition = "--done"
	}
	// The ordinary wait helpers emit on failure. Collect those replies
	// locally so the caller always gets one envelope with the whole batch.
	var fault output.Envelope
	observer := *c
	observer.result = &fault
	terms, err := state.ListAt(c.Mux, c.StateDir)
	if err != nil {
		if rows == nil {
			return c.muxErr(err)
		}
		observer.muxErr(err)
		return c.emitMany(rows, emitManyOpts{condition: condition, until: untilS, timeout: timeout, layerErr: fault.Error})
	}
	if rows == nil {
		rows = make([]output.Envelope, len(names))
	}
	byName := make(map[string]*state.Terminal, len(terms))
	for i := range terms {
		byName[terms[i].Name] = &terms[i]
	}
	targets := make([]*waitTarget, 0, len(names))
	stop := false
	for i, name := range names {
		if rows[i].Status != "" && !submitted(rows[i]) {
			continue
		}
		// A delivery confirmation hint can be stale once the answer
		// arrives. Keep warnings, even if the worker has since gone.
		var warnings []string
		for _, step := range rows[i].Next {
			if strings.HasPrefix(step, "warning:") {
				warnings = append(warnings, step)
			}
		}
		term := byName[name]
		if term == nil {
			if !submitted(rows[i]) {
				return c.noTerminal(name)
			}
			// The submission proves this worker existed. Even its journal
			// went away while we were delivering to the other workers.
			rows[i] = output.Envelope{Terminal: name, Mode: rows[i].Mode, Status: "dead", Next: append(warnings, "pairmux new")}
			stop = true
			continue
		}
		rows[i] = output.Envelope{Terminal: name, Mode: string(term.Mode), Status: "waiting", Next: warnings}
		t, _, failed := observer.armResolved(term, false, !turn, false, 0)
		if failed {
			if fault.Error.Code == output.CodeBadArgs {
				// --done on a program is invalid before the wait begins.
				return c.emit(fault)
			}
			rows[i].Error = fault.Error
			stop = true
			continue
		}
		targets = append(targets, t)
		t.row = &rows[i]
	}
	fallback := armTurns(targets, turn, nil)
	if untilRE != nil {
		armUntil(targets, untilRE, untilRetryCmd(names, true, untilS))
	}

	// One timer and one pane listing per liveness check. Finished targets
	// stay in their original slots but leave the polling set. Finish the
	// current sweep even on a prompt so a later name's ready answer is in.
	deadline := time.Now().Add(timeout)
	checkAt := time.Now().Add(time.Second)
	var layerErr *output.ErrInfo
	active := append([]*waitTarget(nil), targets...)
	for len(active) != 0 {
		if !time.Now().Before(checkAt) {
			if err := c.refreshAlive(active); err != nil {
				observer.muxErr(err)
				layerErr = fault.Error
				break
			}
			checkAt = time.Now().Add(time.Second)
		}
		outstanding := active[:0]
		for _, t := range active {
			env, ready, _, failed := observer.pollGather(t, fallback)
			if failed {
				// The observation failed, not the delivery. Keep the
				// worker in the wait retry and finish this sweep.
				t.row.Error = fault.Error
				stop = true
				continue
			}
			if !ready {
				outstanding = append(outstanding, t)
				continue
			}
			env.Next = append(env.Next, t.row.Next...)
			*t.row = c.waitResult(t, env)
			if interruptsGather(env.Status) {
				stop = true
			}
		}
		active = outstanding
		if stop || !time.Now().Before(deadline) {
			break
		}
		if len(active) > 0 {
			time.Sleep(min(waitSleep(active, time.Now()), time.Until(deadline)))
		}
	}

	// Even an interrupted wait reports completions already seen during
	// the grace period for shells that omit command-start marks.
	var timeoutNotes []string
	for _, t := range active {
		if t.flushCompletion() {
			*t.row = c.waitResult(t, t.completed(true))
		} else if t.passedCount > 0 {
			note := passedOverNote(t.name, t.passedCount, t.passedEnd != nil, t.passedProcs)
			t.row.Next = append(t.row.Next, note)
			timeoutNotes = append(timeoutNotes, note)
		}
	}

	// A cancelled wait must not consume a completion it never reported.
	// As in a single wait, try the write lock only to record the result.
	for _, t := range targets {
		t.settleReply(t.row)
	}
	return c.emitMany(rows, emitManyOpts{
		condition:    condition,
		until:        untilS,
		timeout:      timeout,
		layerErr:     layerErr,
		timeoutNotes: timeoutNotes,
	})
}

// refreshAlive checks all outstanding panes together. A new pane under a
// reused name cannot answer for the pane the caller started waiting on.
func (c *Ctx) refreshAlive(active []*waitTarget) error {
	panes, err := c.Mux.ListManaged()
	if err != nil && !state.IsNoServer(err) {
		return err
	}
	alive := make(map[string]string, len(panes))
	for _, p := range panes {
		if !p.Dead {
			alive[p.Name] = p.PaneID
		}
	}
	for _, t := range active {
		id, ok := alive[t.name]
		t.term.Alive = ok && id == t.term.PaneID
	}
	return nil
}

func (c *Ctx) pollGather(t *waitTarget, fallback *stableSpec) (output.Envelope, bool, int, bool) {
	if !t.term.Alive {
		return t.deadResult(), true, 0, false
	}
	// A held input has no turn yet. Neither an older answer nor a
	// motionless screen can stand in for the human's decision.
	if t.turn || t.turnByScreen {
		if info := pendingInfo(t.term.Dir); info != nil {
			return output.Envelope{Status: "pending-approval", Approval: info,
				Next: []string{decisionWait(t.name)}}, true, 0, false
		}
	}
	switch {
	case t.turn:
		if env, ready := t.pollTurn(); ready {
			return env, true, 0, false
		}
		return c.pollTurnQuiet(t, time.Now())
	case t.turnByScreen:
		if !t.stableHeld() {
			return c.pollStable(t, fallback, time.Now())
		}
	default:
		if err := t.scanCompletion(); err != nil {
			return output.Envelope{}, false, c.fail(output.CodeInternal, err.Error(), ""), true
		}
		if t.completionHit != nil {
			return t.completed(true), true, 0, false
		}
	}
	return output.Envelope{}, false, 0, false
}

func submitted(e output.Envelope) bool {
	return e.Status == "delivered" || e.Status == "sent"
}

func interruptsGather(status string) bool {
	return status == "pending-approval" || status == "blocked" || status == "turn-failed" || status == "dead"
}

type emitManyOpts struct {
	condition    string
	until        string
	timeout      time.Duration
	layerErr     *output.ErrInfo
	timeoutNotes []string
}

// emitMany reports the first actionable result in caller order, never
// completion order. An error keeps its original code. An interrupted wait
// still names the terminal that stopped it even if another delivery failed.
func (c *Ctx) emitMany(rows []output.Envelope, opts emitManyOpts) int {
	condition := opts.condition
	timeout := opts.timeout
	tell := condition == ""
	e := output.Envelope{Status: "gathered", Results: rows}
	if tell {
		e.Status = "delivered"
		condition = "--turn"
	}
	var rest []string
	var attention, interrupt, failure, waitFailure *output.Envelope
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Status == "waiting" || submitted(*r):
			// A failure to list the layer before arming an ask leaves
			// the original delivery statuses in place.
			rest = append(rest, r.Terminal)
			if r.Error != nil && waitFailure == nil {
				waitFailure = r
			}
			if tell && r.Status == "sent" {
				e.Status = "sent"
			}
		case r.Error != nil:
			if failure == nil {
				failure = r
			}
		case !tell && interruptsGather(r.Status):
			if interrupt == nil {
				interrupt = r
			}
		case r.Status == "pasted" || r.Status == "pending-approval":
			if attention == nil {
				attention = r
			}
		}
	}
	if failure != nil {
		attention = failure
		e.Error = failure.Error
	}
	switch {
	case opts.layerErr != nil:
		e.Status, e.Error = "error", opts.layerErr
	case waitFailure != nil:
		e.Status, e.Terminal, e.Error = "error", waitFailure.Terminal, waitFailure.Error
	case interrupt != nil:
		e.Status, e.Terminal, e.Next = interrupt.Status, interrupt.Terminal, interrupt.Next
		e.Approval = interrupt.Approval
	case !tell && len(rest) != 0:
		e.Status = "timeout"
		e.Next = append(e.Next, opts.timeoutNotes...)
		if failure != nil {
			e.Next = append(e.Next, failure.Next...)
			if len(e.Next) == 0 {
				e.Next = []string{fmt.Sprintf("check the delivery error for %s in results", c.callerName(failure.Terminal))}
			}
		}
		timeout = retryTimeout(timeout, false)
	case attention != nil:
		e.Status, e.Terminal, e.Next = attention.Status, attention.Terminal, attention.Next
		if attention.Error != nil {
			e.Status = "error" // a repeat delivery can also identify an existing hold
		} else if e.Status == "pending-approval" {
			e.Approval = attention.Approval
		}
	}
	if len(rest) != 0 {
		flags := []string{condition}
		if condition == "--turn" && opts.until != "" {
			flags = append(flags, "--until", quoteToken(opts.until))
		}
		if len(rest) > 1 {
			flags = append(flags, "--all")
		}
		e.Next = append(e.Next, waitRetryHint(rest, flags, timeout))
	}
	return c.emit(e)
}
