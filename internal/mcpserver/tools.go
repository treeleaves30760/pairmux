package mcpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type toolDefinition struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations annotations    `json:"annotations"`
}

type annotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type tool struct {
	definition toolDefinition
	build      func(arguments) ([]string, error)
}

type arguments map[string]json.RawMessage

// terminalRef describes a terminal argument: a name in the configured layer,
// or a path into a layer below it.
const terminalRef = "Existing pairmux terminal name, or a path such as worker/tests for terminal tests in the layer worker drives."

func tools() []tool {
	stringProperty := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	integerProperty := func(description string, minimum int) map[string]any {
		return map[string]any{"type": "integer", "minimum": minimum, "description": description}
	}
	booleanProperty := func(description string) map[string]any {
		return map[string]any{"type": "boolean", "description": description}
	}

	return []tool{
		{
			definition: toolDefinition{
				Name:        "pairmux_new",
				Title:       "Create pairmux terminal",
				Description: "Create a tmux-backed pairmux terminal. The optional command starts a program immediately and may have arbitrary side effects; obtain user approval when appropriate.",
				InputSchema: objectSchema(map[string]any{
					"name":    stringProperty("Terminal name; omit to auto-generate one. A path such as worker/tests creates it in the layer worker drives."),
					"cwd":     stringProperty("Initial working directory."),
					"command": stringProperty("Program command for a program terminal instead of an interactive shell."),
				}),
				Annotations: annotations{DestructiveHint: true, OpenWorldHint: true},
			},
			build: buildNew,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_run",
				Title:       "Run command in terminal",
				Description: "Run a shell command in an existing pairmux terminal and block until it completes, needs input, or reaches the timeout. Commands can modify files, invoke networks, or perform other arbitrary side effects; obtain user approval when appropriate. When the user's pairmux approval policy holds the command back, the result has status pending-approval and nothing was run: block with pairmux_wait (human=true, notify=true, timeout 600s): when the human approves, the wait follows the command to completion and returns done with its exit code (approved only in the rare case it cannot find the command's start; read it with pairmux_log); otherwise denied (refused by the human) or withdrawn (an agent dropped the request; the human never decided). Do not retry it or run it another way.",
				InputSchema: objectSchema(map[string]any{
					"terminal": stringProperty(terminalRef),
					"command":  stringProperty("Shell command string to run in the terminal."),
					"timeout":  stringProperty("Maximum blocking duration as a Go duration, for example 30s or 5m."),
					"head":     integerProperty("Leading output lines to retain.", 0),
					"tail":     integerProperty("Trailing output lines to retain.", 0),
				}, "terminal", "command"),
				Annotations: annotations{DestructiveHint: true, OpenWorldHint: true},
			},
			build: buildRun,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_peek",
				Title:       "Inspect terminal",
				Description: "Read recent output and derived status from a pairmux terminal without blocking or taking its writer lock.",
				InputSchema: objectSchema(map[string]any{
					"terminal": stringProperty(terminalRef),
					"screen":   booleanProperty("Capture the live tmux viewport instead of the journal tail."),
					"diff":     booleanProperty("Capture the live screen but return only the rows that changed since this agent's previous diff of this terminal, numbered, under a one-line summary (detected scrolls are reported as such). The first call, or one after a resize, clear or mostly new screen, returns the full screen and says so. Implies screen."),
					"as":       stringProperty("Name of the caller whose diff baseline to use; defaults to one per MCP server, so normally omit it."),
					"tail":     integerProperty("Number of journal-tail lines to return.", 1),
				}, "terminal"),
				Annotations: annotations{ReadOnlyHint: true, IdempotentHint: true},
			},
			build: buildPeek,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_wait",
				Title:       "Wait for terminal condition",
				Description: "Block until the configured completion, idle, screen-stable, output-pattern, note, or human-handoff condition is met, a terminal dies, or the timeout expires. With several terminals the first wins by default. With all=true, read results in target order and follow next to resume only outstanding waits. Default and explicit idle waits also return when the program needs input. Any number of agents may wait on one terminal at once, so done is a broadcast every subscriber wakes on. Setting notify summons the human: a desktop notification plus any off-desk targets they configured (pairmux notify), with each outcome reported in notified.",
				InputSchema: objectSchema(map[string]any{
					"terminal":    stringProperty(terminalRef + " For several terminals, use one comma list from the same layer, e.g. api,web."),
					"all":         booleanProperty("Gather two or more distinct terminals with turn or done alone (plus optional until with turn). Returns gathered, timeout, or the first blocked, turn-failed or dead terminal. A turn gather also stops for pending-approval. Follow that row's human wait separately. Check each row's next for warnings. Waiting rows are still outstanding. Omit human, notify and other conditions."),
					"turn":        booleanProperty("Wait for the coding agent in the terminal to end its turn, as its own CLI reports it (Claude Code, Codex and agy started by pairmux_new report turns; the pairmux_new result says hooks active). Returns turn-end with the agent's final message as output, turn-failed, or blocked when the agent stopped to ask for permission. A turn that already ended since your last input returns at once. With no hooks it falls back to the screen going quiet and says so."),
					"until":       stringProperty("With turn=true: Go regular expression matched against each normal turn end's full final message. Non-matching turn ends are passed over until a matching end arrives (until=matched) or the screen holds still for the turn-quiet window with no process the agent started since your message still running (until=unmatched; detached jobs are not seen, and where the process table cannot be read the still screen alone decides). With note or human and no turn: notes whose text does not match are passed over."),
					"note":        booleanProperty("Wait for a note event on the terminal and nothing else. This is the signal a program in the pane leaves with `pairmux note` — an agent's own stop hook, or a human — so it is the way to wait for another agent's turn to end without guessing from the screen."),
					"idle_ms":     integerProperty("Required output-quiescence interval in milliseconds.", 1),
					"stable_ms":   integerProperty("Wait until the rendered screen text has been unchanged for this many milliseconds. Use it for full-screen programs (another agent's terminal UI) that keep writing bytes while nothing visibly changes, where idle_ms may never fire. A visible spinner or timer counts as change; exclude rows that change while idle with ignore_rows or ignore. Cursor movement and colour never count.", 1),
					"ignore_rows": stringProperty("With stable_ms: screen rows to leave out of the comparison, 1-based from the top or negative from the bottom, single or ranges, e.g. -1 or 1..2,-3..-1."),
					"ignore":      stringProperty("With stable_ms: RE2 regular expression whose matches are removed from every row before comparing, e.g. [0-9]+ to ignore changing numbers."),
					"pattern":     stringProperty("RE2 regular expression matched against new shaped output."),
					"human":       booleanProperty("Hand off to a human: wait for a note, or for the prompt the handoff was about to be answered. Also wakes on a human's decision about a command the approval policy held back. Withholds output, so a secret typed into the pane is never quoted back."),
					"done":        booleanProperty("Wait for the running command to finish, or for the next one when the terminal is idle. Reports its exit code. Shell terminals only."),
					"command_id":  integerProperty("With done=true and one terminal: the cmd_id of a run reply, to wait for that command. If it has ended, its recorded result comes at once. With pattern, its whole output is searched, also what it printed before this wait.", 1),
					"after":       integerProperty("With command_id and pattern: search only what follows this position, the after of an earlier reply.", 1),
					"notify":      booleanProperty("Summon the human, best-effort: a desktop notification plus the off-desk targets they configured (phone/chat push or a command). Sends only the terminal name, its project (the basename of the directory it was created in), the host name and the attach command. The result's notified field reports each delivery."),
					"timeout":     stringProperty("Overall deadline as a Go duration, for example 300s."),
				}, "terminal"),
				Annotations: annotations{OpenWorldHint: true},
			},
			build: buildWait,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_send",
				Title:       "Send terminal input",
				Description: "Send literal text, named tmux keys, and/or Enter to a live program, or instead exact bytes given as hex. Input can confirm destructive actions or expose secrets; never guess or send credentials. The approval policy checks text and printable lines in hex, one call at a time. Named keys are not matched. While approval is pending, Enter and submit keys are blocked too. On pending-approval nothing was sent. Wait with pairmux_wait (human=true, notify=true, timeout 600s), which returns approved (the input was sent), denied, or withdrawn. A partial delivery wakes it with a human-done warning. Check the screen before taking any action.",
				InputSchema: objectSchema(map[string]any{
					"terminal": stringProperty(terminalRef),
					"text":     stringProperty("Literal text to send without shell expansion."),
					"keys": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"minItems":    1,
						"description": "Named tmux keys, sent in order: Enter, Escape, Up, C-c, BTab (Shift+Tab) and so on; an unknown name is refused with the full list. WheelUp/WheelDown send one mouse-wheel notch, for a program that enabled mouse reports (scrolls a coding agent's terminal UI back).",
					},
					"enter": booleanProperty("Append an Enter key."),
					"hex": map[string]any{
						"type":        "string",
						"pattern":     `^(?:[0-9A-Fa-f]{2})+$`,
						"description": "Exact bytes as hex (e.g. 023a for Ctrl-B then ':'): no key names, no newline translation, no UTF-8 requirement. Not combined with text, keys or enter.",
					},
				}, "terminal"),
				Annotations: annotations{DestructiveHint: true, OpenWorldHint: true},
			},
			build: buildSend,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_ask",
				Title:       "Message a coding agent",
				Description: "Send a message to the coding agent (Claude Code, Codex, agy) running in a terminal and block until its turn ends, returning its final message as output: status turn-end, turn-failed, or blocked when it stopped to ask for permission (answer with pairmux_send, or hand off to the human; never approve what you were not asked to). The message is delivered as one paste and submitted, so multi-line text arrives whole; pairmux_send with enter is not reliable for an agent's input box. The first message to a terminal is prefixed with one paragraph telling the agent where it is and to end with DONE, BLOCKED or QUESTION. Refused with E_BUSY while the agent is mid-turn or at a permission prompt, where the text would be taken as an answer: wait with pairmux_wait (turn=true), or set steer to interrupt on purpose. For several terminals, use one comma list. Each delivery is independent. Check status, error and next on every results row. A paste record failure withholds Enter. A pending-approval row with E_BUSY identifies an earlier request. If a wait fails after delivery, follow next without resending. By default gather submitted turns, returning early on blocked, pending-approval, turn-failed or dead. Set wait=false for delivery results only, then use pairmux_wait with turn=true and all=true for several outstanding answers. A turn ending is not the task being done: read the final message. Text matching the user's approval policy is held back like any other input.",
				InputSchema: objectSchema(map[string]any{
					"terminal": stringProperty(terminalRef + " Use one comma list from the same layer, e.g. api,web, to send the same message to each."),
					"no_brief": booleanProperty("Omit the introductory paragraph on each terminal's first message."),
					"message":  stringProperty("The message, as you would type it to the agent. Line breaks are kept."),
					"wait":     booleanProperty("Block until the agent's turn ends (default true). False returns once the message is delivered."),
					"steer":    booleanProperty("Deliver even though the agent is mid-turn or at a prompt. Most CLIs take it as steering for the turn in progress; at a permission prompt it is taken as a refusal with feedback."),
					"until":    stringProperty("With wait (default true): Go regular expression matched against each normal turn end's full final message, passing over interim ends until one matches (until=matched) or the screen holds still for the turn-quiet window with no process the agent started since your message still running (until=unmatched; detached jobs are not seen, and where the process table cannot be read the still screen alone decides)."),
					"timeout":  stringProperty("With wait, shared deadline after delivery as a Go duration, for example 10m."),
				}, "terminal", "message"),
				Annotations: annotations{DestructiveHint: true, OpenWorldHint: true},
			},
			build: buildAsk,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_log",
				Title:       "Read terminal journal",
				Description: "Read the shaped pairmux journal tail, one recorded command, regex matches, or a 1-based inclusive line range.",
				InputSchema: objectSchema(map[string]any{
					"terminal":   stringProperty(terminalRef),
					"command_id": integerProperty("Recorded command number to read.", 1),
					"grep":       stringProperty("RE2 regular expression used to filter journal lines."),
					"range": map[string]any{
						"type":        "string",
						"pattern":     `^[1-9][0-9]*:(?:[1-9][0-9]*|end)$`,
						"description": "1-based inclusive shaped-line range A:B or A:end.",
					},
				}, "terminal"),
				Annotations: annotations{ReadOnlyHint: true, IdempotentHint: true},
			},
			build: buildLog,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_ls",
				Title:       "List pairmux terminals",
				Description: "List terminals on the configured pairmux socket with status, mode, command, notes, lock holder, and last activity. With tree, also list every layer below — the sub-agents your terminals drive, and theirs — each row carrying the path that addresses it.",
				InputSchema: objectSchema(map[string]any{
					"tree": booleanProperty("Include the terminals of every layer below, with their paths."),
				}),
				Annotations: annotations{ReadOnlyHint: true, IdempotentHint: true},
			},
			build: buildLs,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_events",
				Title:       "Wait for a fleet change",
				Description: "Block until a terminal in your fleet appears, disappears, or changes state (running, idle, awaiting-input, dead; also its command, lock, unread notes or child layer), then return what changed and what to do about it. With tree it watches every layer below too — the agents your terminals drive and theirs. Use it to supervise several workers at once instead of polling ls or waiting on each one. Output activity alone is not a change.",
				InputSchema: objectSchema(map[string]any{
					"tree":    booleanProperty("Watch the terminals of every layer below as well, addressed by path."),
					"status":  stringProperty("Only report changes that leave a terminal in one of these states, comma-separated: running, idle, awaiting-input, dead. For example awaiting-input,dead."),
					"max":     integerProperty("Return after this many changes instead of the first.", 1),
					"timeout": stringProperty("Overall deadline as a Go duration, for example 10m. Defaults to 10m."),
				}),
				Annotations: annotations{ReadOnlyHint: true, OpenWorldHint: true},
			},
			build: buildEvents,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_kill",
				Title:       "Kill pairmux terminal",
				Description: "Kill one pairmux terminal, or every managed terminal on the configured socket. Journals are retained. Killing active programs can lose in-memory work and requires user approval.",
				InputSchema: objectSchema(map[string]any{
					"terminal": stringProperty("Terminal to kill; mutually exclusive with all."),
					"all":      booleanProperty("Kill every managed terminal on the socket; mutually exclusive with terminal."),
					"server":   booleanProperty("With all=true only: also stop the socket's multiplexer server and return once it is gone (refused on a tmux server holding windows pairmux does not manage)."),
				}),
				Annotations: annotations{DestructiveHint: true},
			},
			build: buildKill,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_note",
				Title:       "Leave human note",
				Description: "Append a human-visible coordination note to a pairmux terminal journal.",
				InputSchema: objectSchema(map[string]any{
					"terminal": stringProperty(terminalRef),
					"text":     stringProperty("Note text."),
				}, "terminal", "text"),
				Annotations: annotations{},
			},
			build: buildNote,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_report",
				Title:       "Report to your owner",
				Description: "From inside a pairmux terminal, leave a note on that terminal in the layer that owns it — how a sub-agent tells the agent that created it a turn is done. It is the only way to address anything above your own layer; the owner reads it in its next reply or wakes on it with wait note=true.",
				InputSchema: objectSchema(map[string]any{
					"text": stringProperty("What to tell the owner. Never include secrets."),
				}, "text"),
				Annotations: annotations{},
			},
			build: buildReport,
		},
		{
			definition: toolDefinition{
				Name:        "pairmux_doctor",
				Title:       "Diagnose pairmux",
				Description: "Probe tmux, state-directory, shell integration, and notification support using an isolated live check.",
				InputSchema: objectSchema(nil),
				Annotations: annotations{IdempotentHint: true},
			},
			build: buildNoArgs("doctor"),
		},
	}
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func buildNew(a arguments) ([]string, error) {
	if err := a.allow("name", "cwd", "command"); err != nil {
		return nil, err
	}
	argv := []string{"new"}
	for _, field := range []struct{ property, flag string }{{"name", "--name"}, {"cwd", "--cwd"}, {"command", "--cmd"}} {
		if value, present, err := a.optionalString(field.property); err != nil {
			return nil, err
		} else if present {
			argv = append(argv, field.flag, value)
		}
	}
	return argv, nil
}

func buildRun(a arguments) ([]string, error) {
	if err := a.allow("terminal", "command", "timeout", "head", "tail"); err != nil {
		return nil, err
	}
	terminal, err := a.terminalRef()
	if err != nil {
		return nil, err
	}
	command, err := a.requiredString("command")
	if err != nil {
		return nil, err
	}
	argv := []string{"run", terminal}
	if timeout, present, err := a.optionalString("timeout"); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--timeout", timeout)
	}
	for _, field := range []struct{ property, flag string }{{"head", "--head"}, {"tail", "--tail"}} {
		if value, present, err := a.optionalInt(field.property, 0); err != nil {
			return nil, err
		} else if present {
			argv = append(argv, field.flag, strconv.Itoa(value))
		}
	}
	return append(argv, "--", command), nil
}

func buildPeek(a arguments) ([]string, error) {
	if err := a.allow("terminal", "screen", "diff", "as", "tail"); err != nil {
		return nil, err
	}
	terminal, err := a.terminalRef()
	if err != nil {
		return nil, err
	}
	screen, screenPresent, err := a.optionalBool("screen")
	if err != nil {
		return nil, err
	}
	tail, tailPresent, err := a.optionalInt("tail", 1)
	if err != nil {
		return nil, err
	}
	if screen && tailPresent {
		return nil, fmt.Errorf("screen and tail are mutually exclusive")
	}
	diff, _, err := a.optionalBool("diff")
	if err != nil {
		return nil, err
	}
	as, asPresent, err := a.optionalString("as")
	if err != nil {
		return nil, err
	}
	if diff && tailPresent {
		return nil, fmt.Errorf("diff and tail are mutually exclusive")
	}
	if asPresent && !diff {
		return nil, fmt.Errorf("as applies only with diff")
	}
	argv := []string{"peek", terminal}
	if diff {
		argv = append(argv, "--diff")
		if asPresent {
			argv = append(argv, "--as", as)
		}
	} else if screenPresent && screen {
		argv = append(argv, "--screen")
	}
	if tailPresent {
		argv = append(argv, "--tail", strconv.Itoa(tail))
	}
	return argv, nil
}

func buildWait(a arguments) ([]string, error) {
	if err := a.allow("terminal", "idle_ms", "stable_ms", "ignore_rows", "ignore", "pattern", "note", "turn", "until", "human", "done", "command_id", "after", "notify", "all", "timeout"); err != nil {
		return nil, err
	}
	terminal, err := a.terminalRef()
	if err != nil {
		return nil, err
	}
	argv := []string{"wait", terminal}
	if idle, present, err := a.optionalInt("idle_ms", 1); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--idle", strconv.Itoa(idle))
	}
	stable, stablePresent, err := a.optionalInt("stable_ms", 1)
	if err != nil {
		return nil, err
	}
	if stablePresent {
		argv = append(argv, "--stable", strconv.Itoa(stable))
	}
	for _, field := range []struct{ property, flag string }{{"ignore_rows", "--ignore-rows"}, {"ignore", "--ignore"}} {
		value, present, err := a.optionalString(field.property)
		if err != nil {
			return nil, err
		}
		if present && !stablePresent {
			return nil, fmt.Errorf("%s applies only with stable_ms", field.property)
		}
		if present {
			argv = append(argv, field.flag, value)
		}
	}
	if pattern, present, err := a.optionalString("pattern"); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--pattern", pattern)
	}
	untilApplies := false
	for _, field := range []struct{ property, flag string }{{"note", "--note"}, {"turn", "--turn"}, {"human", "--human"}, {"done", "--done"}, {"notify", "--notify"}, {"all", "--all"}} {
		if value, _, err := a.optionalBool(field.property); err != nil {
			return nil, err
		} else if value {
			untilApplies = untilApplies || slices.Contains([]string{"turn", "note", "human"}, field.property)
			argv = append(argv, field.flag)
		}
	}
	for _, field := range []struct{ property, flag string }{{"command_id", "--cmd"}, {"after", "--after"}} {
		if value, present, err := a.optionalInt(field.property, 1); err != nil {
			return nil, err
		} else if present {
			argv = append(argv, field.flag, strconv.Itoa(value))
		}
	}
	if until, present, err := a.optionalString("until"); err != nil {
		return nil, err
	} else if present {
		if !untilApplies {
			return nil, fmt.Errorf("until applies only with turn, note or human")
		}
		argv = append(argv, "--until", until)
	}
	if timeout, present, err := a.optionalString("timeout"); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--timeout", timeout)
	}
	return argv, nil
}

func buildSend(a arguments) ([]string, error) {
	if err := a.allow("terminal", "text", "keys", "enter", "hex"); err != nil {
		return nil, err
	}
	terminal, err := a.terminalRef()
	if err != nil {
		return nil, err
	}
	argv := []string{"send", terminal}
	if hexText, present, err := a.optionalString("hex"); err != nil {
		return nil, err
	} else if present {
		for _, other := range []string{"text", "keys", "enter"} {
			if _, ok := a[other]; ok {
				return nil, fmt.Errorf("hex cannot be combined with text, keys or enter")
			}
		}
		if err := positional("hex", hexText); err != nil {
			return nil, err
		}
		return append(argv, hexArgv(hexText)...), nil
	}
	actions := 0
	if text, present, err := a.optionalString("text"); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--text", text)
		actions++
	}
	if keys, present, err := a.optionalStrings("keys"); err != nil {
		return nil, err
	} else if present {
		if len(keys) == 0 {
			return nil, fmt.Errorf("keys must contain at least one key")
		}
		for _, key := range keys {
			argv = append(argv, "--key", key)
		}
		actions++
	}
	if enter, _, err := a.optionalBool("enter"); err != nil {
		return nil, err
	} else if enter {
		argv = append(argv, "--enter")
		actions++
	}
	if actions == 0 {
		return nil, fmt.Errorf("send needs text, keys, or enter=true")
	}
	return argv, nil
}

// hexArgv is send's --hex followed by the hex text in pieces of at most 32 KiB
// (cut at even offsets, so each piece is whole bytes): Linux limits one
// argument to 128 KiB. An odd-length or non-hex text is passed on as it is
// for the CLI to reject.
func hexArgv(h string) []string {
	argv := []string{"--hex"}
	const piece = 32 << 10
	for len(h) > piece {
		argv = append(argv, h[:piece])
		h = h[piece:]
	}
	return append(argv, h)
}

func buildLog(a arguments) ([]string, error) {
	if err := a.allow("terminal", "command_id", "grep", "range"); err != nil {
		return nil, err
	}
	terminal, err := a.terminalRef()
	if err != nil {
		return nil, err
	}
	argv := []string{"log", terminal}
	selectors := 0
	if id, present, err := a.optionalInt("command_id", 1); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--cmd", strconv.Itoa(id))
		selectors++
	}
	for _, field := range []struct{ property, flag string }{{"grep", "--grep"}, {"range", "--range"}} {
		if value, present, err := a.optionalString(field.property); err != nil {
			return nil, err
		} else if present {
			argv = append(argv, field.flag, value)
			selectors++
		}
	}
	if selectors > 1 {
		return nil, fmt.Errorf("command_id, grep, and range are mutually exclusive")
	}
	return argv, nil
}

func buildKill(a arguments) ([]string, error) {
	if err := a.allow("terminal", "all", "server"); err != nil {
		return nil, err
	}
	terminal, terminalPresent, err := a.optionalString("terminal")
	if err != nil {
		return nil, err
	}
	if terminalPresent {
		if err := positional("terminal", terminal); err != nil {
			return nil, err
		}
	}
	all, _, err := a.optionalBool("all")
	if err != nil {
		return nil, err
	}
	if all == terminalPresent {
		return nil, fmt.Errorf("provide exactly one of terminal or all=true")
	}
	server, _, err := a.optionalBool("server")
	if err != nil {
		return nil, err
	}
	if server && !all {
		return nil, fmt.Errorf("server=true requires all=true")
	}
	if all && server {
		return []string{"kill", "--all", "--server"}, nil
	}
	if all {
		return []string{"kill", "--all"}, nil
	}
	return []string{"kill", terminal}, nil
}

// maxAskMessage bounds the message pairmux_ask passes on.
const maxAskMessage = 96 << 10

func buildAsk(a arguments) ([]string, error) {
	if err := a.allow("terminal", "message", "wait", "steer", "no_brief", "until", "timeout"); err != nil {
		return nil, err
	}
	terminal, err := a.terminalRef()
	if err != nil {
		return nil, err
	}
	message, err := a.requiredString("message")
	if err != nil {
		return nil, err
	}
	// The message travels as one argument, and Linux takes none over 128 KiB.
	if len(message) > maxAskMessage {
		return nil, fmt.Errorf("message is over %d KiB: write it to a file the agent can read and send its path", maxAskMessage>>10)
	}
	verb := "ask"
	if wait, present, err := a.optionalBool("wait"); err != nil {
		return nil, err
	} else if present && !wait {
		verb = "tell"
	}
	argv := []string{verb, terminal}
	if steer, _, err := a.optionalBool("steer"); err != nil {
		return nil, err
	} else if steer {
		argv = append(argv, "--steer")
	}
	if noBrief, _, err := a.optionalBool("no_brief"); err != nil {
		return nil, err
	} else if noBrief {
		argv = append(argv, "--no-brief")
	}
	if until, present, err := a.optionalString("until"); err != nil {
		return nil, err
	} else if present {
		if verb == "tell" {
			return nil, fmt.Errorf("until applies only when wait is true")
		}
		argv = append(argv, "--until", until)
	}
	if timeout, present, err := a.optionalString("timeout"); err != nil {
		return nil, err
	} else if present {
		if verb == "tell" {
			return nil, fmt.Errorf("timeout applies only when wait is true")
		}
		argv = append(argv, "--timeout", timeout)
	}
	return append(argv, "--", message), nil
}

func buildNote(a arguments) ([]string, error) {
	if err := a.allow("terminal", "text"); err != nil {
		return nil, err
	}
	terminal, err := a.terminalRef()
	if err != nil {
		return nil, err
	}
	text, err := a.requiredString("text")
	if err != nil {
		return nil, err
	}
	return []string{"note", terminal, "--", text}, nil
}

func buildEvents(a arguments) ([]string, error) {
	if err := a.allow("tree", "status", "max", "timeout"); err != nil {
		return nil, err
	}
	argv := []string{"events", "--wait"}
	if tree, _, err := a.optionalBool("tree"); err != nil {
		return nil, err
	} else if tree {
		argv = append(argv, "--tree")
	}
	if status, present, err := a.optionalString("status"); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--status", status)
	}
	if n, present, err := a.optionalInt("max", 1); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--max", strconv.Itoa(n))
	}
	if timeout, present, err := a.optionalString("timeout"); err != nil {
		return nil, err
	} else if present {
		argv = append(argv, "--timeout", timeout)
	}
	return argv, nil
}

func buildLs(a arguments) ([]string, error) {
	if err := a.allow("tree"); err != nil {
		return nil, err
	}
	tree, _, err := a.optionalBool("tree")
	if err != nil {
		return nil, err
	}
	if tree {
		return []string{"ls", "--tree"}, nil
	}
	return []string{"ls"}, nil
}

func buildReport(a arguments) ([]string, error) {
	if err := a.allow("text"); err != nil {
		return nil, err
	}
	text, err := a.requiredString("text")
	if err != nil {
		return nil, err
	}
	return []string{"report", "--", text}, nil
}

func buildNoArgs(command string) func(arguments) ([]string, error) {
	return func(a arguments) ([]string, error) {
		if err := a.allow(); err != nil {
			return nil, err
		}
		return []string{command}, nil
	}
}

func (a arguments) allow(names ...string) error {
	allowed := make(map[string]struct{}, len(names))
	for _, name := range names {
		allowed[name] = struct{}{}
	}
	var unknown []string
	for name := range a {
		if _, ok := allowed[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("unknown argument %q", unknown[0])
}

// terminalRef is the required "terminal" argument, which becomes a positional
// argument of the pairmux child.
func (a arguments) terminalRef() (string, error) {
	terminal, err := a.requiredString("terminal")
	if err != nil {
		return "", err
	}
	return terminal, positional("terminal", terminal)
}

// positional refuses a value the pairmux CLI would read as a flag. A tool maps
// to one command with the options its schema declares; a terminal named
// "--all" or "--notify" must not turn into an option the caller never set
// (and that a client showing or approving the call by its arguments never saw).
// No terminal name or path starts with "-", so nothing valid is refused.
func positional(name, value string) error {
	if strings.HasPrefix(value, "-") {
		return fmt.Errorf("argument %q must not start with \"-\"", name)
	}
	return nil
}

func (a arguments) requiredString(name string) (string, error) {
	value, present, err := a.optionalString(name)
	if err != nil {
		return "", err
	}
	if !present {
		return "", fmt.Errorf("missing required argument %q", name)
	}
	return value, nil
}

func (a arguments) optionalString(name string) (string, bool, error) {
	raw, present := a[name]
	if !present {
		return "", false, nil
	}
	var value string
	if isJSONNull(raw) || json.Unmarshal(raw, &value) != nil {
		return "", true, fmt.Errorf("argument %q must be a string", name)
	}
	return value, true, nil
}

func (a arguments) optionalInt(name string, minimum int) (int, bool, error) {
	raw, present := a[name]
	if !present {
		return 0, false, nil
	}
	var value int
	if isJSONNull(raw) || json.Unmarshal(raw, &value) != nil {
		return 0, true, fmt.Errorf("argument %q must be an integer", name)
	}
	if value < minimum {
		return 0, true, fmt.Errorf("argument %q must be at least %d", name, minimum)
	}
	return value, true, nil
}

func (a arguments) optionalBool(name string) (bool, bool, error) {
	raw, present := a[name]
	if !present {
		return false, false, nil
	}
	var value bool
	if isJSONNull(raw) || json.Unmarshal(raw, &value) != nil {
		return false, true, fmt.Errorf("argument %q must be a boolean", name)
	}
	return value, true, nil
}

func (a arguments) optionalStrings(name string) ([]string, bool, error) {
	raw, present := a[name]
	if !present {
		return nil, false, nil
	}
	if isJSONNull(raw) {
		return nil, true, fmt.Errorf("argument %q must be an array of strings", name)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, true, fmt.Errorf("argument %q must be an array of strings", name)
	}
	value := make([]string, 0, len(items))
	for index, item := range items {
		var element string
		if isJSONNull(item) || json.Unmarshal(item, &element) != nil {
			return nil, true, fmt.Errorf("argument %q element %d must be a string", name, index)
		}
		value = append(value, element)
	}
	return value, true, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
