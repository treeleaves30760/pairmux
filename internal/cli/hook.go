package cli

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/flock"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// `pairmux hook <tool> <event>` is what the hooks new installs for an agent
// CLI run (see turns.go). It is not a command for a person or an agent to
// type: the CLI runs it, with its payload on stdin or as the last argument,
// in the environment of the terminal the agent lives in.
//
// It answers nothing. An agent CLI reads a hook's output and exit code as
// instructions — text on stdout becomes context for the model, a non-zero
// exit can block the turn — so whatever happens, hook prints nothing and
// exits 0. A hook that cannot do its job costs a wait its turn signal, never
// the agent its turn.

const hookUsage = "pairmux hook <claude|codex|agy> <event>   (run by an agent CLI's hooks, not by hand)"

// TerminalDirEnv is the state directory of the terminal a process runs in,
// which is where its hooks write.
const TerminalDirEnv = "PAIRMUX_TERMINAL_DIR"

// maxHookPayload bounds what a hook reads from stdin.
const maxHookPayload = 8 << 20

// hookStdin is where a hook reads its payload; a variable for tests.
var hookStdin = func() io.Reader {
	if isTerminal(os.Stdin) {
		return strings.NewReader("")
	}
	return os.Stdin
}

// hookSpawn starts a chained notify program without waiting for it.
var hookSpawn = func(argv []string) {
	cmd := exec.Command(argv[0], argv[1:]...)
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

func (c *Ctx) cmdHook(args []string) int {
	if len(args) < 2 {
		return 0
	}
	tool, event, rest := args[0], args[1], args[2:]
	// The terminal is the one the hook command names; a hook installed by an
	// older pairmux named none and meant the terminal it runs in.
	dir := os.Getenv(TerminalDirEnv)
	if len(rest) >= 2 && rest[0] == "--dir" {
		dir, rest = rest[1], rest[2:]
	}
	// Only a terminal's own state directory is written to. One that is gone
	// (pruned, or never a terminal's) gets nothing, not even a marker.
	if dir != "" {
		if _, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil {
			dir = ""
		}
	}
	switch tool {
	case agents.Claude:
		payload, _ := io.ReadAll(io.LimitReader(hookStdin(), maxHookPayload))
		if dir != "" {
			turnHook(dir, tool, agents.ReadClaude(event, payload))
		}
	case agents.Codex:
		if event != "notify" {
			payload, _ := io.ReadAll(io.LimitReader(hookStdin(), maxHookPayload))
			if dir != "" {
				turnHook(dir, tool, agents.ReadCodex(event, payload))
			}
			break
		}
		// notify [--then <JSON argv>] <payload>: Codex appends the payload.
		var then []string
		if len(rest) >= 2 && rest[0] == "--then" {
			_ = json.Unmarshal([]byte(rest[1]), &then)
			rest = rest[2:]
		}
		if len(rest) == 0 {
			return 0
		}
		payload := rest[len(rest)-1]
		if dir != "" {
			turnHook(dir, tool, agents.ReadCodexNotify([]byte(payload)))
		}
		// The notify program this run's override replaced gets the same
		// payload, as Codex would have given it.
		if len(then) > 0 && then[0] != "" {
			hookSpawn(append(then, payload))
		}
	case agents.Agy:
		payload, _ := io.ReadAll(io.LimitReader(hookStdin(), maxHookPayload))
		if dir != "" && event == "statusline" {
			agyStatusline(dir, payload)
		}
	}
	return 0
}

// turnHook keeps the marker while a permission prompt is outstanding. The
// hook that tells us a prompt was answered runs only while it is there.
func turnHook(dir, tool string, sig agents.Signal) {
	if sig.Kind == agents.None {
		return
	}
	// A CLI runs its hooks as separate processes, some of them without
	// waiting for one to finish before the next. The marker and the event
	// that goes with it are written as one step, or a prompt answered at
	// once could be recorded as blocked after it was recorded as resumed.
	release := hookLock(dir)
	defer release()
	j := &journal.Journal{Dir: dir}
	evs, _ := j.Events()
	if sig.Kind == agents.TurnEnd && sig.Turn != "" && turnEnded(evs, sig.Turn) {
		// Stop and notify name the same turn, and wait --turn may already
		// have closed it with turn_quiet. Checked before the marker is
		// touched: a late hook can arrive during the next prompt.
		return
	}
	marker := filepath.Join(dir, agents.BlockedMarker)
	switch sig.Kind {
	case agents.TurnBlocked:
		// A notification for the prompt the agent is still stopped at says
		// nothing new. What the events say decides, not the marker: a
		// driver that refused a prompt with a key left the marker behind,
		// and the next prompt is a new one.
		if _, blocked := blockedNow(evs); blocked && sig.Echo {
			return
		}
		_ = os.WriteFile(marker, nil, 0o600)
	default:
		err := os.Remove(marker)
		if sig.Reason == agents.Resumed && err != nil {
			return // not blocked (any more): nothing resumed
		}
	}
	_ = recordTurn(dir, tool, sig)
}

// turnEnded reports whether a turn_end for turn should be dropped: always when
// a turn_end for the same id is already recorded (duplicate stop/notify), and
// when a turn_quiet for the same id has already been followed by another driver
// action or turn start (so a late hook cannot answer a newer message). When
// nothing has followed turn_quiet yet, the late turn_end is recorded so the
// agent's real message supersedes the screen fallback.
func turnEnded(evs []core.Event, turn string) bool {
	movedOn := false
	for i := len(evs) - 1; i >= 0 && i >= len(evs)-turnEndLookback; i-- {
		switch evs[i].Type {
		case core.EvTurnEnd:
			if evs[i].Turn == turn {
				return true
			}
		case core.EvTurnQuiet:
			if evs[i].Turn == turn {
				return movedOn
			}
		case core.EvSent, core.EvCmdEnd, core.EvApproval, core.EvTurnStart:
			movedOn = true
		}
	}
	return false
}

// turnEndLookback is how many events back a turn's end is looked for.
const turnEndLookback = 400

// agyStateFile remembers, between two runs of agy's status-line command, the
// state pairmux last saw and how long the transcript was when the turn
// began: "<state> <transcript bytes>".
const agyStateFile = "agent.state"

// agyStatusline turns one status-line run into at most one turn event. agy
// runs the command on every change of the session's state; the event is the
// change, so the last state is kept in the terminal's directory.
func agyStatusline(dir string, payload []byte) {
	st := agents.ReadAgyStatus(payload)
	if st.State == "" {
		return
	}
	st.Transcript = agents.AgyTranscript(st.Transcript)
	statePath := filepath.Join(dir, agyStateFile)
	// agy starts the command again before the last run has ended: reading
	// the state and replacing it is one step, or two runs report one change.
	release := hookLock(dir)
	defer release()
	prev, from := "", int64(0)
	if b, err := os.ReadFile(statePath); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			prev = f[0]
		}
		if len(f) > 1 {
			from, _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	kind := agents.AgyTransition(prev, st.State)
	if st.State == prev {
		return
	}
	sig := agents.Signal{Kind: kind}
	if kind == agents.TurnStart && prev != agents.AgyBlocked {
		// Where this turn's transcript begins: its final message is looked
		// for after here.
		from = 0
		if fi, err := os.Stat(st.Transcript); err == nil {
			from = fi.Size()
		}
	}
	// The state is written before anything slow, so a second run that
	// overlaps this one sees the change already made and records nothing.
	replaceFile(statePath, []byte(st.State+" "+strconv.FormatInt(from, 10)+"\n"))
	release()
	switch kind {
	case agents.None:
		return
	case agents.TurnEnd:
		// The reply is written to the transcript as the turn ends; give a
		// late write a moment rather than report an empty turn.
		for try := 0; ; try++ {
			if sig.Message, _ = agents.AgyFinalMessage(agents.AgyTranscript(st.Transcript), from); sig.Message != "" || try >= 4 {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
	case agents.TurnBlocked:
		sig.Message = "agy is waiting for a tool confirmation"
	}
	_ = recordTurn(dir, agents.Agy, sig)
}

// hookLockWait bounds the wait for another run of the same terminal's hook.
const hookLockWait = 2 * time.Second

// hookLock gives one run of a terminal's hook the terminal's state to
// itself. A lock that cannot be had in time is gone without: a late turn
// signal is worth more than none. release may be called more than once.
func hookLock(dir string) (release func()) {
	f, err := os.OpenFile(filepath.Join(dir, "agent.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return func() {}
	}
	deadline := time.Now().Add(hookLockWait)
	for flock.TryLock(f, true) != nil {
		if !time.Now().Before(deadline) {
			f.Close()
			return func() {}
		}
		time.Sleep(10 * time.Millisecond)
	}
	done := false
	return func() {
		if !done {
			done = true
			_ = flock.Unlock(f)
			_ = f.Close()
		}
	}
}

// replaceFile puts body at path in one step, so a reader sees the old file
// or the new one and never a half of either.
func replaceFile(path string, body []byte) {
	tmp := path + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}
