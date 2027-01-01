// Package core holds pairmux's shared primitive types and constants.
// This file is architect-owned: implementing agents import it, never edit it.
package core

import "time"

const (
	SessionName   = "pairmux"
	DefaultSocket = "pairmux"
	PaneOptName   = "@pairmux_name"
	SchemaID      = "pairmux.v1"
)

// SentinelSuffix is appended to run commands in sentinel mode. The shell substitutes the
// exit code; the resulting OSC sequence reaches the journal via pipe-pane but renders as
// nothing on screen (verified in P0 spike).
const SentinelSuffix = `; printf '\033]7779;p;%d\007' $?`

// SentinelBoundary is printed as plain text right after the sentinel OSC by the
// Windows shells' suffixes. ConPTY writes a pass-through OSC out at the start of
// the render frame it arrived in, ahead of that frame's text, so on Windows the
// sentinel can precede the very output it reports on; text, this boundary
// included, keeps its order, so the boundary marks where the output truly ends.
// Three ZERO WIDTH SPACEs: invisible, zero cells wide, and unlikely in output.
const SentinelBoundary = "\u200b\u200b\u200b"

type Mode string

const (
	ModeHooks    Mode = "hooks"
	ModeSentinel Mode = "sentinel"
)

type Status string

const (
	StatusIdle    Status = "idle"
	StatusRunning Status = "running"
	StatusDead    Status = "dead"
	StatusUnknown Status = "unknown"
	// StatusAwaitingInput refines StatusRunning: the pending command has gone
	// quiet and its last line looks like an interactive prompt (P2).
	StatusAwaitingInput Status = "awaiting-input"
)

type EventType string

const (
	EvCreated  EventType = "created"
	EvCmdStart EventType = "cmd_start"
	EvCmdEnd   EventType = "cmd_end"
	EvNote     EventType = "note"
	// EvSent records that input was delivered to a terminal with `send`. It
	// carries no content — what was typed may be a credential, and the event
	// log outlives the screen. Its only job is to mark the moment the agent
	// acted, which is what tells a later wait that the note it was answering
	// has been dealt with.
	EvSent EventType = "sent"
	// EvApproval records that an approval policy rule held a command back for
	// a human's decision instead of sending it (Text says which). Like EvSent
	// it marks the agent acting: the notes delivered with that reply are seen.
	// The later decision note is what wakes the waiting agent.
	EvApproval EventType = "approval"
	// EvAuthorization records an approval, denial or withdrawal before the
	// pending request is cleared. It does not wake wait. The later EvNote
	// reports the decision after clearing and, for approval, delivery.
	EvAuthorization EventType = "authorization"
	// EvTurnStart, EvTurnEnd and EvTurnBlocked are what a coding agent's own
	// CLI says about its turns, through the hooks new installs for the run
	// (pairmux hook): the agent took a prompt, finished answering it, or
	// stopped to ask for a permission. Tool names the CLI. A turn end carries
	// the start of the agent's final message in Text and, in File, the file
	// in the terminal's directory holding all of it; Reason says why a turn
	// ended when it did not simply finish. A blocked turn carries the CLI's
	// own wording of what it asks.
	//
	// EvTurnQuiet is recorded by wait --turn when a terminal with active hooks
	// had an open turn whose rendered screen held still without the CLI
	// reporting its end. It closes the turn so state returns to idle and the
	// next message is accepted, without claiming to have the agent's message.
	EvTurnStart   EventType = "turn_start"
	EvTurnEnd     EventType = "turn_end"
	EvTurnBlocked EventType = "turn_blocked"
	EvTurnQuiet   EventType = "turn_quiet"
)

// Event is one line of index.jsonl.
type Event struct {
	TS       time.Time `json:"ts"`
	Type     EventType `json:"type"`
	CmdID    int       `json:"cmd_id,omitempty"`
	Offset   int64     `json:"offset,omitempty"` // byte offset into raw.log
	ExitCode *int      `json:"exit_code,omitempty"`
	Text     string    `json:"text,omitempty"` // command line, or note body
	// Decision is "approved", "denied" or "withdrawn" on EvAuthorization
	// and the corresponding EvNote. Empty on other events.
	Decision string `json:"decision,omitempty"`
	// Request is the id of the approval request that a decision's note is about.
	Request string `json:"request,omitempty"`
	// Tool, Turn, File and Reason belong to the turn events (see EvTurnEnd):
	// the agent CLI that reported, its own id of the turn when it gives one,
	// the file holding the whole final message, and why the turn ended
	// ("error", "interrupted") when it did not complete.
	Tool   string `json:"tool,omitempty"`
	Turn   string `json:"turn,omitempty"`
	File   string `json:"file,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Meta is meta.json for one terminal.
type Meta struct {
	Name   string `json:"name"`
	PaneID string `json:"pane_id"`
	// Tty is the pane's terminal device, recorded once at creation because it
	// never changes for the life of a pane. Prompt classification reads its line
	// discipline; keeping it here means that costs no tmux call per poll, which
	// matters when several agents watch one terminal. Empty for terminals
	// created before this was recorded — classification then uses wording alone.
	Tty       string    `json:"tty,omitempty"`
	Shell     string    `json:"shell"`
	Mode      Mode      `json:"mode"`
	Socket    string    `json:"socket"`
	CreatedAt time.Time `json:"created_at"`
	// Cwd is the absolute directory the terminal was created in (new --cwd, else
	// the creating process's). Off-desk notifications name its basename as the
	// project. Empty for terminals created before it was recorded.
	Cwd string `json:"cwd,omitempty"`
	// NoLog marks a terminal created with new --no-log: its output is never
	// written to disk, so commands that read the output history (peek's
	// tail, log, wait --pattern/--idle) have nothing to read and say so.
	NoLog bool `json:"no_log,omitempty"`
	// Agent names the coding agent CLI the terminal was started on (claude,
	// codex, agy) when new recognised its program, and AgentHooks whether
	// that run reports its turns to pairmux: "active", or "none" when no
	// hooks could be installed for it. Both empty for any other terminal.
	Agent      string `json:"agent,omitempty"`
	AgentHooks string `json:"agent_hooks,omitempty"`
	// AgentStarts distinguishes hooks that report starts and prompts from
	// Codex's notify alone. Older terminals lack it even for Claude and agy.
	AgentStarts bool `json:"agent_starts,omitempty"`
}
