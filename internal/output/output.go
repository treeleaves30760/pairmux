// Package output defines the pairmux.v1 response envelope and the two emitters
// (machine JSON and a human-readable block) every command replies through.
//
// The envelope is the single contract between pairmux and the agent driving it,
// so both shapes are deliberately terse and actionable: the JSON is one line an
// agent can parse, and every hint — in Next and in an error's Hint — is a
// concrete runnable command or one short imperative sentence, never prose.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// Error codes carried in ErrInfo.Code. These are the stable strings agents match on.
const (
	CodeNoTerminal = "E_NO_TERMINAL"
	CodeExists     = "E_EXISTS"
	CodeBusy       = "E_BUSY"
	CodeDead       = "E_DEAD"
	CodeBadArgs    = "E_BAD_ARGS"
	CodeTmux       = "E_TMUX"
	CodeUpdate     = "E_UPDATE"
	CodeInternal   = "E_INTERNAL"
	// CodeScope: the caller runs inside a pairmux terminal and addressed an
	// endpoint above or beside its own layer (see PAIRMUX_SCOPE).
	CodeScope = "E_SCOPE"
	// CodePolicy: the approval policy refused the command (a deny rule), or
	// could not be read or parsed — in which case nothing runs until it is
	// fixed (fail closed).
	CodePolicy = "E_POLICY"
	// CodeSetup: pairmux setup could not complete a step it planned (an agent
	// CLI failed, a config file could not be written). The output lists what
	// was done.
	CodeSetup = "E_SETUP"
	// CodeHumanOnly: a command reserved for a person was run from an agent
	// context (a pairmux terminal's scope or name, or an agent CLI's marker
	// variable is set). A guardrail for cooperative agents, not a boundary.
	CodeHumanOnly = "E_HUMAN_ONLY"
)

// Approval describes a command an approval policy rule matched: the request
// waiting for a human (run/send status pending-approval, an ls row, approve and
// deny replies), or what policy check found.
type Approval struct {
	ID          string `json:"id,omitempty"`
	Kind        string `json:"kind,omitempty"`    // run or send
	Command     string `json:"command,omitempty"` // held text or readable rendering of --hex
	Action      string `json:"action,omitempty"`  // ask, deny or allow
	Rule        string `json:"rule,omitempty"`    // the matching regexp as written
	Reason      string `json:"reason,omitempty"`
	Source      string `json:"source,omitempty"` // policy file:line
	RequestedAt string `json:"requested_at,omitempty"`
	Requester   string `json:"requester,omitempty"`
	// Input is a quoted preview of a held send, including submit bytes,
	// ordered keys and any final --enter. Command keeps its original value.
	Input   string   `json:"input,omitempty"`
	Keys    []string `json:"keys,omitempty"`
	Enter   bool     `json:"enter,omitempty"`
	Submits bool     `json:"submits,omitempty"`
	// CmdID is the command number an approved run was started as (approve).
	CmdID int `json:"cmd_id,omitempty"`
}

// Display returns what the approver will send or run.
func (a *Approval) Display() string {
	if a.Input != "" {
		return ApprovalPreview(a.Input)
	}
	return ApprovalPreview(a.Command)
}

// AgentInfo describes the coding agent a terminal was started on (new
// recognised claude, codex or agy in its argv).
type AgentInfo struct {
	// Tool is the agent CLI: claude, codex or agy.
	Tool string `json:"tool"`
	// Hooks is active when this run reports its turns to pairmux (wait
	// --turn and ask then end on the agent's own word), none when it does
	// not and they fall back to the screen holding still.
	Hooks string `json:"hooks"`
	// State is working, idle or blocked (waiting for a permission), from
	// what the agent's CLI last said; omitted before it has said anything,
	// without hooks, and for a dead terminal.
	State string `json:"state,omitempty"`
}

// Label is the agent as one word group for a listing: "claude working",
// "codex" before it has reported, "agy, no hooks".
func (a *AgentInfo) Label() string {
	switch {
	case a.State != "":
		return a.Tool + " " + a.State
	case a.Hooks != "active":
		return a.Tool + ", no hooks"
	}
	return a.Tool
}

// TruncInfo describes an output that Render truncated and how to fetch the rest.
type TruncInfo struct {
	OmittedLines int    `json:"omitted_lines"`
	OmittedBytes int64  `json:"omitted_bytes,omitempty"`
	GetFull      string `json:"get_full"`
}

// TerminalRow is one row of the `ls` listing. The JSON tags keep the listing in
// the same snake_case shape as the rest of the envelope.
type TerminalRow struct {
	Name         string `json:"name"`
	Status       string `json:"status"`
	Mode         string `json:"mode"`
	CurrentCmd   string `json:"current_cmd,omitempty"`
	LockHolder   int    `json:"lock_holder,omitempty"`   // pid holding the write lock
	Notes        int    `json:"notes,omitempty"`         // count of unseen human notes
	LastActivity string `json:"last_activity,omitempty"` // RFC3339 or ""
	ChildSocket  string `json:"child_socket,omitempty"`  // endpoint of this terminal's own nested layer, when it has one
	// Path addresses the terminal from the listing's endpoint ("worker/tests");
	// set by ls --tree, where rows from several layers share one listing.
	Path string `json:"path,omitempty"`
	// Approval is the request waiting for a human on this terminal, if any.
	Approval *Approval `json:"approval,omitempty"`
	// Pid is the terminal's program while it runs, and Cols x Rows its size
	// (omitted when the backend does not say). Exit is how the program ended,
	// once it has (omitted when that was not recorded).
	Pid  int        `json:"pid,omitempty"`
	Cols int        `json:"cols,omitempty"`
	Rows int        `json:"rows,omitempty"`
	Exit *core.Exit `json:"exit,omitempty"`
	// Held: a live terminal created with new --hold-output whose output is
	// still held (omitted otherwise).
	Held bool `json:"held,omitempty"`
	// Agent is the coding agent the terminal was started on, if any.
	Agent *AgentInfo `json:"agent,omitempty"`
}

// EventsSchemaID names the line format of `pairmux events`. It is versioned
// apart from the pairmux.v1 envelope because it is a stream, not a reply.
const EventsSchemaID = "pairmux.events.v1"

// Event is one fleet change: a line of `pairmux events`, or an entry of an
// envelope's events (events --wait).
type Event struct {
	Schema string `json:"schema,omitempty"`
	Seq    int    `json:"seq,omitempty"`
	TS     string `json:"ts"`
	// Type is snapshot (the whole fleet, the stream's first line unless
	// --no-snapshot), added, removed, changed, or end (the stream's last line
	// when it stops on --max, --timeout or --exit-with-parent).
	Type string `json:"type"`
	// Path addresses the terminal from the listing's endpoint; empty for
	// snapshot and end.
	Path string `json:"path,omitempty"`
	// Terminal is the row as ls --tree --json shows it (absent for removed).
	Terminal *TerminalRow `json:"terminal,omitempty"`
	// Terminals is the full listing, on snapshot only.
	Terminals []TerminalRow `json:"terminals,omitempty"`
	// Changes names the fields that changed, on changed only: status,
	// current_cmd, lock_holder, notes, child_socket, mode, approval, agent.
	Changes []string `json:"changes,omitempty"`
	// From is the previous status, on changed when status is among Changes.
	From string `json:"from,omitempty"`
	// Reason says why the stream ended, on end only: max, timeout, or
	// parent-exited (--exit-with-parent saw the process that started it exit).
	Reason string `json:"reason,omitempty"`
}

// ExportInfo describes a file written by `pairmux export`.
type ExportInfo struct {
	Path   string `json:"path"` // "-" for stdout
	Format string `json:"format"`
	Bytes  int64  `json:"bytes"`
	// Timing says where the replay's times come from: recorded (the built-in
	// backend's raw.timing), reconstructed (estimated between journal events)
	// or mixed.
	Timing     string `json:"timing"`
	DurationMS int64  `json:"duration_ms"`
	Events     int    `json:"events,omitempty"` // cast events
	Frames     int    `json:"frames,omitempty"` // HTML screen frames
	Markers    int    `json:"markers,omitempty"`
	FromOffset int64  `json:"from_offset"`
	ToOffset   int64  `json:"to_offset"`
	// Redacted is false only for --no-redact. Masked counts matches per rule;
	// DroppedSequences counts escape sequences and strings removed (OSC, DCS,
	// device queries), which happens even without redaction.
	Redacted         bool           `json:"redacted"`
	Masked           map[string]int `json:"masked,omitempty"`
	DroppedSequences int            `json:"dropped_sequences,omitempty"`
}

// Delivery is one outcome of summoning the human (wait --notify, notify
// test): the desktop notification, or one off-desk target. Target never
// carries a credential — an off-desk target is its kind plus scheme and host
// ("ntfy https://ntfy.sh"), a command hook just "cmd".
type Delivery struct {
	Target string `json:"target"`
	// Status is sent, failed, skipped (rate-limited), or cancelled (the wait
	// ended before the delivery finished, so the human was no longer needed).
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// ErrInfo is the error detail for a failed command.
type ErrInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// ServerLogs lists existing built-in server logs for doctor's endpoint.
type ServerLogs struct {
	Current  string `json:"current,omitempty"`
	Previous string `json:"previous,omitempty"`
}

// Check is one of doctor's probes.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Envelope is the pairmux.v1 response. Schema and OK are always present; every
// other field is omitted when empty. Next is always populated for non-final
// states and for errors so an agent always has a concrete next step.
type Envelope struct {
	Schema   string `json:"schema"`
	OK       bool   `json:"ok"`
	Status   string `json:"status,omitempty"`
	Terminal string `json:"terminal,omitempty"`
	Mode     string `json:"mode,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
	// CmdID is the command number a reply is about (run, wait --done, log
	// --cmd, and the E_BUSY refusal naming the command that holds the
	// terminal). Numbers start at 1 and are per terminal.
	CmdID int `json:"cmd_id,omitempty"`
	// After is where in the terminal's output a wait --cmd --pattern stopped
	// reading: wait --after takes it to go on from there.
	After      int64         `json:"after,omitempty"`
	DurationMS *int64        `json:"duration_ms,omitempty"`
	Output     string        `json:"output,omitempty"`
	Truncated  *TruncInfo    `json:"truncated,omitempty"`
	Terminals  []TerminalRow `json:"terminals,omitempty"`
	Results    Results       `json:"results,omitempty"`  // wait --all and multi-terminal tell/ask, in caller order
	Notes      []string      `json:"notes,omitempty"`    // human messages (pairmux note) the agent hasn't seen
	Events     []Event       `json:"events,omitempty"`   // fleet changes (events --wait)
	Approval   *Approval     `json:"approval,omitempty"` // approval request or policy match
	Notified   []Delivery    `json:"notified,omitempty"` // how the human was summoned (wait --notify)
	Export     *ExportInfo   `json:"export,omitempty"`   // export: the file written
	Next       []string      `json:"next,omitempty"`
	Error      *ErrInfo      `json:"error,omitempty"`
	// Pid, Cols and Rows describe a live terminal's program and size (new,
	// peek); Exit how its program ended, once it has (new, peek of a dead one).
	Pid  int        `json:"pid,omitempty"`
	Cols int        `json:"cols,omitempty"`
	Rows int        `json:"rows,omitempty"`
	Exit *core.Exit `json:"exit,omitempty"`
	// Held: the live terminal's output is still held (new --hold-output;
	// new, peek). Omitted otherwise.
	Held bool `json:"held,omitempty"`
	// Server is what kill --all --server did to the endpoint's multiplexer
	// server: "stopped" (it is gone) or "not_running" (there was none).
	Server     string      `json:"server,omitempty"`
	ServerLogs *ServerLogs `json:"server_logs,omitempty"`
	// Checks lists doctor's probes one by one, for a program to read.
	Checks []Check `json:"checks,omitempty"`
	// Agent is the coding agent the terminal was started on, if any (new,
	// tell, ask).
	Agent *AgentInfo `json:"agent,omitempty"`
	// Until is "matched" or "unmatched" on a turn-end reply when --until
	// was given; omitted otherwise.
	Until string `json:"until,omitempty"`
	// RoutineNextStart and RoutineNextCount locate the routine turn-end hints
	// inside Next so plain-text gather output drops that pair regardless of
	// how many lead lines were prepended before it. Never serialized to JSON.
	RoutineNextStart int `json:"-"`
	RoutineNextCount int `json:"-"`
}

// Results reuses the per-terminal fields of a single reply. Only the
// enclosing command has a schema and an exit outcome. On a row, check Error.
type Results []Envelope

func (rows Results) MarshalJSON() ([]byte, error) {
	// The two shallow, empty fields shadow their embedded counterparts
	// for JSON only. All other fields retain the single-reply encoding.
	type row struct {
		*Envelope
		Schema string `json:"schema,omitempty"`
		OK     bool   `json:"ok,omitempty"`
	}
	out := make([]row, len(rows))
	for i := range rows {
		out[i].Envelope = &rows[i]
	}
	return json.Marshal(out)
}

// Emit writes e to w. In JSON mode it writes one line of compact JSON followed by
// a newline; otherwise it writes a compact human-readable block. Errors are
// written to the same writer — the caller passes stdout and the process exit code
// conveys success or failure.
func Emit(w io.Writer, jsonMode bool, e Envelope) {
	if e.Schema == "" {
		e.Schema = core.SchemaID // every response is self-describing
	}
	if jsonMode {
		b, err := json.Marshal(e)
		if err != nil {
			// Our own envelope cannot realistically fail to marshal; still, keep
			// the output valid JSON rather than emitting nothing.
			fmt.Fprintf(w, `{"schema":%q,"ok":false,"error":{"code":%q,"message":%q}}`+"\n",
				core.SchemaID, CodeInternal, err.Error())
			return
		}
		b = append(b, '\n')
		_, _ = w.Write(b)
		return
	}
	// The block is text for a person's terminal, and parts of it (notes,
	// command lines) were written by someone else: see Printable.
	_, _ = io.WriteString(w, Printable(human(e)))
}

// Fail emits an error envelope (ok=false, status "error") carrying code, msg and
// hint, mirrors the hint into Next so agents that read only Next still get the
// next step, and returns process exit code 1.
func Fail(w io.Writer, jsonMode bool, code, msg, hint string) int {
	e := Envelope{
		Schema: core.SchemaID,
		OK:     false,
		Status: "error",
		Error:  &ErrInfo{Code: code, Message: msg, Hint: hint},
	}
	if hint != "" {
		e.Next = []string{hint}
	}
	Emit(w, jsonMode, e)
	return 1
}

// human renders the envelope as a scannable multi-line block: a status line
// first, then the terminals table (ls) and/or output, then any truncation note,
// then "next:" hints one per line. No ANSI colors in the MVP.
func human(e Envelope) string {
	var b strings.Builder

	// Terminal-specific failures have their details on the affected
	// row. A failure to list the whole layer has no such row.
	if e.Error != nil && (len(e.Results) == 0 || e.Status == "error" && e.Terminal == "") {
		b.WriteString("error")
		if e.Error.Code != "" {
			b.WriteString("  ")
			b.WriteString(e.Error.Code)
		}
		if e.Terminal != "" {
			b.WriteString("  terminal=")
			b.WriteString(e.Terminal)
		}
		b.WriteByte('\n')
		if e.Error.Message != "" {
			b.WriteString(e.Error.Message)
			b.WriteByte('\n')
		}
	} else {
		status := e.Status
		if status == "" {
			status = "ok"
		}
		b.WriteString(status)
		if e.Terminal != "" {
			b.WriteString("  terminal=")
			b.WriteString(e.Terminal)
		}
		if e.Mode != "" {
			b.WriteString("  mode=")
			b.WriteString(e.Mode)
		}
		if e.Server != "" {
			b.WriteString("  server=")
			b.WriteString(e.Server)
		}
		if e.Pid != 0 {
			fmt.Fprintf(&b, "  pid=%d", e.Pid)
		}
		if e.Cols != 0 && e.Rows != 0 {
			fmt.Fprintf(&b, "  size=%dx%d", e.Cols, e.Rows)
		}
		if e.Held {
			b.WriteString("  held")
		}
		if e.Exit != nil {
			b.WriteString("  " + e.Exit.String())
		}
		if e.ExitCode != nil {
			fmt.Fprintf(&b, "  exit=%d", *e.ExitCode)
		}
		if e.DurationMS != nil {
			b.WriteString("  duration=")
			b.WriteString((time.Duration(*e.DurationMS) * time.Millisecond).String())
		}
		if e.Until != "" {
			b.WriteString("  until=")
			b.WriteString(e.Until)
		}
		// Last, so the positions of the fields before it do not move.
		if e.CmdID != 0 {
			fmt.Fprintf(&b, "  cmd=%d", e.CmdID)
		}
		b.WriteByte('\n')
	}

	// Keep recovery hints with the affected terminal. The aggregate
	// repeats the leading terminal's hints for JSON callers. Print those
	// once, then the command to wait on the outstanding workers.
	for _, r := range e.Results {
		promoted := r.Terminal == e.Terminal || e.Status == "timeout" && r.Error != nil
		if promoted && len(e.Next) >= len(r.Next) && slices.Equal(e.Next[:len(r.Next)], r.Next) {
			e.Next = e.Next[len(r.Next):]
		}
		// A normal turn with a message has two routine hints (check
		// the answer, ask again). Drop that pair while keeping any
		// lead lines prepended before it and any context after it.
		if r.Status == "turn-end" && r.Output != "" {
			if r.RoutineNextCount > 0 && r.RoutineNextStart >= 0 && r.RoutineNextStart+r.RoutineNextCount <= len(r.Next) {
				r.Next = append(append([]string(nil), r.Next[:r.RoutineNextStart]...), r.Next[r.RoutineNextStart+r.RoutineNextCount:]...)
			} else if r.RoutineNextCount == 0 && len(r.Next) >= 2 {
				r.Next = r.Next[2:]
			}
		}
		// Reserve the left margin for headers, even if the answer itself
		// contains a blank line followed by a convincing status or header.
		header, body, _ := strings.Cut(human(r), "\n")
		if (r.Status == "waiting" || r.Status == "pending-approval") && r.Error != nil {
			header = r.Status + "  terminal=" + r.Terminal + "  " + r.Error.Code
		}
		fmt.Fprintf(&b, "\n--- %s ---\n", header)
		for line := range strings.Lines(body) {
			if line != "\n" {
				b.WriteString("  ")
			}
			b.WriteString(line)
		}
	}
	if len(e.Results) != 0 && len(e.Next) != 0 {
		b.WriteByte('\n')
	}

	// Terminals table (ls).
	if len(e.Terminals) > 0 {
		writeTerminals(&b, e.Terminals)
	}

	// Fleet changes (events --wait).
	for _, ev := range e.Events {
		b.WriteString("  ")
		b.WriteString(pad(ev.Type, 8))
		b.WriteString(ev.Path)
		switch {
		case ev.From != "" && ev.Terminal != nil:
			b.WriteString("  " + ev.From + " → " + ev.Terminal.Status)
		case ev.Terminal != nil:
			b.WriteString("  " + ev.Terminal.Status)
		}
		if len(ev.Changes) > 0 {
			b.WriteString("  (" + strings.Join(ev.Changes, ", ") + ")")
		}
		b.WriteByte('\n')
	}

	if x := e.Export; x != nil {
		writeExport(&b, x)
	}

	// Output block.
	if e.Output != "" {
		b.WriteString(e.Output)
		if !strings.HasSuffix(e.Output, "\n") {
			b.WriteByte('\n')
		}
	}

	// Approval block: the request (or policy match) the reply is about.
	if a := e.Approval; a != nil && len(e.Results) == 0 {
		if a.Command != "" {
			b.WriteString("command: " + a.Display() + "\n")
		}
		if a.Rule != "" {
			b.WriteString("rule:    " + ApprovalPreview(a.Action+" "+a.Rule))
			if a.Source != "" {
				b.WriteString("   (" + ApprovalPreview(a.Source) + ")")
			}
			b.WriteByte('\n')
		}
		if a.Reason != "" {
			b.WriteString("reason:  " + ApprovalPreview(a.Reason) + "\n")
		}
	}

	// Notes block: messages a human left on the terminal (pairmux note) that
	// the agent has not seen yet.
	if len(e.Notes) > 0 {
		b.WriteString("notes from human:\n")
		for _, n := range e.Notes {
			b.WriteString("  ")
			b.WriteString(n)
			b.WriteByte('\n')
		}
	}

	// Summons outcomes (wait --notify, notify test).
	if len(e.Notified) > 0 {
		b.WriteString("notified:\n")
		for _, d := range e.Notified {
			b.WriteString("  ")
			b.WriteString(pad(d.Status, 9))
			b.WriteString(d.Target)
			if d.Detail != "" {
				b.WriteString("  (" + d.Detail + ")")
			}
			b.WriteByte('\n')
		}
	}

	// Truncation note. Byte-capped views may not know how many shaped lines the
	// skipped prefix contains, so every non-nil descriptor must remain visible.
	if e.Truncated != nil {
		b.WriteString(truncEllipsis)
		switch {
		case e.Truncated.OmittedLines > 0 && e.Truncated.OmittedBytes > 0:
			fmt.Fprintf(&b, " %d more line(s) plus %d earlier byte(s)",
				e.Truncated.OmittedLines, e.Truncated.OmittedBytes)
		case e.Truncated.OmittedLines > 0:
			fmt.Fprintf(&b, " %d more line(s)", e.Truncated.OmittedLines)
		case e.Truncated.OmittedBytes > 0:
			fmt.Fprintf(&b, " %d earlier byte(s) omitted", e.Truncated.OmittedBytes)
		default:
			b.WriteString(" output truncated")
		}
		if e.Truncated.GetFull != "" {
			b.WriteString("; full: ")
			b.WriteString(e.Truncated.GetFull)
		}
		b.WriteByte('\n')
	}

	// Next hints. Fall back to the error's hint if Next was not populated.
	next := e.Next
	if len(next) == 0 && len(e.Results) == 0 && e.Error != nil && e.Error.Hint != "" {
		next = []string{e.Error.Hint}
	}
	if len(next) > 0 {
		b.WriteString("next:\n")
		for _, h := range next {
			b.WriteString("  ")
			b.WriteString(h)
			b.WriteByte('\n')
		}
	}

	return b.String()
}

// writeExport renders an export's summary.
func writeExport(b *strings.Builder, x *ExportInfo) {
	fmt.Fprintf(b, "  file      %s (%s, %d bytes)\n", x.Path, x.Format, x.Bytes)
	fmt.Fprintf(b, "  replay    %s, timing %s\n", (time.Duration(x.DurationMS) * time.Millisecond).Round(time.Millisecond), x.Timing)
	if x.Events > 0 {
		fmt.Fprintf(b, "  events    %d\n", x.Events)
	}
	if x.Frames > 0 {
		fmt.Fprintf(b, "  frames    %d\n", x.Frames)
	}
	fmt.Fprintf(b, "  journal   bytes %d-%d, %d marker(s)\n", x.FromOffset, x.ToOffset, x.Markers)
	if !x.Redacted {
		b.WriteString("  redaction OFF (--no-redact)\n")
	} else {
		keys := make([]string, 0, len(x.Masked))
		total := 0
		for k, n := range x.Masked {
			keys = append(keys, k)
			total += n
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s %d", k, x.Masked[k]))
		}
		fmt.Fprintf(b, "  masked    %d", total)
		if len(parts) > 0 {
			b.WriteString(" (" + strings.Join(parts, ", ") + ")")
		}
		b.WriteByte('\n')
	}
	if x.DroppedSequences > 0 {
		fmt.Fprintf(b, "  dropped   %d escape sequence(s)/string(s)\n", x.DroppedSequences)
	}
}

// truncEllipsis matches the marker shape.Truncate uses.
const truncEllipsis = "…"

// writeTerminals renders the ls listing as a left-aligned table with a header.
func writeTerminals(b *strings.Builder, rows []TerminalRow) {
	nameW, statusW, modeW := len("NAME"), len("STATUS"), len("MODE")
	label := func(r TerminalRow) string {
		if r.Path != "" {
			return r.Path
		}
		return r.Name
	}
	for _, r := range rows {
		if len(label(r)) > nameW {
			nameW = len(label(r))
		}
		if len(r.Status) > statusW {
			statusW = len(r.Status)
		}
		if len(r.Mode) > modeW {
			modeW = len(r.Mode)
		}
	}
	fmt.Fprintf(b, "  %-*s  %-*s  %-*s  %s\n", nameW, "NAME", statusW, "STATUS", modeW, "MODE", "CMD")
	for _, r := range rows {
		cmd := r.CurrentCmd
		if cmd == "" {
			cmd = "-"
		}
		if r.LockHolder != 0 {
			cmd += fmt.Sprintf("  [lock:%d]", r.LockHolder)
		}
		if r.Notes != 0 {
			cmd += fmt.Sprintf("  [notes:%d]", r.Notes)
		}
		if r.ChildSocket != "" {
			cmd += "  [layer:" + r.ChildSocket + "]"
		}
		if r.Exit != nil {
			cmd += "  [" + r.Exit.String() + "]"
		}
		if r.Held {
			cmd += "  [held]"
		}
		if r.Agent != nil {
			cmd += "  [" + r.Agent.Label() + "]"
		}
		if r.Approval != nil {
			cmd += "  [approval: " + r.Approval.Display()
			if ago := approvalAge(r.Approval.RequestedAt, time.Now()); ago != "" {
				cmd += ", requested " + ago + " ago"
			}
			cmd += "]"
		}
		if r.LastActivity != "" {
			cmd = cmd + "  (" + r.LastActivity + ")"
		}
		fmt.Fprintf(b, "  %-*s  %-*s  %-*s  %s\n", nameW, label(r), statusW, r.Status, modeW, r.Mode, cmd)
	}
}

// approvalAge renders how long ago an RFC 3339 requested_at was, as a short
// "12m"/"3h"/"2d", or "" when it does not parse. Pure: unit-tested directly.
func approvalAge(requestedAt string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, requestedAt)
	if err != nil {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		d = 0
		fallthrough
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}

func pad(s string, w int) string {
	if n := w - len(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s + " "
}
