package cli

import (
	"io"
	"strings"
)

// Per-command help. Every dispatched command answers `<cmd> --help` and
// `<cmd> -h` (and, where a bare word cannot be a terminal name or note text,
// `<cmd> help`; also `pairmux help <cmd>`) from the one table below, before
// its own flag parsing runs, in plain text whatever --json says — the same as
// the top-level help. Each entry's usage is the constant the command itself
// reports on a usage error, so the two cannot drift; its flags are checked
// against the command's real parser by TestEveryCommandAnswersHelp.

// Usage lines. A command reports its own on a usage error (c.usage) and its
// --help prints it; the constants that predate this file (peekUsage,
// eventsUsage, exportUsage, notifyUsage, setupUsage) live with their commands.
const (
	newUsage     = `pairmux new [--name N] [--cwd D] [--size COLSxROWS] [--env-stdin] [--bare] [--no-log] [--hold-output] [--no-agent-hooks | --agent-hooks] [--cmd "..." | -- <program> [args...]]`
	runUsage     = `pairmux run <name> "<cmd>" [--timeout 60s] [--head 50] [--tail 200]`
	waitUsage    = `pairmux wait <name>[,<name>...] [--all] [--turn [--until RE]] [--idle MS] [--stable MS [--ignore-rows ROWS] [--ignore RE]] [--pattern RE] [--note [--until RE]] [--human] [--done [--cmd ID [--after N]]] [--notify] [--timeout 300s]`
	sendUsage    = "pairmux send <name> [--text S] [--key K ...] [--enter] | --hex HEX..."
	logUsage     = "pairmux log <name> [--cmd N | --grep RE | --range A:B|A:end]"
	lsUsage      = "pairmux ls [--tree] [--plain]"
	killUsage    = "pairmux kill <name> | --all [--server]"
	pruneUsage   = `pairmux prune [name] [--older-than 7d] [--dry-run]`
	attachUsage  = "pairmux attach [name] [--ignore-size | --stream] [--quiet]"
	watchUsage   = "pairmux watch [--interval 2s]"
	tuiUsage     = "pairmux tui [--interval 1s]"
	noteUsage    = "pairmux note <name> [text...]"
	reportUsage  = `pairmux report <text...> | --file F`
	approveUsage = `pairmux approve <name> [--id ID]`
	denyUsage    = `pairmux deny <name> [reason...] [--id ID]`
	policyUsage  = `pairmux policy [show | check "<cmd>" | init]`
	doctorUsage  = "pairmux doctor"
	updateUsage  = "pairmux update"
	skillUsage   = "pairmux skill install [--target T|all] [--dry-run] (-t is an alias for --target)"
	mcpUsage     = "pairmux mcp serve [--layer NAME] [-- COMMAND ARGS...]"
	versionUsage = "pairmux version"
	helpUsage    = "pairmux help [command]"
)

// maxCommandHelpLines caps one command's help (enforced by a test). export's,
// the longest, documents five groups of flags and its redaction caveat.
const maxCommandHelpLines = 48

// helpFlag documents one flag. names holds the long name first, then aliases
// (one letter renders as -x); arg is the value placeholder, "" for a switch.
type helpFlag struct {
	names []string
	arg   string
	desc  string
}

// cmdHelp is one command's entry.
type cmdHelp struct {
	usage string
	// about is printed under the usage line; flags follow it, rendered.
	about string
	flags []helpFlag
	// text, when set, is printed instead of about and the rendered flags (for
	// the commands whose help was written as one block). flags still declares
	// every flag, for the scan below and the test.
	text string
	// word: a bare `help` argument asks for help. Off where the first argument
	// is a terminal name or note text (`pairmux note help "..."` is a note for
	// terminal help).
	word bool
	// command: the tokens after <name> are a command (run), so only
	// `run --help` and `run <name> --help` ask for help.
	command bool
}

func hf(names, arg, desc string) helpFlag {
	return helpFlag{names: strings.Split(names, ","), arg: arg, desc: desc}
}

// tellFlags are tell's flags, which ask shares.
var tellFlags = []helpFlag{
	hf("file", "F", "read the message from file F (- for stdin) instead of the arguments"),
	hf("steer", "", "send even while the agent is mid-turn or stopped at a prompt: the text goes\ninto what it is doing, and there may be no separate turn to answer it"),
	hf("no-brief", "", "do not prepend the first-message brief"),
}

var intervalFlag = func(def string) helpFlag {
	return hf("interval", "D", "refresh period (Go duration; default "+def+")")
}

// commandHelp is the table. Aliases (list, ui) share their command's entry.
var commandHelp = map[string]*cmdHelp{
	"new": {usage: newUsage, word: true,
		about: "Create a terminal: an interactive shell with completion tracking, or a program terminal\n(--cmd, or an argv after --; driven with send/peek/wait, not run). A program terminal's\nJSON reports the program's pid and size while it runs, and exit {code|signal} once it ends.",
		flags: []helpFlag{
			hf("name", "N", "terminal name ([a-z0-9][a-z0-9_-]*, max 32 chars; default auto), or a\npath such as worker/lint to create it in that layer"),
			hf("cwd", "D", "working directory (default: the current one)"),
			hf("cmd", `"..."`, "run this shell command line instead of an interactive shell"),
			hf("size", "COLSxROWS", "start at this size, and return to it when nobody attached sizes it\n(e.g. 120x40; 160x200 lets peek --screen show a coding agent's whole recent turn)"),
			hf("env-stdin", "", "the program's environment is read from stdin as NUL-separated\nKEY=VALUE records, instead of inheriting this command's"),
			hf("bare", "", "add none of pairmux's own variables (PAIRMUX_*, TERM, TMUX) to the\nprogram's environment: it is not told it runs in a pairmux terminal"),
			hf("no-log", "", "keep no output history on disk (peek --screen, send, attach still work)"),
			hf("hold-output", "", "do not read the program's output until the first attach that sizes the\nterminal (attach or attach --stream), or until it exits; program terminals\nonly, built-in backend only"),
			hf("no-agent-hooks", "", "start claude, codex or agy (also behind alc) exactly as given: without it\nnew adds, for this run only, the flags that make the CLI report its turns\n(wait --turn, ask); "+AgentHooksEnv+"=0 does the same for every new"),
			hf("agent-hooks", "", "with --bare, only add flags. Keep every host argument and leave the files\nthey name untouched. Claude Code 2.1.76+ gets --plugin-dir. agy with its own\n--settings gets no hooks. The environment stays unchanged. With --no-log,\nhooks record turn events without the agent's words"),
		}},
	"run": {usage: runUsage, command: true,
		about: "Type one command into a shell terminal and block until it finishes, a prompt appears, or\nthe timeout passes (status running: not an error). The command is ONE quoted argument.\nThe reply carries cmd_id. Until that command's own completion mark arrives the\nterminal refuses another run (E_BUSY naming the id); wait <name> --done --cmd ID\nreturns that command's result.",
		flags: []helpFlag{
			hf("timeout", "D", "how long to block (Go duration; default 60s)"),
			hf("head", "N", "leading output lines to keep (default 50)"),
			hf("tail", "N", "trailing output lines to keep (default 200); the middle is in log --cmd"),
		}},
	"peek": {usage: peekUsage,
		about: "Show recent output and the derived status. Read-only: no lock, nothing recorded.",
		flags: []helpFlag{
			hf("screen", "", "the rendered screen (for full-screen programs) instead of the output tail;\n6+ blank rows in a row show as one \"… N blank rows …\" line"),
			hf("diff", "", "the screen rows that changed since this caller's previous --diff\n(falls back to --screen on --no-log terminals without saving a baseline)"),
			hf("as", "ID", "with --diff: whose previous look to compare with (default $PAIRMUX_PEEK_AS,\nthe pairmux terminal you run in, else default)"),
			hf("tail", "N", "output lines to show (default 60)"),
		}},
	"wait": {usage: waitUsage,
		about: "Block on names separated by spaces or commas. First wins unless --all is set. Without a\ncondition flag it waits for idle. A timeout is an outcome: its next hint is the retry.",
		flags: []helpFlag{
			hf("all", "", "gather ordered results for two or more names with --turn or --done alone\n(no --human or --notify). A block, failed turn or death returns early.\nWith --turn a pending-approval row also stops the wait. Use its --human\nhint separately. On timeout or interruption, next retries only waiting rows.\nCheck each row's next for journal warnings, including on done."),
			hf("turn", "", "the agent in the terminal ends its turn (returns its final message), or\nstops at a permission prompt (status blocked); if a hooked turn stays still\non screen for 30s by default (PAIRMUX_TURN_QUIET) without reporting its end,\nreturns status stable and closes the turn; without hooks on that terminal,\nits screen holding still for 2s"),
			hf("until", "RE", "with --turn: return only a turn whose final message matches RE (Go regular\nexpression, matched against the whole message). A turn that ends without\nmatching is passed over, for agents that end a turn while their command is\nstill running. If the screen then holds still for the turn-quiet window and\nno process the agent started since your message is still running (or the\nprocess table cannot be read), that turn is returned with until=unmatched.\nWith --note or --human and no --turn: pass over notes whose text does not match"),
			hf("idle", "MS", "output quiet for MS milliseconds and the shell idle (default 800)"),
			hf("stable", "MS", "the rendered screen unchanged for MS milliseconds (full-screen programs)"),
			hf("ignore-rows", "ROWS", "with --stable: rows left out (1-based, negative from the bottom, A..B)"),
			hf("ignore", "RE", "with --stable: text matching RE left out of every row"),
			hf("pattern", "RE", "new output matches the RE2 regex RE"),
			hf("note", "", "a note arrives (another agent's report, or a human's note)"),
			hf("human", "", "hand-off: a note or a decision on a held command, the prompt answered,\nor the command done"),
			hf("done", "", "the running (or next) command finishes; returns its exit code and cmd_id"),
			hf("cmd", "ID", "with --done: wait for command ID (the cmd_id of a run reply). One that has\nalready ended returns its recorded exit code and output at once and leaves\nany other pending command alone. An id this terminal never had is an error.\nWith --pattern the whole output of command ID is searched, also what it printed\nbefore this wait"),
			hf("after", "N", "with --cmd and --pattern: search only what follows N, the after of an\nearlier reply"),
			hf("notify", "", "summon the human: a desktop notification plus `pairmux notify` targets"),
			hf("timeout", "D", "overall deadline (Go duration; default 300s)"),
		}},
	"send": {usage: sendUsage,
		about: "Deliver text, then keys, then Enter, or send exact bytes. At least one flag is required.\nPolicy checks nonempty text and printable lines in --hex. A pending approval blocks both,\n--enter and key lists containing Enter, KPEnter, C-m or C-j. Other keys still work.",
		flags: []helpFlag{
			hf("text", "S", "literal text (no key names interpreted)"),
			hf("key", "K", "a named key, repeatable: Enter Escape Tab BTab (Shift+Tab) Space Up Down Left\nRight Home End PPage NPage BSpace DC F1-F12 C-a..C-z C-\\ C-] C-^ C-_ C-Space\nM-a..M-z; WheelUp WheelDown: one mouse wheel notch, for a program that enabled\nmouse reports (scrolls agents' TUIs back)"),
			hf("enter", "", "press Enter last"),
			hf("hex", "HEX...", "exact bytes instead: every argument up to the next flag is an even-length\nhex string (e.g. --hex 02 3a ff), sent concatenated with no key names, no newline\ntranslation and no UTF-8 check; not combined with the flags above"),
		}},
	"tell": {usage: tellUsage,
		about: "Send a message to a coding agent. Policy checks the text before the first-message brief.\nIf a bracketed paste does not appear, status is pasted and Enter is withheld. Otherwise\npairmux records the message before Enter. Failure at this step withholds Enter and returns\nE_INTERNAL. A submitted message is delivered if confirmed, otherwise sent.\nUse tell a,b TEXT or tell a,b --file F for several workers. Check each row's error and next.\nA pending-approval row with E_BUSY identifies an earlier request. Other deliveries proceed.",
		flags: tellFlags},
	"ask": {usage: askUsage,
		about: "tell, then wait --turn: one call that returns the agent's own final message (status\nturn-end), blocked when it stops at a permission prompt, or timeout (the hint resumes the\nwait without sending again). Without hooks on the terminal — or if a hooked turn holds\nstill on screen for 30s by default without reporting its end — it returns status stable\nwith the settled screen in output.\nUse one comma list, as in ask a,b TEXT or ask a,b --file F, to gather answers in results.\nEach delivery is independent. Check every row's error and next, even on success.\nA paste record failure withholds Enter. A pending-approval row with E_BUSY identifies an\nearlier request. Only submitted messages enter the wait. Never resend the whole batch.",
		flags: append(append([]helpFlag{}, tellFlags...),
			hf("until", "RE", "wait until a normal turn end's full final message matches the RE2 regex RE\n(see wait --turn --until)"),
			hf("timeout", "D", "how long to wait for the turn to end (Go duration; default 300s)"))},
	"hook": {usage: hookUsage,
		about: "What the hooks new installs for an agent CLI run. Not typed by hand: it reads the CLI's\nhook payload, records the turn event on the terminal it runs in, prints nothing, exits 0."},
	"log": {usage: logUsage,
		about: "Read retained output. With no flag: a bounded recent view (last 500 lines). The selectors\nare complete and mutually exclusive.",
		flags: []helpFlag{
			hf("cmd", "N", "the full output of command N, with its status and, once ended, exit_code"),
			hf("grep", "RE", "every line matching RE, with its line number"),
			hf("range", "A:B", "lines A to B (1-based, inclusive; A:end to the end)"),
		}},
	"ls": {usage: lsUsage, word: true,
		about: "List terminals with status, mode, command, lock holder, unseen notes and last activity.\nA bare ls at a person's interactive terminal opens the tui instead. list is an alias.",
		flags: []helpFlag{
			hf("tree,r", "", "also list every layer below, each row addressed by its path"),
			hf("plain", "", "print the listing even at an interactive terminal"),
		}},
	"kill": {usage: killUsage,
		about: "Kill a terminal, or every managed terminal. Journals are kept; prune reclaims them.",
		flags: []helpFlag{
			hf("all", "", "kill every terminal on this endpoint"),
			hf("server", "", "with --all only: also stop this endpoint's multiplexer server, and return\nonce it is gone (built-in: archived crash logs stay). On tmux a server\nholding windows pairmux does not manage is refused, nothing killed"),
		}},
	"prune": {usage: pruneUsage,
		about: "Delete the retained journals of dead terminals and the .prev archives of reused names.\nA live terminal loses only its .prev archive. Pruned history cannot be recovered.",
		flags: []helpFlag{
			hf("older-than", "D", "only those last active longer ago than D (Go duration, or 7d)"),
			hf("dry-run", "", "list what would be pruned; remove nothing"),
		}},
	"attach": {usage: attachUsage,
		about: "Take over a terminal (needs an interactive terminal). With no name, the built-in\n" +
			"backend picks the only live terminal. tmux opens the current window.\n\n" +
			"Built-in keys (also with --ignore-size):\n" +
			"  Ctrl-b ?       show help (press d, s, n or r there, or another key to close)\n" +
			"  Ctrl-b d       detach and leave the program running\n" +
			"  Ctrl-b n       leave a note for the agent (Enter saves, Esc cancels)\n" +
			"  Ctrl-b s       open or return to the session manager (unless --quiet)\n" +
			"  Ctrl-b r       redraw the screen\n" +
			"  Ctrl-b Ctrl-b  send Ctrl-b to the program\n\n" +
			"tmux uses your prefix (default Ctrl-b). Prefix d detaches. If ? still has its\n" +
			"default binding, prefix ? opens a menu (N for a note, ? for all tmux keys).\n" +
			"PAIRMUX_ATTACH_HINT=0 disables the initial hint and tmux menu. Set it to 1 to\n" +
			"show them even with --quiet.",
		flags: []helpFlag{
			hf("ignore-size", "", "never resize the terminal for this window: watch it from a smaller or larger\nwindow without changing its size for whoever else is attached (or for the agent);\nthe screen is shown clipped to the window's top-left corner, or padded"),
			hf("quiet", "", "hide the initial hint and print nothing after the attach ends"),
			hf("stream", "", "receive the program's output as it wrote it, never a redraw of the screen\n(one synchronisation frame aside); no Ctrl-b prefix, no screen switch of its\nown; ends when the program exits or on a signal; implies --quiet; built-in only"),
		}},
	"watch": {usage: watchUsage, word: true,
		about: "A live dashboard of every terminal until Ctrl-C (!! awaiting input, xx dead).",
		flags: []helpFlag{intervalFlag("2s")}},
	"tui": {usage: tuiUsage, word: true,
		about: "The interactive session manager: the layer tree, a preview, and keys to attach, create,\nkill, prune, note and send (? lists them). ui is an alias.",
		flags: []helpFlag{intervalFlag("1s")}},
	"events": {usage: eventsUsage, word: true,
		about: "Report fleet changes: a JSON-lines stream (pairmux.events.v1) until interrupted, or with\n--wait one pairmux.v1 envelope after the first change.",
		flags: []helpFlag{
			hf("tree,r", "", "also follow every layer below"),
			hf("wait", "", "return one envelope after the first change (default timeout 10m)"),
			hf("status", "S,S", "only changes into these states: running idle awaiting-input dead\npending-approval (removals always pass)"),
			hf("max", "N", "stop after N changes"),
			hf("timeout", "D", "stop after D (Go duration)"),
			intervalFlag("1s"),
			hf("no-snapshot", "", "skip the stream's first snapshot line"),
			hf("exit-with-parent", "", "stop once the process that started events has exited"),
		}},
	"note": {usage: noteUsage,
		about: "Leave a message for the agent driving a terminal. It sees it in the notes of its next\nrun or peek, or wakes on it in wait --human / --note. With interactive stdin and stdout,\nomit the text to enter one line at a prompt. An empty line cancels."},
	"report": {usage: reportUsage,
		about: "From inside a pairmux terminal: leave a note on it in the layer that owns it, which the\nowner wakes on with wait <name> --note. Outside a terminal it fails.",
		flags: []helpFlag{hf("file", "F", "read the report from file F (- for stdin) instead of the arguments")}},
	"notify": {usage: notifyUsage, word: true, text: notifyHelp},
	"approve": {usage: approveUsage,
		about: "Run the command an approval policy held back on a terminal (or deliver the held send),\nand wake the agent waiting on it. A person only: refused in an agent context.",
		flags: []helpFlag{hf("id", "ID", "approve only this request (see approval.id in pairmux --json ls)")}},
	"deny": {usage: denyUsage,
		about: "Drop the held-back command; the reason reaches the waiting agent as a note. From an agent\ncontext it is recorded as withdrawn, not as a human's denial.",
		flags: []helpFlag{hf("id", "ID", "deny only this request")}},
	"policy": {usage: policyUsage, word: true,
		about: "The approval policy file: show it (default), check which rule a command matches (nothing\nis run), or init it with starter rules. Path: $PAIRMUX_POLICY, else the pairmux config dir.\nChecks run, send --text, printable lines in send --hex, tell and ask before the brief,\nand the initial program in new --cmd or new --. This guardrail for cooperating agents\ndoes not sandbox programs or combine separate calls."},
	"doctor": {usage: doctorUsage, word: true,
		about: "Probe the backend, the state directory, shell integration per shell, installed coding\nagent CLIs (claude, codex, agy), the approval policy, notifications and the off-desk\nnotify targets. Show paths to current and previous built-in logs when present."},
	"update": {usage: updateUsage, word: true,
		about: "Reinstall the running uv tool installation of pairmux from PyPI (latest stable release).\nNo flags. Other installs (Homebrew, RPM, pipx, manual) use their own manager."},
	"skill": {usage: skillUsage, word: true,
		about: "Install the embedded agent skill. A named target is created; -t all installs only into\nagent directories that exist. -t cursor is project-relative (.cursor/skills); for the\nuser-level Cursor skill and MCP registration use pairmux setup.",
		flags: []helpFlag{
			hf("target,t", "T", "claude-code (default), codex, cursor, ... or all"),
			hf("dry-run", "", "print what would be written; write nothing"),
		}},
	"setup": {usage: setupUsage, word: true, text: setupHelp,
		flags: []helpFlag{
			hf("agent,target,t", "A", ""), hf("mcp", "", ""), hf("no-mcp", "", ""), hf("no-skill", "", ""),
			hf("yes,y", "", ""), hf("dry-run", "", ""),
		}},
	"mcp": {usage: mcpUsage, word: true,
		about: "Serve the pairmux tools over MCP (newline-delimited JSON-RPC on stdio) until the client\nhangs up. Configure the client to run: pairmux mcp serve\nWith a pairmux command after --, run that one as the client would, print its JSON reply\nand exit: pairmux mcp serve --layer NAME -- ls",
		flags: []helpFlag{hf("layer", "NAME", "give this client a layer of its own: it drives only the terminals it opens there,\nand you address them as NAME/<terminal>")}},
	"export": {usage: exportUsage, text: exportHelp,
		flags: []helpFlag{
			hf("cast", "", ""), hf("html", "", ""), hf("output,o", "FILE", ""), hf("force", "", ""),
			hf("max-size", "SIZE", ""), hf("cmd", "N", ""), hf("range", "A:B", ""), hf("prev", "", ""),
			hf("idle-limit", "D", ""), hf("size", "COLSxROWS", ""), hf("redact", "RE", ""),
			hf("keep-identity", "", ""), hf("no-redact", "", ""),
		}},
	"version": {usage: versionUsage, word: true, about: "Print the version."},
	"help":    {usage: helpUsage, word: true, about: "Print the command list, or one command's help."},
}

func init() {
	commandHelp["list"] = commandHelp["ls"]
	commandHelp["ui"] = commandHelp["tui"]
}

// helpRequested reports whether args (a command's arguments, globals already
// stripped) ask for that command's help. It scans flag tokens up to "--",
// skipping the values of the command's value flags, so `send t --text --help`
// still sends "--help".
func (h *cmdHelp) helpRequested(args []string) bool {
	values := map[string]bool{}
	for _, fl := range h.flags {
		if fl.arg != "" {
			for _, n := range fl.names {
				values[n] = true
			}
		}
	}
	positional, asked := 0, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--help" || a == "-h" {
			asked = true
			continue
		}
		if len(a) > 1 && a[0] == '-' {
			if name, _, hasVal := splitFlag(a); values[name] && !hasVal {
				i++
			}
			continue
		}
		if positional == 0 && h.word && a == "help" {
			asked = true
		}
		positional++
	}
	// run: with a command as well as a name, --help is one of its tokens.
	return asked && (!h.command || positional <= 1)
}

// render returns the help text, ending in a newline.
func (h *cmdHelp) render() string {
	var b strings.Builder
	b.WriteString("usage: " + h.usage + "\n\n")
	if h.text != "" {
		b.WriteString(h.text)
		return b.String()
	}
	b.WriteString(h.about + "\n")
	if len(h.flags) > 0 {
		b.WriteString("\n")
	}
	for _, fl := range h.flags {
		var names []string
		for _, n := range fl.names {
			if len(n) == 1 {
				names = append(names, "-"+n)
			} else {
				names = append(names, "--"+n)
			}
		}
		left := "  " + strings.Join(names, ", ")
		if fl.arg != "" {
			left += " " + fl.arg
		}
		const col = 22
		lines := strings.Split(fl.desc, "\n")
		if len(left) >= col {
			b.WriteString(left + "\n" + strings.Repeat(" ", col))
		} else {
			b.WriteString(left + strings.Repeat(" ", col-len(left)))
		}
		b.WriteString(lines[0] + "\n")
		for _, l := range lines[1:] {
			b.WriteString(strings.Repeat(" ", col) + l + "\n")
		}
	}
	b.WriteString("\npairmux help lists every command and the global flags (--json, --socket).\n")
	return b.String()
}

// helpFor answers a help request for cmd, if args make one. Plain text in
// every mode, exit 0.
func (c *Ctx) helpFor(cmd string, args []string) (int, bool) {
	h := commandHelp[cmd]
	if h == nil || !h.helpRequested(args) {
		return 0, false
	}
	io.WriteString(c.Stdout, h.render())
	return 0, true
}

// isHelpRequest reports whether rest (globals stripped) asks for help: the
// top-level help, `help <cmd>`, or `<cmd> --help`. Such a request needs no
// multiplexer and is never refused by scope.
func isHelpRequest(rest []string) bool {
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return false
	}
	switch rest[0] {
	case "help", "--help", "-h":
		return true
	}
	h := commandHelp[rest[0]]
	return h != nil && h.helpRequested(rest[1:])
}

// cmdHelpCommand is `pairmux help [command]`.
func (c *Ctx) cmdHelpCommand(args []string) int {
	if len(args) > 0 {
		if h := commandHelp[args[0]]; h != nil {
			io.WriteString(c.Stdout, h.render())
			return 0
		}
		return c.unknownCmd(args[0])
	}
	c.printHelp()
	return 0
}
