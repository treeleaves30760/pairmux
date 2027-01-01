// Package cli wires the pairmux subcommands onto the foundation packages and
// renders non-interactive replies through the output envelope. It owns
// argument parsing that is deliberately forgiving — agents routinely misplace
// flags — and the agent-facing help text.
package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/backend"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/paneexec"
	"github.com/treeleaves30760/pairmux/internal/shape"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// Ctx carries the per-invocation dependencies each command needs.
type Ctx struct {
	// Mux is the terminal multiplexer this invocation drives: tmux, or the
	// built-in server (see package backend for how one is chosen).
	Mux      mux.Mux
	Choice   backend.Choice
	JSON     bool
	StateDir string
	Stdout   io.Writer

	// aliases maps a path's leaf to the path the caller wrote, so replies
	// produced on a deeper layer still address it the caller's way (see
	// resolveTarget). origSocket is the endpoint before a path moved Mux.
	aliases    map[string]string
	origSocket string
	above      []string // the endpoints a path led through, its own last
	// opening, while `new` resolves its path, collects the layers that it is to
	// open on the way (see layerOn). nil otherwise.
	opening *[]state.LayerRef
	// reporting marks a note sent upward by report, whose reply is for the
	// reporter rather than the owner.
	reporting bool
	// asking marks the wait that ask runs after delivering its message: a
	// reply judged by the screen carries the screen.
	asking bool
	// result, on a copy of this context, collects a delivery or wait error for
	// a multi-terminal reply. Only the outer reply is printed.
	result *output.Envelope
}

// Main is the process entry point behind cmd/pairmux. It resolves global flags
// and environment overrides, builds a Ctx, and dispatches. It returns the
// process exit code (0 ok, 1 pairmux error, 2 usage).
func Main(args []string) int {
	// The built-in multiplexer's server is this same binary, spawned with a
	// hidden subcommand; it never goes through backend selection or envelopes.
	if len(args) > 0 && args[0] == muxd.ServeCommand {
		return muxd.ServeMain(args[1:])
	}
	// So is the helper that reads a Windows pseudo console's input mode for
	// prompt detection (see detect/console.go). Every other command may run it.
	if len(args) > 0 && args[0] == detect.ConsoleProbeCommand {
		return detect.ConsoleProbeMain(args[1:])
	}
	// And the helper a tmux pane starts through, which gives the pane the
	// environment of the command that created it (see paneexec). It runs inside
	// the pane, with the tmux server's environment: dispatched before anything
	// reads that environment.
	if len(args) > 0 && args[0] == paneexec.Command {
		return paneexec.Main(args[1:])
	}
	detect.EnableConsoleProbe()
	paneexec.Enable()
	socket := os.Getenv("PAIRMUX_SOCKET")
	rest, jsonMode, socket := stripGlobals(args, false, socket)
	if socket == "" {
		socket = core.DefaultSocket
	}
	c := &Ctx{
		JSON:     jsonMode,
		StateDir: state.BaseDir(),
		Stdout:   os.Stdout,
	}
	m, choice, err := backend.Open(socket)
	if err != nil {
		// Commands that never touch a terminal still work, so a bad
		// PAIRMUX_BACKEND cannot lock anyone out of help, version or doctor.
		if len(rest) > 0 && (noTerminalCommand(rest[0]) || isHelpRequest(rest)) {
			m = backend.OpenKind(mux.BackendTmux, socket)
			choice = backend.Choice{Kind: "invalid", Reason: err.Error()}
		} else {
			return c.fail(output.CodeBadArgs, err.Error(), "unset "+backend.Env+" or set it to tmux or builtin")
		}
	}
	c.Mux, c.Choice = m, choice
	if !isHelpRequest(rest) {
		if rc, refused := c.enforceScope(rest); refused {
			return rc
		}
	}
	return c.dispatch(rest)
}

// noTerminalCommand reports commands that work without a multiplexer.
func noTerminalCommand(cmd string) bool {
	switch cmd {
	case "help", "--help", "-h", "version", "--version", "doctor", "skill", "setup", "update", "notify", "policy", "hook":
		return true
	}
	return false
}

// dispatch routes to a subcommand handler.
func (c *Ctx) dispatch(rest []string) int {
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		c.printHelp()
		return 2
	}
	cmd, args := rest[0], rest[1:]
	if rc, answered := c.helpFor(cmd, args); answered {
		return rc
	}
	switch cmd {
	case "new":
		return c.cmdNew(args)
	case "run":
		return c.cmdRun(args)
	case "peek":
		return c.cmdPeek(args)
	case "wait":
		return c.cmdWait(args)
	case "send":
		return c.cmdSend(args)
	case "tell":
		return c.cmdTell(args, false)
	case "ask":
		return c.cmdTell(args, true)
	case "hook":
		return c.cmdHook(args)
	case "log":
		return c.cmdLog(args)
	case "export":
		return c.cmdExport(args)
	case "ls", "list":
		return c.cmdLs(args)
	case "kill":
		return c.cmdKill(args)
	case "prune":
		return c.cmdPrune(args)
	case "attach":
		return c.cmdAttach(args)
	case "watch":
		return c.cmdWatch(args)
	case "events":
		return c.cmdEvents(args)
	case "note":
		return c.cmdNote(args)
	case "report":
		return c.cmdReport(args)
	case "notify":
		return c.cmdNotify(args)
	case "approve":
		return c.cmdApprove(args)
	case "deny":
		return c.cmdDeny(args)
	case "policy":
		return c.cmdPolicy(args)
	case "tui", "ui":
		return c.cmdTUI(args)
	case "doctor":
		return c.cmdDoctor(args)
	case "update":
		return c.cmdUpdate(args)
	case "skill":
		return c.cmdSkill(args)
	case "setup":
		return c.cmdSetup(args)
	case "mcp":
		return c.cmdMCP(args)
	case "version", "--version":
		return c.cmdVersion()
	case "help":
		return c.cmdHelpCommand(args)
	case "--help", "-h":
		c.printHelp()
		return 0
	default:
		return c.unknownCmd(cmd)
	}
}

// emit returns the exit code for a pairmux reply. Collected results keep
// leaf names until the whole reply is rewritten together.
func (c *Ctx) emit(e output.Envelope) int {
	e.OK = e.Error == nil
	if e.Error != nil && e.Error.Hint != "" && len(e.Next) == 0 {
		e.Next = []string{e.Error.Hint}
	}
	if c.result != nil {
		*c.result = e
	} else {
		c.rewriteAliases(&e)
		if c.reporting && e.OK {
			e.Status, e.Terminal, e.Next = "reported", "", nil
		}
		output.Emit(c.Stdout, c.JSON, e)
	}
	if !e.OK {
		return 1
	}
	return 0
}

// fail writes an E_* error envelope and returns exit code 1.
func (c *Ctx) fail(code, msg, hint string) int {
	return c.emit(output.Envelope{Status: "error", Error: &output.ErrInfo{Code: code, Message: msg, Hint: hint}})
}

// usage reports a structural CLI misuse: a one-line usage string plus a hint,
// exit code 2. In JSON mode it still emits a parseable envelope.
func (c *Ctx) usage(oneline, hint string) int {
	e := output.Envelope{
		OK:     false,
		Status: "error",
		Error:  &output.ErrInfo{Code: output.CodeBadArgs, Message: "usage: " + oneline, Hint: hint},
	}
	if hint != "" {
		e.Next = []string{hint}
	}
	output.Emit(c.Stdout, c.JSON, e)
	return 2
}

// muxErr maps a raw multiplexer failure to an E_TMUX envelope (the code
// predates the built-in backend and keeps its meaning: the terminal backend
// failed). The raw error stays in the message; the hint carries the recovery.
func (c *Ctx) muxErr(err error) int {
	if c.Mux != nil && c.Mux.Backend() == mux.BackendBuiltin {
		return c.fail(output.CodeTmux, err.Error(), builtinHint(err))
	}
	return c.fail(output.CodeTmux, err.Error(), tmuxHint(err))
}

// tmuxHint picks the recovery hint for a tmux failure. Socket-path failures
// get a teaching hint instead of the generic one: sandboxes (macOS Seatbelt,
// containers) often block the default /tmp/tmux-* socket dir ("error
// connecting ... No such file or directory", or "couldn't create directory ...
// Permission denied" when the dir is visible but unwritable), and a too-deep
// TMUX_TMPDIR overflows the 104-byte unix-socket path limit ("File name too
// long"). All are fixed by pointing TMUX_TMPDIR at a short writable dir —
// pairmux honors it because it execs tmux, which reads it.
func tmuxHint(err error) string {
	s := err.Error()
	if strings.Contains(s, "error connecting") ||
		strings.Contains(s, "File name too long") ||
		strings.Contains(s, "couldn't create directory") {
		return `tmux cannot use its socket path — sandboxes often block /tmp/tmux-*; ` +
			`pairmux honors TMUX_TMPDIR, so set it to a short writable dir and retry: ` +
			`export TMUX_TMPDIR="$TMPDIR"`
	}
	return "pairmux ls"
}

// builtinHint is tmuxHint for the built-in server, whose socket lives in its
// runtime directory (PAIRMUX_TMPDIR, else TMUX_TMPDIR, else /tmp on Unix).
func builtinHint(err error) string {
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "runtime directory") ||
		strings.Contains(s, "error connecting") ||
		strings.Contains(s, "permission denied") ||
		strings.Contains(s, "too deep") {
		return `the built-in multiplexer cannot use its runtime directory — set PAIRMUX_TMPDIR ` +
			`to a short writable directory and retry (pairmux doctor shows the path in use)`
	}
	if strings.Contains(s, "did not start") {
		return "pairmux doctor"
	}
	return "pairmux ls"
}

// noTerminal reports E_NO_TERMINAL, listing the terminals that do exist so an
// agent can correct a mistyped name.
func (c *Ctx) noTerminal(name string) int {
	names := c.existingNames()
	msg := fmt.Sprintf("no terminal %q", name)
	hint := "pairmux ls"
	if len(names) == 0 {
		msg += " (none exist)"
		hint = "pairmux new"
	} else {
		msg += "; existing: " + strings.Join(names, ", ")
	}
	return c.fail(output.CodeNoTerminal, msg, hint)
}

// existingNames returns the names of all known terminals (best effort).
func (c *Ctx) existingNames() []string {
	terms, err := state.ListAt(c.Mux, c.StateDir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(terms))
	for _, t := range terms {
		names = append(names, t.Name)
	}
	return names
}

// unknownCmd reports an unrecognized subcommand.
func (c *Ctx) unknownCmd(cmd string) int {
	if c.JSON {
		e := output.Envelope{
			OK:     false,
			Status: "error",
			Error:  &output.ErrInfo{Code: output.CodeBadArgs, Message: fmt.Sprintf("unknown command %q", cmd), Hint: "pairmux help"},
			Next:   []string{"pairmux help"},
		}
		output.Emit(c.Stdout, true, e)
		return 2
	}
	fmt.Fprintf(c.Stdout, "unknown command %q\n\n", cmd)
	c.printHelp()
	return 2
}

const helpText = `pairmux — reliable terminal primitives for AI agents

usage: pairmux [--json] [--socket S] <command> [args]

agent commands:
  new   [--name N] [--cwd D] [--cmd "..." | -- PROG ARGS]  create a terminal   e.g. pairmux new --name build
  run   <name> "<cmd>" [--timeout 60s] [--head N] [--tail N]  run and wait      e.g. pairmux run build "make -j4"
  peek  <name> [--screen | --diff | --tail N]      recent output + status       e.g. pairmux peek build
  wait  <name>[,<name>] [--all] [--turn] [--idle MS] [--stable MS] [--pattern RE] [--note] [--done] [--human] [--notify] [--timeout D]  e.g. pairmux wait a,b --turn --all
  send  <name> [--text S] [--key K] [--enter]      send input to a program      e.g. pairmux send build --text y --enter
  ask   <name>[,<name>] <text...> | --file F      message agents and gather answers (tell sends only)  e.g. pairmux ask a,b "review the diff"
  log   <name> [--cmd N|--grep RE|--range A:B|A:end] bounded tail or selection  e.g. pairmux log build --cmd 2
  ls    [--tree] [--plain]                         list terminals + status      e.g. pairmux ls --tree
                           (list is an alias; at a human's terminal a bare ls opens the tui)
  kill  <name> | --all [--server]                  kill terminal(s), keep logs  e.g. pairmux kill build
  prune [name] [--older-than D] [--dry-run]        reclaim dead terminals' logs e.g. pairmux prune --older-than 7d
  report <text...>                                 inside a terminal: note to its owner  e.g. pairmux report "tests pass"
  events [--tree] [--wait] [--status S]            fleet changes (stream; --wait: one reply)  e.g. pairmux events --tree --wait

human commands:
  tui                      session manager: tree, preview, attach/new/kill/prune  e.g. pairmux ls
                           (also what a bare ls / list opens at an interactive terminal)
  attach [name]            take over a terminal (Ctrl-b ? for keys)   e.g. pairmux attach build
  watch  [--interval 2s]   live dashboard (Ctrl-C quits)     e.g. pairmux watch
  note   <name> <text...>  leave a message for the agent     e.g. pairmux note build "fixed the token"
  notify [add|test]        off-desk push for wait --notify   e.g. pairmux notify test
  approve <name> | deny <name> [reason...]     decide a held command        e.g. pairmux approve deploy
  policy [check "<cmd>" | init]                approval rules for agents    e.g. pairmux policy init
  doctor                   probe backend + shell integration e.g. pairmux doctor
  update                   reinstall this uv tool from PyPI  e.g. pairmux update
  setup [--mcp] [--agent A] [--yes|--dry-run]  connect your coding agents   e.g. pairmux setup
  skill install [-t T | all] [--dry-run]       skill only (-t = --target)   e.g. pairmux skill install -t all
  mcp serve                serve typed tools over MCP stdio  e.g. pairmux mcp serve
  export <name> --cast|--html [-o F]           replay (best-effort redact)  e.g. pairmux export build --html
  version                  print version

terminals run on tmux when it is installed, else on pairmux's built-in
multiplexer (always on Windows); PAIRMUX_BACKEND=tmux|builtin chooses explicitly.
agents form a tree: a terminal's own pairmux opens terminals one layer down.
name one by path from where you stand — worker/tests is terminal tests in the
layer worker drives. inside a terminal you may drive its layer and below only;
upward, report is the one channel. the top belongs to the human.
add --json anywhere for machine-readable envelopes from ordinary CLI commands
(attach/watch are interactive, help and <command> --help are plain text, mcp serve uses JSON-RPC).
put -- before a command that itself contains --json or --socket.
`

func (c *Ctx) printHelp() { io.WriteString(c.Stdout, helpText) }

// stripGlobals extracts --json and --socket from anywhere in args (up to a
// literal "--", which is preserved for the subcommand). Agents get flag order
// wrong, so a global may appear before or after the subcommand word; the "--"
// terminator is the escape hatch for a command that itself contains --json or
// --socket.
func stripGlobals(args []string, jsonMode bool, socket string) (rest []string, json bool, sock string) {
	json, sock = jsonMode, socket
	noMore := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if noMore {
			rest = append(rest, a)
			continue
		}
		if a == "--" {
			noMore = true
			rest = append(rest, a)
			continue
		}
		if len(a) > 2 && a[0] == '-' {
			name, val, hasVal := splitFlag(a)
			switch name {
			case "json":
				json = true
				continue
			case "socket":
				if hasVal {
					sock = val
					continue
				}
				if i+1 < len(args) {
					sock = args[i+1]
					i++
				}
				continue
			}
		}
		rest = append(rest, a)
	}
	return rest, json, sock
}

// splitFlag turns "--name" / "-name" / "--name=val" into (name, val, hasVal).
func splitFlag(a string) (name, val string, hasVal bool) {
	name = strings.TrimLeft(a, "-")
	if eq := strings.IndexByte(name, '='); eq >= 0 {
		return name[:eq], name[eq+1:], true
	}
	return name, "", false
}

// flagSpec declares the flags a subcommand accepts. seen (when non-nil) records
// which flags were present so a caller can distinguish "unset" from "set empty".
type flagSpec struct {
	bools      map[string]*bool
	vals       map[string]*string
	lists      map[string]*[]string
	seen       map[string]bool
	beforeDash *int // if set, record how many positionals preceded an explicit "--"
}

// parsedSpec, when set (by tests), sees every flag spec a command parses
// with, so the per-command help can be checked against the real parsers.
var parsedSpec func(flagSpec)

// parseFlags parses order-independent flags and positionals for the simple
// subcommands. Any token starting with '-' (other than a lone '-') is a flag;
// "--" ends flag parsing. An unrecognized flag is an error (a usage mistake).
func parseFlags(args []string, spec flagSpec) (pos []string, err error) {
	if parsedSpec != nil {
		parsedSpec(spec)
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if spec.beforeDash != nil {
				*spec.beforeDash = len(pos)
			}
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' {
			name, val, hasVal := splitFlag(a)
			switch {
			case spec.bools[name] != nil:
				*spec.bools[name] = true
			case spec.vals[name] != nil:
				if !hasVal {
					i++
					if i >= len(args) {
						return nil, fmt.Errorf("flag --%s needs a value", name)
					}
					val = args[i]
				}
				*spec.vals[name] = val
			case spec.lists[name] != nil:
				if !hasVal {
					i++
					if i >= len(args) {
						return nil, fmt.Errorf("flag --%s needs a value", name)
					}
					val = args[i]
				}
				*spec.lists[name] = append(*spec.lists[name], val)
			default:
				return nil, fmt.Errorf("unknown flag --%s", name)
			}
			if spec.seen != nil {
				spec.seen[name] = true
			}
			continue
		}
		pos = append(pos, a)
	}
	return pos, nil
}

// parseRun parses run's arguments. run is special: only the known value flags
// (--timeout/--head/--tail) are extracted, and only before a literal "--";
// every other token — including dash-leading command flags like `-n` — is a
// command token, so `run t echo -n hi` keeps the `-n`.
func parseRun(args []string) (timeout, head, tail string, pos []string, err error) {
	if parsedSpec != nil {
		parsedSpec(flagSpec{vals: map[string]*string{"timeout": &timeout, "head": &head, "tail": &tail}})
	}
	noMore := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !noMore && a == "--" {
			noMore = true
			continue
		}
		if !noMore && len(a) > 2 && a[0] == '-' {
			name, val, hasVal := splitFlag(a)
			if name == "timeout" || name == "head" || name == "tail" {
				if !hasVal {
					i++
					if i >= len(args) {
						return "", "", "", nil, fmt.Errorf("flag --%s needs a value", name)
					}
					val = args[i]
				}
				switch name {
				case "timeout":
					timeout = val
				case "head":
					head = val
				case "tail":
					tail = val
				}
				continue
			}
		}
		pos = append(pos, a)
	}
	return timeout, head, tail, pos, nil
}

// --- output shaping helpers (compose shape's exported steps) ---

// cleanNoTrunc runs the shape pipeline without line truncation: it resolves
// carriage returns, strips control sequences, trims trailing blanks, and drops
// the echoed command (cmd == "" skips the drop).
func cleanNoTrunc(raw []byte, cmd string) string {
	b := shape.CollapseCR(raw)
	b = shape.StripANSI(b)
	s := trimTrailingBlank(string(b))
	return shape.DropEchoedCommand(s, cmd)
}

// trimTrailingBlank drops trailing blank/whitespace-only lines.
func trimTrailingBlank(s string) string {
	lines := strings.Split(s, "\n")
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[:end], "\n")
}

// shapedRange cleans raw.log bytes [from, to) without reading them into memory
// whole, echo of cmd dropped, and keeps the first head and last tail lines.
func shapedRange(j *journal.Journal, from, to int64, cmd string, head, tail int) (string, int) {
	r, err := j.OpenRange(from, to)
	if err != nil {
		return "", 0
	}
	defer r.Close()
	return shape.RenderFrom(r, cmd, head, tail)
}

// shapedTail cleans raw.log bytes [from, to) the same way, keeps the last n
// lines and reports how many it left out.
func shapedTail(j *journal.Journal, from, to int64, cmd string, n int) (string, int) {
	r, err := j.OpenRange(from, to)
	if err != nil {
		return "", 0
	}
	defer r.Close()
	return shape.TailFrom(r, cmd, n)
}

// lastLines keeps the final n lines of s and reports how many were dropped.
func lastLines(s string, n int) (string, int) {
	if n <= 0 || s == "" {
		return s, 0
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s, 0
	}
	omitted := len(lines) - n
	return strings.Join(lines[len(lines)-n:], "\n"), omitted
}
