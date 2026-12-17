package agents

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Kind is what a hook payload says about the agent's turn.
type Kind int

const (
	// None: nothing a coordinator acts on (an idle reminder, a turn that is
	// not the agent's own).
	None Kind = iota
	TurnStart
	TurnEnd
	TurnBlocked
)

// Signal is one hook payload, read.
type Signal struct {
	Kind Kind
	// Message is the agent's final message at a turn end, or the CLI's
	// wording of what it asks at a blocked turn.
	Message string
	// Turn is the CLI's own id of the turn, when it gives one.
	Turn string
	// Reason says why a turn ended when it did not complete ("error" or
	// "interrupted"), or that the agent went on after a prompt ("resumed").
	Reason string
	// Echo marks a blocked turn told by a channel that can repeat a prompt
	// another hook already reported (Claude Code's notification, seconds
	// after its PermissionRequest). While the agent is still stopped at
	// that prompt, an echo is not a second one.
	Echo bool
}

// Resumed is the Reason of a turn start that is not a new turn: the agent
// was stopped at a prompt, and went on.
const Resumed = "resumed"

func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func object(payload []byte) map[string]any {
	var m map[string]any
	if json.Unmarshal(bytes.TrimSpace(payload), &m) != nil {
		return nil
	}
	return m
}

// ReadClaude reads the payload Claude Code gives a hook on stdin. event is
// the hook event the command line was registered for, which is trusted over
// the payload's own hook_event_name only when that is absent.
func ReadClaude(event string, payload []byte) Signal {
	m := object(payload)
	if m == nil {
		m = map[string]any{}
	}
	if name := str(m, "hook_event_name"); name != "" {
		event = name
	}
	switch event {
	case "UserPromptSubmit":
		return Signal{Kind: TurnStart}
	case "PostToolUse", "PostToolUseFailure":
		// Only run while the blocked marker stands (see resumeCommand): a
		// tool call that finished is the prompt having been answered.
		return Signal{Kind: TurnStart, Reason: Resumed}
	case "Stop":
		return Signal{Kind: TurnEnd, Message: str(m, "last_assistant_message")}
	case "StopFailure":
		return Signal{Kind: TurnEnd, Reason: "error",
			Message: str(m, "error_message", "error", "message", "reason", "last_assistant_message")}
	case "PermissionRequest":
		// What is asked for is the most a driver can be told: the tool, and
		// the command or file it wants.
		input, _ := m["tool_input"].(map[string]any)
		msg := str(m, "tool_name")
		if what := str(input, "command", "file_path", "url", "description"); what != "" {
			msg = strings.TrimSpace(msg + ": " + what)
		}
		if msg == "" {
			msg = "Claude Code asks for permission"
		}
		return Signal{Kind: TurnBlocked, Message: msg}
	case "Notification":
		// permission_prompt: a tool call waits for a decision.
		// elicitation_dialog: an MCP server asks the user a question.
		// Everything else (idle_prompt, auth_success) is not a blocked turn.
		kind := str(m, "notification_type")
		msg := str(m, "message")
		if kind == "permission_prompt" || kind == "elicitation_dialog" ||
			(kind == "" && strings.Contains(strings.ToLower(msg), "permission")) {
			return Signal{Kind: TurnBlocked, Message: msg, Echo: true}
		}
	}
	return Signal{}
}

// ReadCodex reads a native hook's stdin. Only the permission request and
// final answer belong in the journal, never the prompt or a tool's output.
func ReadCodex(event string, payload []byte) Signal {
	m := object(payload)
	if m == nil {
		return Signal{}
	}
	turn := str(m, "turn_id")
	switch event {
	case "user_prompt_submit":
		return Signal{Kind: TurnStart, Turn: turn}
	case "permission_request":
		input, _ := m["tool_input"].(map[string]any)
		return Signal{Kind: TurnBlocked, Turn: turn, Message: str(input, "description", "command")}
	case "post_tool_use":
		return Signal{Kind: TurnStart, Turn: turn, Reason: Resumed}
	case "stop":
		return codexTurnEnd(turn, str(m, "last_assistant_message"))
	case "interrupt":
		return Signal{Kind: TurnEnd, Turn: turn, Reason: "interrupted"}
	}
	return Signal{}
}

// ReadCodexNotify reads the JSON Codex passes its notify program as the last
// argument. Codex reports every completed turn of the session, and one of
// them is not the agent's: the turn that names the thread, whose "final
// message" is a title in a JSON object. It can arrive before the first real
// turn ends, so it is told apart by its shape, never by its order.
func ReadCodexNotify(payload []byte) Signal {
	m := object(payload)
	if m == nil || str(m, "type") != "agent-turn-complete" {
		return Signal{}
	}
	return codexTurnEnd(str(m, "turn-id"), str(m, "last-assistant-message"))
}

func codexTurnEnd(turn, msg string) Signal {
	if isTitleTurn(msg) {
		return Signal{}
	}
	return Signal{Kind: TurnEnd, Message: msg, Turn: turn}
}

func isTitleTurn(msg string) bool {
	t := strings.TrimSpace(msg)
	if !strings.HasPrefix(t, "{") {
		return false
	}
	var o map[string]any
	if json.Unmarshal([]byte(t), &o) != nil || len(o) != 1 {
		return false
	}
	_, ok := o["title"].(string)
	return ok
}

// Agy states, as pairmux keeps them between two status-line runs.
const (
	AgyIdle    = "idle"
	AgyWorking = "working"
	AgyBlocked = "blocked"
)

// AgyStatus is what one status-line payload says.
type AgyStatus struct {
	// State is AgyIdle, AgyWorking or AgyBlocked; "" when the payload says
	// nothing about the agent's turn (still signing in).
	State string
	// Transcript is the session's transcript file.
	Transcript string
}

// ReadAgyStatus reads the session state agy gives its status-line command.
func ReadAgyStatus(payload []byte) AgyStatus {
	m := object(payload)
	if m == nil {
		return AgyStatus{}
	}
	st := AgyStatus{Transcript: str(m, "transcript_path")}
	if pending, _ := m["tool_confirmation_pending"].(bool); pending {
		st.State = AgyBlocked
		return st
	}
	switch s := str(m, "agent_state"); s {
	case "", "authenticating", "initializing", "starting":
	case "idle":
		st.State = AgyIdle
	case "waiting_for_confirmation", "awaiting_confirmation", "blocked":
		st.State = AgyBlocked
	default:
		st.State = AgyWorking
	}
	return st
}

// AgyTransition is the signal a change of agy's state amounts to; prev is
// the state pairmux last saw ("" before the first).
func AgyTransition(prev, cur string) Kind {
	switch {
	case cur == "" || cur == prev:
		return None
	case cur == AgyBlocked:
		return TurnBlocked
	case cur == AgyWorking:
		return TurnStart
	case cur == AgyIdle && (prev == AgyWorking || prev == AgyBlocked):
		return TurnEnd
	}
	return None
}

// AgyTranscript returns the transcript file a status-line payload names. agy
// 1.5.32 names it under ~/.gemini/antigravity/, where the desktop app keeps
// its sessions, while the CLI writes its own under ~/.gemini/antigravity-cli/:
// when the path given is not there, the CLI's is tried.
func AgyTranscript(path string) string {
	if path == "" {
		return ""
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	const app, cli = "/.gemini/antigravity/", "/.gemini/antigravity-cli/"
	slashed := filepath.ToSlash(path)
	if i := strings.LastIndex(slashed, app); i >= 0 {
		alt := filepath.FromSlash(slashed[:i] + cli + slashed[i+len(app):])
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
	}
	return path
}

// agyTranscriptTail bounds how much of a transcript is read for the final
// message: the last response is at its end.
const agyTranscriptTail = 1 << 20

// AgyFinalMessage returns the text of the last model response in an agy
// transcript written at or after byte offset from, and the transcript's
// size. A transcript line is a JSON object; the agent's replies are the ones
// with type PLANNER_RESPONSE and source MODEL.
func AgyFinalMessage(path string, from int64) (msg string, size int64) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", 0
	}
	size = fi.Size()
	if from < 0 || from > size {
		from = 0
	}
	start := from
	if size-start > agyTranscriptTail {
		start = size - agyTranscriptTail
	}
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return "", size
	}
	lines := bytes.Split(buf, []byte{'\n'})
	if start > from && len(lines) > 0 {
		lines = lines[1:] // the tail began inside a line
	}
	for i := len(lines) - 1; i >= 0; i-- {
		m := object(lines[i])
		if m == nil || str(m, "type") != "PLANNER_RESPONSE" || str(m, "source") != "MODEL" {
			continue
		}
		text := str(m, "content")
		if strings.TrimSpace(text) == "" {
			continue
		}
		if listed(m, "truncated_fields", "content") {
			if full := agyFullContent(path, m["step_index"]); full != "" {
				return full, size
			}
		}
		return text, size
	}
	return "", size
}

// agyFullContent returns the untruncated text of the model response at the
// given step. agy cuts the middle out of a long message in transcript.jsonl
// (the record then lists "content" in truncated_fields) and keeps the whole
// of it in transcript_full.jsonl beside it, one record per step in both.
func agyFullContent(transcript string, step any) string {
	if step == nil {
		return ""
	}
	f, err := os.Open(filepath.Join(filepath.Dir(transcript), "transcript_full.jsonl"))
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	start := max(fi.Size()-8*agyTranscriptTail, 0)
	buf := make([]byte, fi.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return ""
	}
	lines := bytes.Split(buf, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		m := object(lines[i])
		if m == nil || m["step_index"] != step || str(m, "type") != "PLANNER_RESPONSE" || str(m, "source") != "MODEL" {
			continue
		}
		return str(m, "content")
	}
	return ""
}

// listed reports whether the array at key holds the string want.
func listed(m map[string]any, key, want string) bool {
	items, _ := m[key].([]any)
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
