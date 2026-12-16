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
	switch tool {
	case agents.Claude:
		payload, _ := io.ReadAll(io.LimitReader(hookStdin(), maxHookPayload))
		if dir != "" {
			claudeHook(dir, agents.ReadClaude(event, payload))
		}
	case agents.Codex:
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
		if dir != "" && event == "notify" {
			_ = recordTurn(dir, tool, agents.ReadCodexNotify([]byte(payload)))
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

// claudeHook records one Claude Code hook signal, and keeps the marker that
// says the agent is stopped at a permission prompt: set when Claude Code
// reports the prompt, cleared by whatever it reports next. The hooks that
// tell a prompt was answered run only while the marker is there.
func claudeHook(dir string, sig agents.Signal) {
	marker := filepath.Join(dir, agents.BlockedMarker)
	switch sig.Kind {
	case agents.None:
		return
	case agents.TurnBlocked:
		_ = os.WriteFile(marker, nil, 0o600)
	default:
		err := os.Remove(marker)
		if sig.Reason == agents.Resumed && err != nil {
			return // not blocked (any more): nothing resumed
		}
	}
	_ = recordTurn(dir, agents.Claude, sig)
}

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
	_ = os.WriteFile(statePath, []byte(st.State+" "+strconv.FormatInt(from, 10)+"\n"), 0o600)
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
