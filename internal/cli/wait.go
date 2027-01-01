package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/shape"
	"github.com/treeleaves30760/pairmux/internal/shellhooks"
	"github.com/treeleaves30760/pairmux/internal/state"
)

const (
	waitPoll = 200 * time.Millisecond

	// turnFallbackStable is how long the screen must hold still to stand in
	// for a turn end on a terminal whose agent reports none. An agent's UI
	// animates while it works, so two seconds of nothing is a turn over or
	// a question on screen.
	turnFallbackStable = 2 * time.Second

	// answeredSettle is how long a handoff terminal must keep looking like it has
	// moved past its prompt before --human calls the human done. A rejected answer
	// is echoed before the program re-prompts, and without this hold that gap
	// would read as progress.
	answeredSettle = 500 * time.Millisecond

	// handoffRetryFloor is the shortest deadline a timed-out handoff will suggest
	// waiting again for. A handoff is paced by a person, and the skill's rule is
	// that its wait is never shortened below pairmux's 300s default — the hint an
	// agent is told to follow must not be the thing that breaks it.
	handoffRetryFloor = 300 * time.Second
)

// turnQuiet is how long a terminal with active hooks and an open turn must
// hold its rendered screen still before wait --turn gives up on the stop
// hook and returns status "stable". A package variable so tests can shorten it.
var turnQuiet = 30 * time.Second

// descendantsSince lists live processes descended from a pane's process since
// a moment; a package variable so unit tests can supply a process list.
var descendantsSince = detect.DescendantsSince

func turnQuietWindow() time.Duration {
	if s := os.Getenv("PAIRMUX_TURN_QUIET"); s != "" {
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			return d
		}
	}
	return turnQuiet
}

// turnQuietSampleInterval spaces quiet-turn captures at a tenth of the window,
// never under 200ms (3s for the default 30s window), so a long wait on active
// hooks does not hammer capture-pane.
func turnQuietSampleInterval(window time.Duration) time.Duration {
	iv := window / 10
	if iv < 200*time.Millisecond {
		iv = 200 * time.Millisecond
	}
	return iv
}

// waitTarget is one terminal's share of a wait: the baselines it was armed
// with, and the per-condition state that has to survive between polls. One is
// built per name so a wait over several terminals is genuinely one wait rather
// than a race between several — the conditions are evaluated against each
// terminal independently. By default the first to fire ends it for all of them.
type waitTarget struct {
	name string
	term *state.Terminal
	j    *journal.Journal
	row  *output.Envelope // this terminal's slot in a gather, nil for first-wins

	baseSize   int64
	pattern    patternWatch // --pattern, from baseSize on
	baseEvents int

	// completion: --done, and --human's fallback for a prompt whose program
	// says nothing after it is answered.
	completion      *detect.CompletionWatcher
	completionHit   *detect.RunResult // read from the watch, not yet reported (scanCompletion)
	completionFrom  int64
	completionEcho  string
	completionFull  string
	completionStart time.Time
	// completionCmd is the pending command the completion watch is armed on,
	// 0 when it watches for whatever command comes next. Reporting that
	// command's completion records it (see settleReported).
	completionCmd int

	// answered: --human's primary signal, that the prompt is no longer on screen.
	// All four are set together by armAnswered, which may run at arm time or on
	// any later poll — a handoff can be armed before its prompt exists.
	watchAnswered   bool
	answerScan      int64
	answerSubmitted bool
	answeredAt      time.Time

	lastStateCheck time.Time
	peekHint       string

	// stable: --stable's per-terminal sampling state (nil when not armed).
	stable *stableState

	// turn: --turn is armed and the terminal's agent reports its turns.
	// turnByScreen: it reports none, and the screen holding still stands in.
	// turnOpen: a turn is currently open (turn_start or submitted tell), so
	// the slower turnQuiet screen watch is active.
	// turnBytes: length of the last event log read with no answer.
	// turnQuiet: the slower screen-stability spec for hooked terminals.
	// untilRE: compiled --until pattern when --turn --until was given.
	// untilRetry: retry wait command for this wait without --timeout, used in
	// the unmatched hint.
	// passedEnd: latest non-matching normal turn_end while waiting to see
	// whether the agent goes on by itself (nil once a newer turn starts).
	// passedStarted, passedEarlier: turn metadata paired with passedEnd.
	// passedIdx: event index of the last counted passed-over turn_end; the
	// event log is append-only, so an index identifies an event for the
	// length of a wait.
	// passedCount: distinct non-matching turn_end events passed over so far.
	// passedProcs: live descendants found on the last quiet-window check
	// while waiting past a passed-over end, reported on timeout.
	turn         bool
	turnByScreen bool
	turnOpen     bool
	turnBytes    int64
	turnQuiet    *stableSpec
	untilRE      *regexp.Regexp
	untilRetry   string
	// noteRE: compiled --until pattern when it chooses among notes, not turns.
	noteRE        *regexp.Regexp
	passedEnd     *core.Event
	passedStarted time.Time
	passedEarlier int
	passedIdx     int
	passedCount   int
	passedProcs   []detect.Proc

	// approved is the decision note of an approved run the wait is now
	// following to completion (see onNote); "" until one arrives.
	approved string
}

// cmdWait blocks until one of its terminals satisfies a condition: the running
// command finishing (--done), new output matching --pattern, a new note event
// (--note, or --human with its handoff extras), the rendered screen holding
// still (--stable MS, see wait_stable.go), or quiescence (--idle MS, the
// default). It takes no lock while it blocks and records nothing but the end of
// a pending command whose completion it reports (see settleReported), so a
// human and any number of agents can wait on the same terminal at once, which
// is what makes --done a broadcast: every subscriber wakes on the one
// completion mark.
//
// Several names may be given, separated by spaces or commas. The wait then ends
// on the first terminal to satisfy a condition unless --all gathers their
// results (gather.go). In a first-wins wait the envelope names the winner. This
// is the join an agent driving a fleet of terminals needs: without it, waiting
// on five sub-agents means five processes polling five deadlines, and whichever
// one finishes first cannot wake the others.
//
// --note is the note condition on its own. --human is the handoff composite:
// notes, plus the prompt being answered, plus the command completing — three
// signals because a human at a keyboard may leave any one of them behind. An
// agent waiting for another agent's turn to end wants only the first, and wants
// it without --human's habit of returning early on a terminal that was already
// sitting at a prompt when the wait was armed.
func (c *Ctx) cmdWait(args []string) int {
	const usageLine = waitUsage

	var idleS, patternS, timeoutS, stableS, ignoreRowsS, ignoreS, untilS, cmdS, afterS string
	var human, notifyHuman, doneFlag, noteFlag, turnFlag, all bool
	seen := map[string]bool{}
	pos, err := parseFlags(args, flagSpec{
		bools: map[string]*bool{"human": &human, "notify": &notifyHuman, "done": &doneFlag, "note": &noteFlag, "turn": &turnFlag, "all": &all},
		vals: map[string]*string{"idle": &idleS, "pattern": &patternS, "timeout": &timeoutS,
			"stable": &stableS, "ignore-rows": &ignoreRowsS, "ignore": &ignoreS, "until": &untilS, "cmd": &cmdS, "after": &afterS},
		seen: seen,
	})
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	names, err := waitNames(pos)
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	wantCmd := 0
	if seen["cmd"] {
		id, err := strconv.Atoi(cmdS)
		if err != nil || id < 1 {
			return c.usage(usageLine, "bad --cmd id (the cmd_id of a run reply): "+cmdS)
		}
		if !doneFlag {
			return c.usage(usageLine, "--cmd needs --done: pairmux wait "+names[0]+" --done --cmd "+cmdS)
		}
		if len(names) != 1 || all || human || notifyHuman || noteFlag || turnFlag || seen["until"] ||
			seen["idle"] {
			return c.usage(usageLine, "--cmd takes one terminal and only --done, --pattern, --stable and --timeout")
		}
		wantCmd = id
	}
	var after int64
	if seen["after"] {
		n, err := strconv.ParseInt(afterS, 10, 64)
		if err != nil || n < 1 {
			return c.usage(usageLine, "bad --after (the after of a pattern-found reply): "+afterS)
		}
		if wantCmd == 0 || !seen["pattern"] {
			return c.usage(usageLine, "--after needs --cmd and --pattern")
		}
		after = n
	}
	var untilRE *regexp.Regexp
	if seen["until"] {
		if !turnFlag && !noteFlag && !human {
			return c.fail(output.CodeBadArgs, "--until requires --turn, --note or --human",
				fmt.Sprintf(`pairmux wait %s --turn --until '(?m)^STATUS:'`, names[0]))
		}
		re, err := regexp.Compile(untilS)
		if err != nil {
			return c.fail(output.CodeBadArgs, "bad --until: "+err.Error(),
				fmt.Sprintf(`RE2 syntax, e.g. pairmux wait %s --turn --until '(?m)^STATUS:'`, names[0]))
		}
		untilRE = re
	}
	if all && (len(names) < 2 || turnFlag == doneFlag || human || notifyHuman || noteFlag ||
		seen["idle"] || seen["pattern"] || seen["stable"] || seen["ignore"] || seen["ignore-rows"]) {
		return c.fail(output.CodeBadArgs, "--all needs at least two distinct terminals and only --turn or --done",
			"pairmux wait a,b --turn --all   # or --done for shells, with optional --timeout D")
	}
	if rc, rejected := c.resolveTargets(names); rejected {
		return rc
	}

	idleMS := 800
	if idleS != "" {
		v, err := strconv.Atoi(idleS)
		if err != nil || v <= 0 {
			return c.usage(usageLine, "bad --idle (milliseconds): "+idleS)
		}
		idleMS = v
	}
	timeout := 300 * time.Second
	if timeoutS != "" {
		d, err := time.ParseDuration(timeoutS)
		if err != nil {
			return c.usage(usageLine, "bad --timeout: "+err.Error())
		}
		timeout = d
	}
	if all {
		return c.gatherUntil(names, nil, turnFlag, timeout, untilRE, untilS)
	}
	stable, rc, failed := c.parseStable(usageLine, seen, stableS, ignoreRowsS, ignoreS)
	if failed {
		return rc
	}
	var patternRE *regexp.Regexp
	if seen["pattern"] {
		re, err := regexp.Compile(patternS)
		if err != nil {
			return c.fail(output.CodeBadArgs, "bad --pattern: "+err.Error(),
				`RE2 syntax, e.g. pairmux wait `+names[0]+` --pattern "error|panic"`)
		}
		patternRE = re
	}
	// Idle is the default condition; an explicit --idle arms it alongside the
	// others. First condition satisfied wins. --done must not inherit it: a
	// subscriber asking for the next completion would otherwise return instantly
	// on the idle terminal it is subscribing to. Nor must --note, whose whole
	// point is to block until something signals.
	// --stable is a condition of its own in the same way.
	// --turn is a condition of its own too: it waits for the agent's word.
	waitIdle := (!seen["pattern"] && !seen["human"] && !seen["done"] && !seen["note"] && !seen["stable"] && !seen["turn"]) || seen["idle"]
	// The note condition itself. --human arms it too, alongside its extras.
	waitNote := human || noteFlag

	targets := make([]*waitTarget, 0, len(names))
	for _, name := range names {
		t, rc, failed := c.armWaitTarget(name, human, doneFlag, waitNote, wantCmd)
		if failed {
			return rc
		}
		if wantCmd > 0 {
			// An id that already ended is answered from the journal and leaves
			// every other command alone; the pending one is waited for as
			// plain --done does; anything else is refused.
			if rc, answered := c.answerOwnCmd(t, wantCmd); answered {
				return rc
			}
			// The command is known, so its output is searched from the first
			// line: a match printed before this wait, or between two of them,
			// is found like a later one.
			if size := t.j.Size(); after > size {
				return c.fail(output.CodeBadArgs,
					fmt.Sprintf("--after %d is past the end of what %q has printed (%d): it is from another terminal", after, name, size),
					"leave --after out to search from the first line")
			}
			t.pattern = commandWatch(t.j, t.completionFrom, t.completionEcho, t.term.Mode, after)
		}
		if t.term.Meta.NoLog && (seen["pattern"] || waitIdle) {
			return c.fail(output.CodeBadArgs,
				fmt.Sprintf("terminal %q keeps no output history (created with --no-log): --pattern and --idle have no output to watch", name),
				fmt.Sprintf("pairmux wait %s --stable 1500   # its screen, which is kept", name))
		}
		if stable != nil {
			t.stable = &stableState{}
		}
		targets = append(targets, t)
	}
	turnFallback := armTurns(targets, turnFlag, stable)
	switch {
	case untilRE != nil && turnFlag:
		armUntil(targets, untilRE, untilRetryCmd(names, false, untilS))
	case untilRE != nil:
		for _, t := range targets {
			t.noteRE = untilRE
		}
	}

	retry := append(turnRetryFlags(turnFlag, seen["until"], untilS),
		retryFlags(seen, idleS, patternS, human, doneFlag, noteFlag, notifyHuman)...)
	if wantCmd > 0 {
		retry = append(retry, "--cmd", strconv.Itoa(wantCmd))
	}
	retryAfter := func(off int64) []string {
		flags := append(slices.Clone(retry), stableRetryFlags(seen, stableS, ignoreRowsS, ignoreS)...)
		if off > 0 {
			flags = append(flags, "--after", strconv.FormatInt(off, 10))
		}
		return flags
	}
	var extraNext []string
	var summoned *summons
	finish := func(t *waitTarget, e output.Envelope) int {
		if e.Status == "pattern-found" && e.After > 0 {
			e.Next = append(e.Next, waitRetryHint(names, retryAfter(e.After), timeout)+"   # go on after this match")
		} else if e.Status == "stable" || e.Status == "timeout" {
			if wantCmd > 0 {
				e.CmdID = wantCmd
			}
			if patternRE != nil {
				e.After = t.pattern.searched()
			}
		}
		// One of several agents answered: the wait for the rest is this
		// one's name dropped, which is otherwise the caller's to work out
		// (the turn it just read stays unanswered until it sends again, so
		// the same wait would hand it straight back).
		if turnFlag && len(names) > 1 && (e.Status == "turn-end" || e.Status == "turn-failed" || e.Status == "blocked" || (t.turn && e.Status == "stable")) {
			var rest []string
			for _, n := range names {
				if n != t.name {
					rest = append(rest, n)
				}
			}
			e.Next = append(e.Next, waitRetryHint(rest, retry, timeout)+"   # the others")
		}
		if summoned != nil {
			e.Notified = summoned.deliveries()
		}
		if len(extraNext) > 0 {
			e.Next = append(append([]string{}, extraNext...), e.Next...)
		}
		return c.emit(c.waitResult(t, e))
	}
	// A wait that times out has not failed — the agent is meant to wait again, and
	// the hint it follows must be the *same* wait with a longer deadline. Rebuild
	// it from the parsed flags: a hint that dropped --human turned the retry into
	// a plain idle wait, which at the handoff prompt returns instantly and puts
	// the agent straight back where it started.
	retryHint := func() string {
		from := after
		if patternRE != nil {
			from = max(from, targets[0].pattern.searched())
		}
		return waitRetryHint(names, retryAfter(from), retryTimeout(timeout, human)) +
			retryNote(human, notifyHuman)
	}

	// A note the human already left and the driver has yet to answer
	// satisfies the note condition immediately: the natural ordering is "the
	// other side signals, THEN the agent waits", so an unseen pre-existing note
	// must not be ignored. Checked before --notify fires so a human whose note is
	// already waiting is not re-pinged.
	if waitNote {
		for _, t := range targets {
			if evs, err := t.j.Events(); err == nil {
				if note, ok := latestUnseenNoteMatching(evs, t.noteRE); ok {
					if env, done := t.onNote(evs, note, human); done {
						return finish(t, env)
					}
				}
			}
		}
	}

	// A turn that already ended and has not been acted on is the answer, as
	// an unseen note is: the natural order is "send, then wait", and a fast
	// agent finishes in between. So is an agent already stopped at a prompt.
	if turnFlag {
		for _, t := range targets {
			if env, done := t.pollTurn(); done {
				return finish(t, env)
			}
		}
	}

	if notifyHuman {
		// Off-desk pushes go out in the background (see summonHuman); their
		// outcome rides on whatever envelope ends the wait, as notified.
		summoned = c.summonHuman(targets)
		if summoned.desktop.Status != "sent" && !summoned.offDesk {
			extraNext = append(extraNext, "notification failed — check the terminal manually")
		}
	}

	idleFor := time.Duration(idleMS) * time.Millisecond
	deadline := time.Now().Add(timeout)
	for {
		spec := waitPollSpec{
			patternRE: patternRE,
			waitNote:  waitNote,
			human:     human,
			waitIdle:  waitIdle,
			idleFor:   idleFor,
			stable:    stable,
			turn:      turnFlag,
		}
		if spec.stable == nil {
			spec.stable = turnFallback
		}
		// Read every completion watch before any terminal's quiet is judged: a
		// completion held on one terminal holds the quiet verdicts of all of
		// them (see completionHeld), and one polled later in the round would
		// otherwise not be seen until another terminal had already answered.
		for _, t := range targets {
			if err := t.scanCompletion(); err != nil {
				return c.fail(output.CodeInternal, err.Error(), "")
			}
			if _, held := t.completionHeld(); held {
				spec.completionHeld = true
			}
		}
		for _, t := range targets {
			env, done, rc, failed := c.pollWaitTarget(t, spec)
			if failed {
				return rc
			}
			if done {
				return finish(t, env)
			}
		}
		if !time.Now().Before(deadline) {
			// A completion observed beats a timeout: take a held one now rather
			// than leave it unreported because the grace outlasted the deadline.
			for _, t := range targets {
				if t.flushCompletion() {
					spec.completionHeld = false
					if env, done, rc, failed := c.pollWaitTarget(t, spec); failed {
						return rc
					} else if done {
						return finish(t, env)
					}
				}
			}
			next := []string{targets[0].peekHint, retryHint()}
			if human {
				// A handoff that times out means the human has not come yet — the one
				// thing the agent must not conclude is that it should act instead.
				next = []string{"the human has not answered yet — do NOT type the secret", retryHint(), targets[0].peekHint}
			} else if turnFlag {
				// The same wait again is safe: a turn that ends in between
				// is still there for it (see unansweredTurn).
				var passedNotes []string
				if untilRE != nil {
					for _, t := range targets {
						if t.passedCount > 0 {
							passedNotes = append(passedNotes, passedOverNote(t.name, t.passedCount, t.passedEnd != nil, t.passedProcs))
						}
					}
				}
				if len(passedNotes) > 0 {
					next = append(passedNotes, fmt.Sprintf("pairmux peek %s --screen", targets[0].name), retryHint())
				} else {
					next = []string{
						"no turn has ended yet: the agent is still working, or is stopped at something its CLI does not report",
						fmt.Sprintf("pairmux peek %s --screen", targets[0].name), retryHint(),
					}
				}
			}
			return finish(targets[0], output.Envelope{Status: "timeout", Next: next})
		}
		time.Sleep(waitSleep(targets, time.Now()))
	}
}

func armTurns(targets []*waitTarget, turnFlag bool, stable *stableSpec) *stableSpec {
	var turnFallback, quietSpec *stableSpec
	// --turn ends on what the agent's own CLI reports. A terminal whose
	// agent reports nothing (no hooks on its run, or not an agent pairmux
	// knows) has only its screen to go by: for those, and only when the
	// caller gave no --stable of their own, the screen holding still stands
	// in, and the reply says that is what it was.
	//
	// Terminals whose hooks are active also get a slower screen watch
	// (turnQuiet) while a turn is open, so a turn whose end the CLI never
	// reports does not hang wait --turn until its timeout.
	if turnFlag {
		for _, t := range targets {
			t.turn = t.term.Meta.AgentHooks == hooksActive
			if stable != nil {
				continue
			}
			if !t.turn {
				if turnFallback == nil {
					turnFallback = &stableSpec{window: turnFallbackStable, rnd: rand.New(rand.NewSource(time.Now().UnixNano()))}
				}
				t.stable = &stableState{}
				t.turnByScreen = true
			} else {
				if quietSpec == nil {
					w := turnQuietWindow()
					quietSpec = &stableSpec{
						window: w,
						sample: turnQuietSampleInterval(w),
						rnd:    rand.New(rand.NewSource(time.Now().UnixNano())),
					}
				}
				t.stable = &stableState{}
				t.turnQuiet = quietSpec
			}
		}
	}
	return turnFallback
}

func armUntil(targets []*waitTarget, untilRE *regexp.Regexp, retryCmd string) {
	for _, t := range targets {
		t.untilRE = untilRE
		t.untilRetry = retryCmd
	}
}

func untilRetryCmd(names []string, all bool, untilS string) string {
	parts := []string{"pairmux", "wait", strings.Join(names, ","), "--turn"}
	if all {
		parts = append(parts, "--all")
	}
	parts = append(parts, "--until", quoteToken(untilS))
	return strings.Join(parts, " ")
}

// turnRetryFlags reproduces --turn and any --until pattern, which may be for
// notes, for a retry hint.
func turnRetryFlags(turn, hasUntil bool, untilS string) []string {
	var flags []string
	if turn {
		flags = append(flags, "--turn")
	}
	if hasUntil {
		flags = append(flags, "--until", quoteToken(untilS))
	}
	return flags
}

func passedOverNote(name string, count int, stillLatest bool, procs []detect.Proc) string {
	if !stillLatest {
		return fmt.Sprintf("%s: %d turn end(s) arrived without matching --until, and the agent has started another turn since: it is still working", name, count)
	}
	if len(procs) > 0 {
		return fmt.Sprintf("%s: %d turn end(s) arrived without matching --until; a process the agent started is still running (%s), so it is expected to go on. pairmux wait %s --turn (without --until) returns the latest turn end at once", name, count, formatProcs(procs), name)
	}
	return fmt.Sprintf("%s: %d turn end(s) arrived without matching --until; pairmux wait %s --turn (without --until) returns the latest one at once", name, count, name)
}

func formatProcs(procs []detect.Proc) string {
	show := procs
	extra := 0
	if len(show) > 2 {
		extra = len(show) - 2
		show = show[:2]
	}
	parts := make([]string, len(show))
	for i, p := range show {
		if p.Name != "" {
			parts[i] = fmt.Sprintf("pid %d %s", p.Pid, p.Name)
		} else {
			parts[i] = fmt.Sprintf("pid %d", p.Pid)
		}
	}
	s := strings.Join(parts, ", ")
	if extra > 0 {
		s += fmt.Sprintf(" and %d more", extra)
	}
	return s
}

// waitResult completes the reply shared by a single wait and a gather row.
func (c *Ctx) waitResult(t *waitTarget, e output.Envelope) output.Envelope {
	if (t.turnByScreen || t.turn) && e.Status == "stable" {
		if t.turnByScreen {
			if t.untilRE != nil {
				e.Next = append([]string{t.name + " reports no turns, so --until was not applied; this is its screen holding still, not the agent saying it is done"}, e.Next...)
			} else {
				e.Next = append([]string{t.name + " reports no turns, so this is its screen holding still, not the agent saying it is done"}, e.Next...)
			}
		}
		if c.asking && e.Output == "" {
			e.Output = c.askScreen(t.term.PaneID)
		}
	}
	e.Terminal = t.name
	e.Mode = string(t.term.Mode)
	// Program terminals never see run's large-journal guard.
	e.Next = appendGuard(e.Next, t.j, t.name)
	return e
}

// waitNames splits the positional arguments into terminal names, accepting both
// separators an agent is likely to reach for ("wait a b c" and "wait a,b,c").
// Duplicates are dropped rather than rejected: waiting on one terminal twice is
// harmless, but arming two targets on it would poll it twice per tick. Pure:
// unit-tested directly.
func waitNames(pos []string) ([]string, error) {
	seen := map[string]bool{}
	var names []string
	for _, arg := range pos {
		for _, n := range strings.Split(arg, ",") {
			n = strings.TrimSpace(n)
			if n == "" {
				continue
			}
			if seen[n] {
				continue
			}
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("pairmux ls")
	}
	return names, nil
}

// armWaitTarget resolves one terminal and records the baselines its conditions
// are measured against. failed reports that the whole wait must abort with rc:
// a name that does not resolve is the caller's mistake, not a condition that
// might yet come true on the others.
//
// onlyCmd is the command a --cmd wait names, or 0: the pending command is then
// reported even when a held run follows it (see armResolved).
func (c *Ctx) armWaitTarget(name string, human, doneFlag, waitNote bool, onlyCmd int) (t *waitTarget, rc int, failed bool) {
	term, err := state.ResolveAt(c.Mux, c.StateDir, name)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, c.noTerminal(name), true
		}
		return nil, c.muxErr(err), true
	}
	if !term.Alive {
		next := "pairmux new"
		if onlyCmd > 0 {
			next = fmt.Sprintf("pairmux log %s --cmd %d   # what the command printed before the terminal ended", name, onlyCmd)
		}
		return nil, c.fail(output.CodeDead, fmt.Sprintf("terminal %q is dead", name), next), true
	}
	return c.armResolved(term, human, doneFlag, waitNote, onlyCmd)
}

func (c *Ctx) armResolved(term *state.Terminal, human, doneFlag, waitNote bool, onlyCmd int) (t *waitTarget, rc int, failed bool) {
	name := term.Name
	program := term.Meta.Shell == ""
	if doneFlag && program {
		return nil, c.fail(output.CodeBadArgs, "this terminal runs a program, not a shell",
			fmt.Sprintf("--done needs shell completion marks; use pairmux wait %s --pattern RE or --idle 800", name)), true
	}
	j, err := journal.Open(term.Dir)
	if err != nil {
		return nil, c.fail(output.CodeInternal, err.Error(), ""), true
	}

	size := j.Size()
	t = &waitTarget{
		name: name, term: term, j: j,
		baseSize:  size,
		pattern:   patternWatch{off: size},
		peekHint:  fmt.Sprintf("pairmux peek %s", name),
		passedIdx: -1,
	}
	if waitNote {
		if evs, err := j.Events(); err == nil {
			t.baseEvents = len(evs)
		}
	}
	if !doneFlag && !human {
		return t, 0, false
	}

	// Completion baseline. Only run and wait record a command's end, and each
	// records exactly the end it reports: run when its command finishes (or, for
	// one an earlier run left running, lazily before its next command), wait
	// when it hands a pending command's completion to its caller (see
	// settleReported). So a cmd_start with no cmd_end is a command whose end no
	// caller has been told — still running, or finished since the last reply
	// about it said "running" or "awaiting-input". The completion mark in
	// raw.log, not the event log, says which of the two.
	startStatus, _ := detect.ClassifyPending(j, deriveTerminalStatus(j, term.Alive, term.Mode, program), term.Mode, term.Meta.Tty)
	pending, hasPending, _ := j.PendingCmd()
	inFlight := hasPending && (startStatus == core.StatusRunning || startStatus == core.StatusAwaitingInput)

	// Both conditions watch the pending command, whether it is still in flight
	// or already finished. An unreported completion is the news the caller was
	// told to wait for: `run` answered "running" or "awaiting-input" and named
	// this wait as the next step, and a command that finishes before the wait
	// starts — a prompt answered by send typically finishes within
	// milliseconds — must not make it sit out its deadline. For --human it is
	// also the only evidence of a human who answered in the pane, which leaves no
	// note and no event behind. A completion already reported is settled, so
	// there is no pending command and --done subscribes to the next one rather
	// than being handed a result its caller has had.
	//
	// One finished command is not news: one followed by a run the approval
	// policy held back. The caller has moved on to the next command, and that
	// run would have recorded this end itself had the gate not stopped it
	// first; handing it to the wait the caller was then told to run — for the
	// decision — would report the wrong command as done.
	//
	// --note arms neither. It is the plain "something signalled" wait, and a
	// completion it did not ask about is not that signal.
	if hasPending && !inFlight && pending.CmdID != onlyCmd && heldAfter(j, pending.CmdID) {
		hasPending = false
	}
	if doneFlag || (human && hasPending) {
		t.completionFrom, t.completionFull = t.baseSize, fmt.Sprintf("pairmux log %s --range 1:end", name)
		if hasPending {
			t.completionFrom, t.completionEcho, t.completionCmd = pending.Offset, pending.Text, pending.CmdID
			if inFlight {
				// A completion that predates the wait has no knowable duration:
				// measuring to now would report the time it sat unread.
				t.completionStart = pending.TS
			}
			t.completionFull = fmt.Sprintf("pairmux log %s --cmd %d", name, pending.CmdID)
			if term.Mode == core.ModeSentinel {
				t.completionEcho = shellhooks.SentinelPrefix(term.Meta.Shell) + t.completionEcho + shellhooks.SentinelSuffix(term.Meta.Shell)
			}
		}
		t.completion = detect.NewCompletionWatcher(t.completionFrom, term.Mode, shellhooks.SentinelHasBoundary(term.Meta.Shell))
	}

	// What a handoff is actually waiting for is the human finishing, not the
	// command finishing: answering the password of a five-minute migration ends
	// the handoff at second two. So a --human wait armed at a prompt resolves as
	// soon as the terminal is visibly moving again — output has appeared past the
	// prompt and the last line is no longer prompt-shaped. Completion stays armed
	// underneath for the cases this cannot see (a program that prints nothing
	// after the answer, or a command that had already finished).
	//
	// The prompt is judged without Classify's settle gate (see ClassifyPending).
	// A handoff wait is armed *because* the caller just found the question, and
	// the way it finds it — `wait --pattern`, which returns the instant the
	// prompt is printed — lands inside that gate every time. Requiring the
	// terminal to have been quiet first therefore left the watch unarmed for
	// precisely the flow the handoff exists for: the wait then had nothing to
	// resolve on but a note, and ran out its full deadline while the human
	// answered in the pane.
	if human && startStatus == core.StatusAwaitingInput {
		t.armAnswered()
	}
	return t, 0, false
}

// armAnswered starts watching for the handoff prompt to be answered, measured
// from the journal's current end. The signal is a line terminated after this
// point, so a watch armed late must take a fresh baseline rather than inherit
// one with output — and therefore a newline — already past it.
func (t *waitTarget) armAnswered() {
	t.watchAnswered = true
	t.answerScan = t.j.Size()
	t.answerSubmitted = false
}

// waitPollSpec is the set of conditions armed for this wait, shared by every
// target. Per-terminal state lives on waitTarget instead.
type waitPollSpec struct {
	patternRE *regexp.Regexp
	waitNote  bool
	human     bool
	waitIdle  bool
	idleFor   time.Duration
	stable    *stableSpec
	turn      bool
	// completionHeld: some target of this wait holds a completion it has not
	// yet accepted, so no target may answer from quiet this round.
	completionHeld bool
}

// scanCompletion reads the completion watch, keeping a completion it reports
// until pollWaitTarget hands it to the caller. Safe to call more than once a
// round: once a completion is kept, the watch is not read again.
func (t *waitTarget) scanCompletion() error {
	if t.completion == nil || t.completionHit != nil {
		return nil
	}
	res, hit, err := t.completion.Poll(t.j)
	if err != nil {
		return err
	}
	if hit {
		t.completionHit = &res
	}
	return nil
}

// completionHeld reports a completion the watch has seen but not yet accepted,
// and when it will be (see detect.CompletionWatcher.Held).
func (t *waitTarget) completionHeld() (time.Time, bool) {
	if t.completion == nil || t.completionHit != nil {
		return time.Time{}, false
	}
	return t.completion.Held()
}

// flushCompletion accepts a held completion at once, for a wait whose deadline
// has come. It reports whether there was one.
func (t *waitTarget) flushCompletion() bool {
	if _, held := t.completionHeld(); !held {
		return false
	}
	res, ok := t.completion.Flush()
	if ok {
		t.completionHit = &res
	}
	return ok
}

// completed takes the output and duration when we observe the mark. A
// gather records the end only when it actually returns these fields.
func (t *waitTarget) completed(reveal bool) output.Envelope {
	env := completionEnvelope(t.j, *t.completionHit, t.completionFrom, t.completionEcho,
		t.completionFull, t.completionStart, t.peekHint, reveal)
	env.CmdID = t.completionCmd // 0 when the wait subscribed to a command not yet started
	return env
}

// answerOwnCmd handles wait --done --cmd id once the terminal is armed. answered
// is true when the reply (or an error) has been emitted. It is false when id is
// the pending command: the caller then waits for it exactly as wait --done does.
// A command with a recorded cmd_end is answered from the journal alone; nothing
// is recorded, so a different pending command is neither consumed nor disturbed.
func (c *Ctx) answerOwnCmd(t *waitTarget, id int) (rc int, answered bool) {
	events, err := t.j.Events() // one snapshot: every decision below reads it
	if err != nil {
		return c.fail(output.CodeInternal, err.Error(), ""), true
	}
	rec, found, pending := journal.CmdState(events, id)
	if !found {
		return c.fail(output.CodeBadArgs, fmt.Sprintf("no command %d for terminal %q", id, t.name), "pairmux log "+t.name), true
	}
	logHint := fmt.Sprintf("pairmux log %s --cmd %d", t.name, id)
	if rec.End == nil {
		if pending {
			// The watch was armed a moment before this snapshot. When it is
			// not on this command, the command started in between (an id
			// asked for before its run had replied): waiting on would report
			// whatever the watch is on under this id.
			if t.completionCmd != id {
				again := fmt.Sprintf("pairmux wait %s --done --cmd %d", t.name, id)
				return c.fail(output.CodeBadArgs,
					fmt.Sprintf("command %d started while this wait was being set up; run it again", id), again), true
			}
			return 0, false
		}
		return c.fail(output.CodeBadArgs,
			fmt.Sprintf("command %d has no recorded result: a later command was started after it", id), logHint), true
	}
	// Answer from the journal only when the record is whole. A missing exit
	// code or end offset is never guessed: reading to the end of raw.log would
	// hand over the next command's output.
	if rec.End.ExitCode == nil || rec.End.Offset < rec.Start.Offset {
		return c.fail(output.CodeBadArgs, fmt.Sprintf("command %d has no usable recorded result", id), logHint), true
	}
	echo := rec.Start.Text
	if t.term.Mode == core.ModeSentinel {
		echo = shellhooks.SentinelPrefix(t.term.Meta.Shell) + echo + shellhooks.SentinelSuffix(t.term.Meta.Shell)
	}
	ec := *rec.End.ExitCode
	end := rec.End.Offset
	env := completionEnvelope(t.j, detect.RunResult{Outcome: detect.OutcomeDone, ExitCode: ec, MarkStart: end},
		rec.Start.Offset, echo, fmt.Sprintf("pairmux log %s --cmd %d", t.name, id), time.Time{}, t.peekHint, true)
	env.CmdID = id
	if d := rec.End.TS.Sub(rec.Start.TS).Milliseconds(); d >= 0 && !rec.Start.TS.IsZero() && !rec.End.TS.IsZero() {
		env.DurationMS = &d
	}
	return c.emit(c.waitResult(t, env)), true
}

// pollWaitTarget evaluates one tick of every armed condition against one
// terminal. done reports that the wait is over and env is its result; failed
// reports an error that must abort the whole wait with rc.
func (c *Ctx) pollWaitTarget(t *waitTarget, spec waitPollSpec) (env output.Envelope, done bool, rc int, failed bool) {
	// With --cmd the end of the command is the news, and its exit code says more
	// than a match in its last lines.
	// Nor is what follows its end searched: the prompt is not its output.
	_, ending := t.completionHeld()
	if spec.patternRE != nil && (!t.pattern.exact || t.completionHit == nil && !ending) {
		limit := int64(math.MaxInt64)
		if t.pattern.exact {
			limit = t.completion.ReadTo()
		}
		if hit, ok := t.pattern.poll(t.j, spec.patternRE, limit); ok {
			env := output.Envelope{Status: "pattern-found", Output: hit, Next: []string{t.peekHint}}
			if t.pattern.exact {
				env.After, env.CmdID = t.pattern.off, t.completionCmd
			}
			return env, true, 0, false
		}
	}
	if spec.turn && t.turn {
		if env, done := t.pollTurn(); done {
			return env, true, 0, false
		}
	}
	if spec.waitNote {
		if evs, err := t.j.Events(); err == nil {
			if note, ok := newNoteMatching(evs, t.baseEvents, t.noteRE); ok {
				t.baseEvents = len(evs) // consumed, whether it ends the wait or not
				if env, done := t.onNote(evs, note, spec.human); done {
					return env, true, 0, false
				}
			}
		}
	}
	if t.completion != nil {
		if err := t.scanCompletion(); err != nil {
			return output.Envelope{}, false, c.fail(output.CodeInternal, err.Error(), ""), true
		}
		if t.completionHit != nil {
			env := t.completed(!spec.human || t.approved != "")
			t.settleReply(&env)
			if t.approved != "" {
				env.Notes = append(env.Notes, t.approved)
			}
			return env, true, 0, false
		}
	}
	// A completion this wait has seen but not yet accepted settles within its
	// grace (detect.CompletionWatcher.Held). Every check below reads the
	// terminal's quiet — idle, a still screen, a prompt answered, a pane gone
	// — and the finished command is exactly what made it quiet, so none of
	// them may answer first: on a shell that writes a C the completion is
	// accepted in the poll that reads it and they never get the chance. Pattern
	// and note matches above are not inferred from quiet and keep their place.
	if _, held := t.completionHeld(); held || spec.completionHeld {
		return output.Envelope{}, false, 0, false
	}
	// A handoff need not have its prompt on screen when the wait is armed: an
	// agent may hand off while the command is still working its way to the
	// question, and a `--pattern` wait can hand back a line the terminal has not
	// finished being at yet. So the arming decision is re-taken every poll until
	// it is made — cheaply, from the wording alone; the discipline-only prompts
	// arm from the state check below, which computes the same verdict once a
	// second anyway. Without this a wait armed a moment too early watches for the
	// answer to a question it never saw, and can only time out.
	if spec.human && !t.watchAnswered {
		if _, prompting := detect.PromptPending(t.j); prompting {
			t.armAnswered()
		}
	}
	// Keystrokes echo into the journal one at a time, so "output appeared" on
	// its own reads a human halfway through typing as a human who has finished.
	// What separates the two is the newline their Enter produces — either echoed
	// by the tty or written by the program as it accepts the line — so the line
	// the prompt sat on must be terminated before any verdict is possible.
	if t.watchAnswered && !t.answerSubmitted {
		if size := t.j.Size(); size > t.answerScan {
			if data, err := t.j.ReadRange(t.answerScan, size); err == nil && len(data) > 0 {
				t.answerScan += int64(len(data))
				t.answerSubmitted = bytes.IndexByte(data, '\n') >= 0
			}
		}
	}
	if t.watchAnswered && t.answerSubmitted {
		if _, stillPrompting := detect.PromptPending(t.j); stillPrompting {
			// Either the prompt is still the last thing on screen, or the program
			// rejected the answer and asked again. Both mean the human is not done.
			t.answeredAt = time.Time{}
		} else {
			if t.answeredAt.IsZero() {
				t.answeredAt = time.Now()
			}
			// Hold the verdict briefly: a rejected answer echoes first and the
			// re-prompt lands a moment later, and reporting "moving again" in that
			// gap would send the agent back round the handoff for nothing.
			if time.Since(t.answeredAt) >= answeredSettle {
				return c.answeredEnvelope(t)
			}
		}
	}

	if spec.turn && t.turn && t.turnQuiet != nil {
		if env, done, rc, failed := c.pollTurnQuiet(t, time.Now()); done || failed {
			return env, done, rc, failed
		}
	} else if spec.stable != nil && t.stable != nil && !t.stableHeld() {
		if env, done, rc, failed := c.pollStable(t, spec.stable, time.Now()); done || failed {
			return env, done, rc, failed
		}
	}

	stateCheckDue := spec.waitIdle || time.Since(t.lastStateCheck) >= time.Second
	if stateCheckDue && journalQuiet(t.j, spec.idleFor) {
		t.lastStateCheck = time.Now()
		// Liveness can change while wait blocks. Refresh it only once output
		// is quiet, then distinguish true idle from a quiet running command,
		// an input prompt, or a pane that died during the wait.
		current, err := state.ResolveAt(c.Mux, c.StateDir, t.name)
		if err != nil {
			if errors.Is(err, state.ErrNotFound) {
				return t.deadResult(), true, 0, false
			}
			return output.Envelope{}, false, c.muxErr(err), true
		}
		status, prompt, terminal := terminalStatusAfterQuiet(t.j, current.Alive, t.term.Mode,
			current.Meta.Shell == "", spec.idleFor, t.term.Meta.Tty)
		if spec.human && !t.watchAnswered && status == core.StatusAwaitingInput {
			// A prompt only the terminal's own discipline can identify (echo off in
			// a locale the wording rules miss) is invisible to the check above.
			t.armAnswered()
		}
		// awaiting-input is the reason a handoff exists, never its outcome:
		// returning it to an agent that is already handing off only sends it
		// round the same loop. --human waits for the prompt to be answered.
		if handoffPrompt := spec.human && status == core.StatusAwaitingInput; terminal &&
			(spec.waitIdle || status == core.StatusDead) && !handoffPrompt {
			next := peekNext(t.name, status)
			if status == core.StatusAwaitingInput {
				next = awaitingNext(t.name, prompt)
			}
			body := ""
			switch status {
			case core.StatusAwaitingInput:
				body = prompt.Line
			case core.StatusDead:
				body = waitCurrentTail(t.j)
			}
			return output.Envelope{Status: string(status), Output: body, Next: next}, true, 0, false
		}
	}
	return output.Envelope{}, false, 0, false
}

// pollTurn checks the turn condition: the turn that answers the last send
// has ended, or the agent is stopped at a prompt of its own.
func (t *waitTarget) pollTurn() (output.Envelope, bool) {
	if !t.turn {
		return output.Envelope{}, false
	}
	// Hooks append to the index. Stat before reading so an event arriving
	// during this read is still noticed on the next tick.
	size, known := t.j.EventSize()
	if known && size == t.turnBytes {
		return output.Envelope{}, false
	}
	evs, err := t.j.Events()
	if err != nil {
		return output.Envelope{}, false
	}
	if known {
		t.turnBytes = size
	}
	if at, end, started, earlier, ok := unansweredTurnAt(evs); ok {
		return t.evalTurnEnd(at, end, started, earlier)
	}
	if ev, ok := blockedNow(evs); ok {
		t.passedEnd = nil
		t.passedProcs = nil
		t.turnOpen = false
		return blockedEnvelope(t, ev), true
	}
	if t.passedEnd != nil {
		// A newer turn started (or new input was sent) after a passed-over
		// end; clear it and restart the quiet clock for the new state.
		t.passedEnd = nil
		t.passedProcs = nil
		if t.stable != nil {
			t.stable = &stableState{}
		}
	}
	_, _, _, t.turnOpen = openTurn(evs)
	return output.Envelope{}, false
}

// evalTurnEnd decides whether an unanswered turn end completes the wait or is
// passed over because --until did not match its full final message.
func (t *waitTarget) evalTurnEnd(at int, end core.Event, started time.Time, earlier int) (output.Envelope, bool) {
	if end.Type == core.EvTurnQuiet {
		t.passedEnd = nil
		t.passedProcs = nil
		return turnQuietEnvelope(t, end, !started.IsZero()), true
	}
	if end.Reason != "" || t.untilRE == nil {
		t.passedEnd = nil
		t.passedProcs = nil
		return turnEndEnvelope(t, end, started, earlier), true
	}
	msg, _ := turnMessage(t.j.Dir, end)
	if t.untilRE.MatchString(msg) {
		t.passedEnd = nil
		t.passedProcs = nil
		env := turnEndEnvelope(t, end, started, earlier)
		env.Until = "matched"
		return env, true
	}
	if at != t.passedIdx {
		t.passedIdx = at
		t.passedCount++
		t.passedProcs = nil
		if t.stable != nil {
			t.stable = &stableState{}
		}
	}
	evCopy := end
	t.passedEnd = &evCopy
	t.passedStarted = started
	t.passedEarlier = earlier
	t.turnOpen = false
	return output.Envelope{}, false
}

// pollTurnQuiet watches the rendered screen of a hooked terminal in two
// mutually exclusive states: while a turn is open (to catch a missing stop
// hook), or while the latest event is a passed-over non-matching turn_end (to
// tell whether the agent is going on by itself or has stopped).
func (c *Ctx) pollTurnQuiet(t *waitTarget, now time.Time) (output.Envelope, bool, int, bool) {
	if t.turnQuiet == nil || t.stable == nil {
		return output.Envelope{}, false, 0, false
	}
	watchingOpen := t.turnOpen
	watchingPassed := !watchingOpen && t.passedEnd != nil
	if (!watchingOpen && !watchingPassed) || t.stableHeld() {
		if t.stable.tracker.Samples > 0 || !t.stable.next.IsZero() {
			t.stable = &stableState{}
		}
		return output.Envelope{}, false, 0, false
	}
	env, done, rc, failed := c.pollStable(t, t.turnQuiet, now)
	if !done || failed {
		return env, done, rc, failed
	}
	if env.Status != "stable" {
		return env, true, 0, false
	}
	if watchingPassed {
		env, settled := t.settleUnmatchedTurn()
		return env, settled, 0, false
	}
	env, settled := t.settleQuietTurn()
	return env, settled, 0, false
}

// settleUnmatchedTurn confirms no newer event arrived while sampling the
// screen, then returns the passed-over turn end with until="unmatched" without
// writing anything to the journal.
func (t *waitTarget) settleUnmatchedTurn() (output.Envelope, bool) {
	evs, err := t.j.Events()
	if err == nil {
		if at, end, started, earlier, ok := unansweredTurnAt(evs); ok {
			if at != t.passedIdx || end.Type != core.EvTurnEnd || end.Reason != "" {
				return t.evalTurnEnd(at, end, started, earlier)
			}
		} else {
			if ev, blocked := blockedNow(evs); blocked {
				t.passedEnd = nil
				t.passedProcs = nil
				return blockedEnvelope(t, ev), true
			}
			t.passedEnd = nil
			t.passedProcs = nil
			_, _, _, t.turnOpen = openTurn(evs)
			t.stable = &stableState{}
			return output.Envelope{}, false
		}
	}
	var since time.Time
	if err == nil {
		if idx := lastActionIndex(evs); idx >= 0 {
			since = evs[idx].TS
		}
	}
	if since.IsZero() {
		since = t.passedStarted
	}
	checked := false
	if !since.IsZero() && t.term.Pid > 0 {
		// Subtract one second: Linux /proc/stat boot time has 1s resolution.
		procs, ok := descendantsSince(t.term.Pid, since.Add(-time.Second))
		if ok {
			checked = true
			if len(procs) > 0 {
				t.passedProcs = procs
				t.stable = &stableState{}
				return output.Envelope{}, false
			}
			t.passedProcs = nil
		}
	}
	env := turnEndEnvelope(t, *t.passedEnd, t.passedStarted, t.passedEarlier)
	env.Until = "unmatched"
	var leads []string
	if checked {
		leads = []string{
			fmt.Sprintf("the final message does not match --until; the screen has been still for %s and nothing the agent started since your message is still running: the agent looks finished without writing what you asked for", timeoutArg(turnQuietWindow())),
		}
	} else {
		retryCmd := t.untilRetry
		if retryCmd == "" && t.untilRE != nil {
			retryCmd = untilRetryCmd([]string{t.name}, false, t.untilRE.String())
		}
		lead1 := fmt.Sprintf("the final message does not match --until and the screen has been still for %s since: the agent looks finished without writing what you asked for", timeoutArg(turnQuietWindow()))
		// The variable is named, not written as a shell prefix: the hint is read
		// in PowerShell too, where `NAME=value command` is not a command.
		lead2 := fmt.Sprintf("if it left a job running that prints nothing, set PAIRMUX_TURN_QUIET=5m in the environment and wait again: %s", retryCmd)
		leads = []string{lead1, lead2}
	}
	env.Next = append(leads, env.Next...)
	if env.RoutineNextCount > 0 {
		env.RoutineNextStart += len(leads)
	}
	return env, true
}

// settleQuietTurn re-checks the event log under the hook lock and records
// EvTurnQuiet if the turn is still open, returning the resulting envelope.
func (t *waitTarget) settleQuietTurn() (output.Envelope, bool) {
	release := hookLock(t.j.Dir)
	defer release()
	evs, err := t.j.Events()
	if err == nil {
		if at, end, started, earlier, ok := unansweredTurnAt(evs); ok {
			return t.evalTurnEnd(at, end, started, earlier)
		}
		if ev, ok := blockedNow(evs); ok {
			return blockedEnvelope(t, ev), true
		}
	}
	turn, tool, started, open := openTurn(evs)
	if !open {
		t.turnOpen = false
		t.stable = &stableState{}
		return output.Envelope{}, false
	}
	if tool == "" {
		tool = t.term.Meta.Agent
	}
	ev := core.Event{TS: time.Now().UTC(), Type: core.EvTurnQuiet, Tool: tool, Turn: turn, Offset: t.j.Size()}
	env := turnQuietEnvelope(t, ev, started)
	if err := t.j.AppendEvent(ev); err != nil {
		env.Next = append(env.Next, journalWarning(t.name, "quiet turn", err))
	}
	return env, true
}

// noteEnvelope renders the note condition firing. --human calls it "human-done"
// because that is what it has meant since handoffs existed; --note on its own
// reports what actually happened, which need not have been a human at all — a
// sub-agent's own stop hook leaves notes through the same command.
//
// A note that is a human's answer to an approval request reports the decision
// itself — approved or denied — with what to do about it.
func noteEnvelope(t *waitTarget, note core.Event, human bool) output.Envelope {
	e := noteReply(t, note, human)
	if note.Request != "" {
		e.Approval = &output.Approval{ID: note.Request}
	}
	return e
}

// noteReply is noteEnvelope without the request that a decision is about.
func noteReply(t *waitTarget, note core.Event, human bool) output.Envelope {
	switch note.Decision {
	case "approved":
		// A followed run ends as "done" instead (onNote); this is an approved
		// send, or a run whose start could not be found.
		next := []string{t.peekHint}
		if note.CmdID > 0 {
			next = append([]string{fmt.Sprintf("pairmux log %s --cmd %d", t.name, note.CmdID)}, next...)
		}
		return output.Envelope{Status: "approved", Output: note.Text, Next: next}
	case "denied":
		return output.Envelope{Status: "denied", Output: note.Text, Next: []string{
			"do NOT retry it or run it another way; change your approach, or ask the human what to do instead",
			t.peekHint,
		}}
	case "withdrawn":
		// An agent's deny: the human never decided. Say so, or the agent would
		// treat a peer's withdrawal as a human's refusal.
		return output.Envelope{Status: "withdrawn", Output: note.Text, Next: []string{
			"an agent withdrew the request before a human decided; nothing ran, and it was not refused by the human",
			"do NOT run it another way; if it is still needed, run it again to ask the human",
			t.peekHint,
		}}
	}
	status := "note"
	if human {
		status = "human-done"
	}
	return output.Envelope{Status: status, Output: note.Text, Next: []string{t.peekHint}}
}

// onNote decides what a note that satisfied the note condition does. Most end
// the wait (noteEnvelope). An approval of a held-back run does not: the
// command is now running in the terminal, and what the agent was blocked for
// is its result — so the wait follows it to completion and returns run's
// "done" shape, the decision note attached. Telling the agent to start a
// fresh wait --done instead would race the command: one that finishes in the
// seconds before that wait is armed is never seen by it.
func (t *waitTarget) onNote(evs []core.Event, note core.Event, human bool) (output.Envelope, bool) {
	if note.Decision != "approved" || note.CmdID <= 0 || t.term.Meta.Shell == "" {
		return noteEnvelope(t, note, human), true
	}
	var start *core.Event
	for i := range evs {
		if evs[i].Type == core.EvCmdStart && evs[i].CmdID == note.CmdID {
			start = &evs[i]
		}
	}
	if start == nil {
		return noteEnvelope(t, note, human), true
	}
	t.approved = note.Text
	t.completionFrom, t.completionEcho, t.completionStart = start.Offset, start.Text, start.TS
	t.completionCmd = note.CmdID
	if t.term.Mode == core.ModeSentinel {
		t.completionEcho = shellhooks.SentinelPrefix(t.term.Meta.Shell) + start.Text + shellhooks.SentinelSuffix(t.term.Meta.Shell)
	}
	t.completionFull = fmt.Sprintf("pairmux log %s --cmd %d", t.name, note.CmdID)
	t.completion = detect.NewCompletionWatcher(start.Offset, t.term.Mode, shellhooks.SentinelHasBoundary(t.term.Meta.Shell))
	t.completionHit = nil
	return output.Envelope{}, false
}

// retryFlags rebuilds the condition flags of the wait being retried, in the
// order the usage line lists them. Only conditions the caller actually asked for
// are reproduced — an unrequested --idle would arm a condition the original wait
// did not have. Pure: unit-tested directly.
func retryFlags(seen map[string]bool, idleS, patternS string, human, done, note, notify bool) []string {
	var flags []string
	if seen["idle"] {
		flags = append(flags, "--idle", idleS)
	}
	if seen["pattern"] {
		flags = append(flags, "--pattern", quoteToken(patternS))
	}
	if done {
		flags = append(flags, "--done")
	}
	if note {
		flags = append(flags, "--note")
	}
	if human {
		flags = append(flags, "--human")
	}
	// A hand-off that timed out means the human did not come: its retry
	// summons them, again or for the first time (see retryNote).
	if notify || human {
		flags = append(flags, "--notify")
	}
	return flags
}

// retryNote is the comment a hand-off retry carries when it adds --notify the
// first wait did not have, so the agent knows why its command changed. Pure:
// unit-tested directly.
func retryNote(human, notify bool) string {
	if human && !notify {
		return "   # --notify added: the human has not come, so this wait summons them"
	}
	return ""
}

// retryTimeout doubles the deadline that just expired, never dropping a handoff
// below the floor the skill requires of it. Pure: unit-tested directly.
func retryTimeout(timeout time.Duration, human bool) time.Duration {
	next := 2 * timeout
	if human && next < handoffRetryFloor {
		return handoffRetryFloor
	}
	return next
}

// waitRetryHint renders the retry as a runnable command. The names are one
// comma list, the form the usage line documents: it keeps them a single
// argument, so a reply to a wait on several paths rewrites every one of them
// back to its path (rewriteCommand), not only the first. Pure: unit-tested
// directly.
func waitRetryHint(names []string, flags []string, timeout time.Duration) string {
	parts := append([]string{"pairmux", "wait", strings.Join(names, ",")}, flags...)
	parts = append(parts, "--timeout", timeoutArg(timeout))
	return strings.Join(parts, " ")
}

// timeoutArg uses the largest exact unit for whole seconds, so the
// suggested command reads --timeout 5m or --timeout 90s. Keep fractions.
func timeoutArg(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	default:
		return d.String()
	}
}

// answeredEnvelope reports a handoff whose prompt has been answered: the
// terminal is moving again, which is the news the agent was blocked for. It
// re-resolves liveness because output stopping and the pane dying look
// identical from the journal, and it teaches --done — "running" is an
// invitation to keep following the command, not a dead end. Like every resolved
// handoff it carries no output (see completionEnvelope), except for a dead
// pane, where the agent needs the tail to work out what happened at all.
func (c *Ctx) answeredEnvelope(t *waitTarget) (output.Envelope, bool, int, bool) {
	alive := true
	if current, err := state.ResolveAt(c.Mux, c.StateDir, t.name); err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			return output.Envelope{}, false, c.muxErr(err), true
		}
		alive = false
	} else {
		alive = current.Alive
	}
	program := t.term.Meta.Shell == ""
	status := deriveTerminalStatus(t.j, alive, t.term.Mode, program)
	next := peekNext(t.name, status)
	body := ""
	switch status {
	case core.StatusRunning:
		// --done is the natural way to keep following the command, but a program
		// terminal emits no completion marks and wait rejects the flag outright:
		// offering it there would hand the agent a command that only errors. The
		// ssh/2FA handoff runs on exactly such a terminal, so this is not a rare
		// branch.
		follow := fmt.Sprintf("pairmux wait %s --done", t.name)
		if program {
			follow = fmt.Sprintf("pairmux wait %s --idle 800", t.name)
		}
		next = append([]string{follow}, next...)
	case core.StatusDead:
		body = waitCurrentTail(t.j)
	}
	return output.Envelope{Status: string(status), Output: body, Next: next}, true, 0, false
}

// completionEnvelope renders a command that finished while wait was blocked, or
// before it started without anyone having been told. It is run's "done" shape;
// the cmd_end record is the caller's (settleReported). started is the cmd_start
// timestamp when the command was still running at arm time — a --done
// subscriber that armed on an idle terminal, or on a completion already in the
// journal, has none, and reports no duration rather than a fabricated one.
//
// reveal is false for a --human handoff, which withholds the output entirely.
// The span this envelope would quote is exactly the span a human was summoned
// to type into: a program that echoes what it should not (or a secret prompt the
// heuristics never recognized) would put the credential straight into the
// agent's context — the one thing the handoff promises will not happen. The
// agent still gets the fact and the exit code, and peeks if it wants the output.
func completionEnvelope(j *journal.Journal, res detect.RunResult, from int64, echo, getFull string, started time.Time, peekHint string, reveal bool) output.Envelope {
	ec := res.ExitCode
	env := output.Envelope{Status: "done", ExitCode: &ec, Next: []string{peekHint}}
	if !started.IsZero() {
		ms := time.Since(started).Milliseconds()
		env.DurationMS = &ms
	}
	if !reveal {
		return env
	}
	body, omitted := shapedTail(j, from, res.MarkStart, echo, 20)
	env.Output = body
	if omitted > 0 {
		env.Truncated = &output.TruncInfo{OmittedLines: omitted, GetFull: getFull}
	}
	return env
}

// patternWatch looks for a pattern in what raw.log gains, reading each byte
// once however long the wait lasts.
type patternWatch struct {
	off    int64
	text   shape.Stream
	before []string // up to two complete lines before the next one

	// exact: the search may go on in another wait (--after), so off is known to
	// the line. Every line that matches is reported, and none of them twice.
	exact bool
	// skip: the line at off was reported while it was being written. What is
	// added to it is passed over, up to the next line or redraw.
	skip bool
	// echo is the command line, left out of the search, when off is where the
	// command was typed; "" once the line is past. lead holds the complete lines
	// that may be parts of it.
	echo string
	lead []string
}

// commandWatch searches the output of the command typed at from. after, when it
// is a position in that output, is where an earlier search stopped.
func commandWatch(j *journal.Journal, from int64, echo string, mode core.Mode, after int64) patternWatch {
	w := patternWatch{off: from, echo: echo, exact: true}
	if at, ok := detect.OutputStart(j, from); ok && mode == core.ModeHooks {
		w = patternWatch{off: at, exact: true}
	}
	if after > w.off {
		last, err := j.ReadRange(after-1, after)
		w = patternWatch{off: after, exact: true}
		w.skip = err == nil && len(last) == 1 && last[0] != '\n' && last[0] != '\r'
	}
	return w
}

// poll reads what is new, as far as limit, and returns the first line matching
// re, with up to two preceding lines of context. The line still being written
// counts as it reads now: a prompt or a progress line has no end of its own.
func (w *patternWatch) poll(j *journal.Journal, re *regexp.Regexp, limit int64) (string, bool) {
	size := min(j.Size(), limit)
	if size <= w.off {
		return "", false
	}
	r, err := j.OpenRange(w.off, size)
	if err != nil {
		return "", false
	}
	defer r.Close()
	if r.Len() == 0 {
		return "", false // raw.log went away or was replaced since Size
	}
	block := make([]byte, min(r.Len(), 1<<20))
	for {
		n, err := io.ReadFull(r, block)
		if hit, ok := w.take(block[:n], re); ok {
			return hit, true
		}
		if err != nil {
			break
		}
	}
	if w.echo != "" {
		return "", false // perhaps the command line, half written
	}
	hit, ok := w.match(w.text.Rest(), re, false)
	if ok && w.exact {
		w.off -= int64(w.text.Held()) // lines nobody has seen yet
	}
	return hit, ok
}

// searched is where another wait can go on with nothing missed, 0 when that is
// not known: the start of the line being written, which may yet match.
func (w *patternWatch) searched() int64 {
	if !w.exact || w.echo != "" {
		return 0
	}
	return w.off - int64(w.text.Pending())
}

// take reads one block. Where the place of a match matters, a block that has
// one is read again line by line; nearly all have none.
func (w *patternWatch) take(block []byte, re *regexp.Regexp) (string, bool) {
	if !w.exact {
		w.off += int64(len(block))
		return w.match(w.text.Add(block), re, true)
	}
	if w.skip {
		end := bytes.IndexAny(block, "\r\n") + 1
		if end == 0 {
			w.off += int64(len(block))
			return "", false
		}
		w.skip, w.off, block = false, w.off+int64(end), block[end:]
	}
	tried := false
	for len(block) > 0 {
		if w.echo == "" && !tried {
			saved, before := w.text.Clone(), slices.Clone(w.before)
			if _, ok := w.match(w.text.Add(block), re, true); !ok {
				w.off += int64(len(block))
				return "", false
			}
			w.text, w.before, tried = saved, before, true
		}
		n := bytes.IndexByte(block, '\n') + 1
		if n == 0 {
			n = len(block)
		}
		w.off += int64(n)
		if hit, ok := w.match(w.pastEcho(w.text.Add(block[:n])), re, true); ok {
			return hit, true
		}
		block = block[n:]
	}
	return "", false
}

// match looks for re in lines; complete lines become context for later ones. One
// newline can complete several lines (a \r that ends a shell's "no newline" mark,
// an escape sequence given up). The next search goes on after all of them, so an
// exact one returns every line of them that matches.
func (w *patternWatch) match(lines []string, re *regexp.Regexp, complete bool) (string, bool) {
	before := slices.Clone(w.before)
	var hit []string
	for _, line := range lines {
		if re.MatchString(line) {
			if hit == nil {
				hit = slices.Clone(before)
			}
			hit = append(hit, line)
			if !w.exact {
				break
			}
		}
		before = lastTwo(append(before, line))
	}
	if complete {
		w.before = before
	}
	return strings.Join(hit, "\n"), hit != nil
}

// maxEchoLines is over how many lines a terminal may have wrapped a command line.
const maxEchoLines = 6

// pastEcho drops the command line, as the terminal shows it, from the first lines
// after the command was typed, and the blank lines before it.
func (w *patternWatch) pastEcho(lines []string) []string {
	for i, line := range lines {
		if w.echo == "" {
			return lines[i:]
		}
		text := strings.TrimRight(line, " \t")
		if text == "" && len(w.lead) == 0 {
			continue
		}
		w.lead = append(w.lead, line)
		switch {
		case text != "" && (shape.DropEchoedCommand(strings.Join(w.lead, "\n"), w.echo) == "" ||
			len(w.lead) == 1 && shape.IsRedrawnEcho(line, w.echo, w.text.Redrawn())):
			// All of it, or the last part, which is what a line editor that
			// redraws a long line leaves.
			w.echo, w.lead = "", nil
		case text != "" && len(w.lead) < maxEchoLines && beginsEcho(text, w.echo, len(w.lead) == 1):
			// Perhaps one part of several.
		default:
			out := append(w.lead, lines[i+1:]...)
			w.echo, w.lead = "", nil
			return out
		}
	}
	return nil
}

// beginsEcho reports whether line may be a part of the command line that is not
// its last: behind the prompt the beginning, and then any.
func beginsEcho(line, echo string, first bool) bool {
	if !first {
		return strings.Contains(echo, line)
	}
	for k := len(echo) - 1; k > 0; k-- {
		if part := strings.TrimRight(echo[:k], " "); part != "" && strings.HasSuffix(line, part) {
			return true
		}
	}
	return false
}

func lastTwo(lines []string) []string { return lines[max(0, len(lines)-2):] }

// latestUnseenNote returns the text of the last unanswered note.
func latestUnseenNote(evs []core.Event) (string, bool) {
	ev, ok := latestUnseenNoteEvent(evs)
	return ev.Text, ok
}

// latestUnseenNoteEvent keeps the whole note so wait can follow an approval
// decision. A wait starting after several notes takes the last one.
func latestUnseenNoteEvent(evs []core.Event) (core.Event, bool) {
	return latestUnseenNoteMatching(evs, nil)
}

// latestUnseenNoteMatching passes over notes whose text does not match re. A
// nil re matches every note.
func latestUnseenNoteMatching(evs []core.Event, re *regexp.Regexp) (core.Event, bool) {
	last := lastActionIndex(evs)
	for i := len(evs) - 1; i > last; i-- {
		if evs[i].Type == core.EvNote && (re == nil || re.MatchString(evs[i].Text)) {
			return evs[i], true
		}
	}
	return core.Event{}, false
}

// newNote returns the text of the first EvNote recorded after the baseline
// event count. Pure: unit-tested directly.
func newNote(evs []core.Event, base int) (string, bool) {
	ev, ok := newNoteEvent(evs, base)
	return ev.Text, ok
}

// newNoteEvent is newNote returning the whole event. Pure: unit-tested
// directly.
func newNoteEvent(evs []core.Event, base int) (core.Event, bool) {
	return newNoteMatching(evs, base, nil)
}

// newNoteMatching passes over notes whose text does not match re. A nil re
// matches every note.
func newNoteMatching(evs []core.Event, base int, re *regexp.Regexp) (core.Event, bool) {
	if base < 0 {
		base = 0
	}
	if base > len(evs) {
		base = len(evs)
	}
	for _, ev := range evs[base:] {
		if ev.Type == core.EvNote && (re == nil || re.MatchString(ev.Text)) {
			return ev, true
		}
	}
	return core.Event{}, false
}

// journalQuiet reports whether raw.log has been untouched for at least idle.
// A missing raw.log counts as quiet — there is no activity at all.
func journalQuiet(j *journal.Journal, idle time.Duration) bool {
	mt, ok := j.LastModified()
	if !ok {
		return true
	}
	return time.Since(mt) >= idle
}

// terminalStatusAfterQuiet prevents output quiescence from masquerading as
// terminal idleness. It completes the wait only for actionable terminal
// states: true idle, awaiting input, or dead. A quiet running/unknown command
// keeps waiting and can time out without suggesting another run.
func terminalStatusAfterQuiet(j *journal.Journal, alive bool, mode core.Mode, program bool, idle time.Duration, tty string) (core.Status, detect.Prompt, bool) {
	if !journalQuiet(j, idle) {
		return core.StatusUnknown, detect.Prompt{}, false
	}
	status, prompt := detect.Classify(j, deriveTerminalStatus(j, alive, mode, program), mode, tty)
	switch status {
	case core.StatusIdle, core.StatusAwaitingInput, core.StatusDead:
		return status, prompt, true
	default:
		return status, prompt, false
	}
}

func waitCurrentTail(j *journal.Journal) string {
	raw, _, err := j.TailBytes(64 * 1024)
	if err != nil {
		return ""
	}
	body, _ := lastLines(cleanNoTrunc(raw, ""), 20)
	return body
}
