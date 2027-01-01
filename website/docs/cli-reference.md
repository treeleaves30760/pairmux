---
title: CLI Reference
description: "Look up any pairmux command: its flags, behavior and JSON examples, plus the pairmux.v1 envelope schema, terminal statuses and error codes."
---

# CLI Reference

```text
usage: pairmux [--json] [--socket S] <command> [args]
```

Ordinary non-interactive CLI commands reply through the **`pairmux.v1` envelope**. Add `--json` for the machine-readable one-line form (shown throughout this page); without it, pairmux prints a friendly text block. `attach`, `watch` and `tui` are interactive human interfaces, `help` is always plain text, and `mcp serve` reserves stdout for its JSON-RPC stream rather than emitting an envelope. v1.8.0+: every command answers `--help` and `-h` (and a bare `help` where that word cannot be a terminal name or note text) with its usage line and flags, in plain text whatever `--json` says, exit 0; `pairmux help <command>` prints the same. On v1.7.0 and older `<command> --help` fails with `E_BAD_ARGS: unknown flag --help`; read `pairmux help` instead. The examples below are representative snapshots: timing, output, and contextual `next` hints vary with terminal state, and an example may omit a contextual hint that is not relevant to the behavior being illustrated.

## Global flags

| flag | meaning |
|------|---------|
| `--json` | Emit a compact JSON envelope instead of the text block. May appear before or after the command. |
| `--socket S` | Use endpoint `S` — the tmux socket, or the built-in server's socket name (isolates a set of terminals). Overrides `$PAIRMUX_SOCKET`. |
| `--` | Ends global-flag parsing, for a command that itself contains `--json`/`--socket`. |

## Environment

| variable | meaning |
|----------|---------|
| `PAIRMUX_SOCKET` | Default endpoint (socket) name; `--socket` overrides it. Socket labels are validated before the backend runs. |
| `PAIRMUX_BACKEND` | Terminal backend: `tmux`, `builtin`, or `auto` (the same as unset). Auto selects `builtin` on Windows; else `builtin` if a built-in server is already running for this socket (unless a tmux server runs there too, which keeps `tmux`); else `tmux` if tmux 3.2 or newer is on PATH; else `builtin`. Every terminal is created with it set to its own backend, so nested layers stay on it. `tmux` on Windows is an error; an invalid value is `E_BAD_ARGS` (`help`, `version`, `doctor`, `skill`, `update`, v1.8.0+ `setup`, `notify` and `policy`, and any command's `--help` still work). See [Concepts](concepts.md#terminal-backends). |
| `PAIRMUX_TMPDIR` | Root of the built-in server's runtime directory (socket, lock, `<socket>.log` and any `<socket>.log.1` crash log). Unix: `$PAIRMUX_TMPDIR`, else `$TMUX_TMPDIR`, else `/tmp`, then `pairmux-<uid>/`. Windows: `%PAIRMUX_TMPDIR%`, else `%LOCALAPPDATA%\pairmux`, then `run\`. Set it to a short writable directory if the socket path is too long. |
| `PAIRMUX_SHELL` | Interactive shell for `new`, on every platform; overrides `SHELL` and the Windows default. |
| `SHELL` | Interactive shell for `new` when `PAIRMUX_SHELL` is unset. On Windows it is honored only if it names an existing file; the default there is `pwsh.exe`, else `powershell.exe`, else `%COMSPEC%`. |
| `PAIRMUX_STATE_DIR` | Journal root. Otherwise `$XDG_STATE_HOME/pairmux`, then `~/.local/state/pairmux`. |
| `TMUX_TMPDIR` | tmux's socket root, part of a tmux endpoint's identity; on Unix also the built-in runtime root when `PAIRMUX_TMPDIR` is unset. |
| `PAIRMUX_SCOPE` | Set by pairmux inside every terminal: the highest layer its processes may address (its own child layer). Commands aimed above or beside it fail with `E_SCOPE`; see [Agent hierarchy](guides/agent-hierarchy.md). |
| `PAIRMUX_OWNER_SOCKET` | Set by pairmux inside every terminal: the endpoint that owns it, where `report` writes. |
| `PAIRMUX_NAME` | Set by pairmux inside every terminal: its own name in the owner's layer. |
| `PAIRMUX_AGENT_HOOKS` | v1.12.0+. Set to `0` to disable [agent hooks](#agent-hooks) for every `new` that inherits it. Existing terminals keep their settings. |
| `PAIRMUX_CODEX_HOOKS` | v1.12.0+. Set to `notify` to skip Codex's native hooks on subsequent launches and keep end-of-turn notifications. |
| `PAIRMUX_TURN_QUIET` | v1.13.1+. Go duration (such as `45s` or `2m`, default `30s`) that an open turn on a terminal with active hooks must hold its rendered screen still before `wait --turn` gives up on the stop hook and returns `stable`. Unparseable or non-positive values are ignored. Applies only to terminals with active hooks. |
| `PAIRMUX_TERMINAL_DIR` | The terminal's state directory. `new --bare` supplies no such variable; agent hooks do not need it, because each hook command names its terminal's directory itself. |
| `PAIRMUX_PEEK_AS` | v1.8.0+: the caller identity `peek --diff` keeps its baseline under when `--as` is not given. `mcp serve` sets one per server process. |
| `PAIRMUX_POLICY` | v1.8.0+: path of the approval policy file. Unset: `policy` in the pairmux config directory — `$XDG_CONFIG_HOME/pairmux` when that is an absolute path, else `%AppData%\pairmux` on Windows, else `~/.config/pairmux` — where a missing file (or no home directory) means no policy. Set: the file must exist, or `run`/`send` refuse with `E_POLICY`. See [Approval policy](guides/approval-policy.md). |
| `PAIRMUX_NO_TUI` | When non-empty, a bare `ls` always prints the listing instead of opening `tui`. |
| `PAIRMUX_SECRET_PROMPT_RE` | An RE2 pattern that extends (never replaces) secret-prompt recognition. |
| `PAIRMUX_NOTIFY` | v1.8.0+: off-desk targets for `wait --notify`, separated by whitespace (see [`notify`](#notify-v180)). When it or `PAIRMUX_NOTIFY_CMD` is set, the environment replaces the config file. `off` disables off-desk delivery, the file included. |
| `PAIRMUX_NOTIFY_CMD` | v1.8.0+: a command line run (by `/bin/sh -c`, or PowerShell on Windows) for each `wait --notify`; the notification reaches it in `PAIRMUX_NOTIFY_*` variables and on stdin. |
| `XDG_CONFIG_HOME` | v1.8.0+: root of the notify config file: `$XDG_CONFIG_HOME/pairmux/notify.conf`, else `%AppData%\pairmux\notify.conf` on Windows, else `~/.config/pairmux/notify.conf`. |
| `PAIRMUX_CONSOLE_PROBE` | Windows only. `0`, `off`, `false` or `no` stops pairmux from starting the short-lived helper (`pairmux __console-probe`) that reads a pseudo console's input mode for prompt detection; classification then uses wording alone. Any other value, or unset, leaves it on. |

Journals live in an isolated hash per endpoint under `<root>/.sockets/`: for tmux, of the canonical `TMUX_TMPDIR`, uid, and socket; built-in endpoints hash a separate identity, so equal terminal names on the two backends never collide, and each backend lists only its own terminals, live or dead. For the conventional default tmux endpoint only, journals from the historical `<root>/<terminal>/` layout remain readable in place; pairmux never migrates them implicitly.

## The envelope schema

The top-level envelope always includes `schema` and `ok`. Each `results` row omits both.
Check its `status` and look for `error` to identify a failure on that terminal.

| field | type | meaning |
|-------|------|---------|
| `schema` | string | Always `"pairmux.v1"`. Every response is self-describing. |
| `ok` | bool | `true` on success, `false` on error. |
| `status` | string | Result state (see [Statuses](#statuses)). |
| `terminal` | string | The terminal the command acted on. |
| `mode` | string | Stored completion-detection mode: `hooks` or `sentinel`. `hooks-no-C` is a `doctor` diagnostic tier, not an envelope mode. |
| `exit_code` | int | The command's exit code (`run` and `wait --done`, on `done`; v1.18.0+ `log --cmd`, once the command's end is recorded). |
| `cmd_id` | int | v1.18.0+: the command's number on that terminal, on `run` (`done`, `running`, `awaiting-input`), `wait --done` and `log --cmd`; on `E_BUSY` it is the command that holds the terminal. See [After a timeout](#after-a-timeout-whose-output-is-it). |
| `after` | int | v1.20.0+: on `pattern-found`, `stable` and `timeout` from `wait --done --cmd ID --pattern RE`, how far the output has been searched; `--after` goes on from there. |
| `duration_ms` | int | Command duration on `done`, or turn duration when the agent CLI reported its start (v1.12.0+). |
| `until` | string | v1.14.0+: `"matched"` or `"unmatched"` on a `turn-end` reply or gather row when `--until` was given; omitted otherwise. |
| `agent` | object | v1.12.0+. On recognised programs, `new`, `tell` and `ls` rows identify the `tool`, `hooks` and optional `state`. See [Agent hooks](#agent-hooks). |
| `pid` | int | v1.9.0+: the process id of the terminal's program — the process started from its argv, which can be signalled — while it runs (`new`, `peek`; also on `ls` rows). Omitted for a dead terminal, or when the backend does not report it. |
| `cols`, `rows` | int | v1.9.0+: the terminal's current size while it runs (`new`, `peek`, `ls` rows). |
| `exit` | object | v1.9.0+: how a dead terminal's program ended: `{"code":N}`, or `{"signal":"HUP"}` when a signal killed it (Unix; the conventional name without `SIG`, the number for one without a name). On `peek` and `ls` rows of a dead terminal (and on `new` when the program already ended). Built-in backend only, and only when the program ended on its own or by a signal from outside pairmux — not after `kill`. See [Program terminals](#program-terminals). |
| `held` | bool | v1.10.0+: `true` while a live terminal created with `new --hold-output` still holds its output (`new`, `peek`, `ls` rows); omitted otherwise. Once a reply no longer carries it, the hold has been released. See [Held output](#held-output). |
| `output` | string | Shaped terminal output: carriage-returns collapsed and ANSI stripped. `run` and `log --cmd` also drop the echoed command. `ask` and `wait --turn` can return the agent's own message or a prompt. Non-terminal commands use it for text results, including the update's old/new version, source index, and installed path. |
| `truncated` | object | Present when `output` was elided; see below. |
| `terminals` | array | The `ls` listing (one object per terminal). |
| `results` | array | One reply per distinct terminal in the order named, for `wait --all` and multi-terminal `tell` and `ask`. Each has `terminal`, `status` and its own reply fields. |
| `notes` | array of string | Unseen messages left via `pairmux note` or `pairmux report`. |
| `events` | array | Fleet changes from `events --wait`; see [events](#events). |
| `export` | object | v1.8.0+: the file `export` wrote: `path`, `format`, `bytes`, `timing`, `duration_ms`, `events`/`frames`, `markers`, `from_offset`/`to_offset`, `redacted`, `masked` (matches per rule), `dropped_sequences`. See [export](#export-v180). |
| `approval` | object | v1.8.0+: a command an [approval policy](guides/approval-policy.md) rule matched: `id`, `kind` (`run`, `send`, or `new`), `command` (text or a readable rendering of hex input), `action`, `rule`, `reason`, `source` (file:line), `requested_at`, `requester`, and on `approve` the `cmd_id` it was started as. For held sends, `input` previews the complete replay. `keys` lists named keys, `enter` flags a final `--enter` and `submits` flags any CR, LF or submit key. Empty lists and false flags are omitted. On `run`, `send`, `tell` or `ask` with status `pending-approval`, on `ls` and `wait --turn --all` rows with a request waiting, on `E_BUSY` for a readable pending request, on `approve`/`deny`, on `policy check`, and on an `E_POLICY` error. |
| `notified` | array | v1.8.0+: how `wait --notify` (or `notify test`) summoned the human: one `{target, status, detail?}` per delivery; see [wait](#wait). |
| `server_logs` | object | `doctor` lists the paths of existing built-in server logs in `current` and `previous`. Missing paths are omitted. |
| `checks` | array | v1.15.0+. `doctor` lists each of its checks, in report order, as an object with `name`, `ok`, `detail` and an optional `fix`. `ok: false` is a failed check; a `fix` beside `ok: true` is a suggestion. See [`doctor`](#doctor). |
| `server` | string | v1.9.0+: what `kill --all --server` did to the endpoint's multiplexer server: `stopped` (it is gone) or `not_running` (there was none). See [kill](#kill). |
| `next` | array of string | Ordered contextual hints. Obey prose safety entries, replace placeholders, then run the first applicable command. |
| `error` | object | Present when `ok` is `false`; see [Errors](#errors). |

**`truncated`** points at the rest of the output so it is never lost silently:

```bash
pairmux --json run build "seq 300"
```

```json
"truncated":{"omitted_lines":50,"get_full":"pairmux log build --cmd 3"}
```

- `omitted_lines` — how many lines were dropped by output shaping within the bytes that were read.
- `omitted_bytes` — bytes skipped before a bounded journal view, or in the middle of a long turn answer. Omitted when zero.
- `get_full` — a command to retrieve journal output. For a turn answer, this is an instruction to read a named file.

For example, a byte-capped `peek` can report:

```bash
pairmux --json peek build
```

```json
"truncated":{"omitted_lines":0,"omitted_bytes":131072,"get_full":"pairmux log build --range 1:end"}
```

### Statuses

Terminal statuses are returned directly by `peek`, appear in each `ls` row, and are surfaced by `run`/`wait` when relevant:

| status | meaning |
|--------|---------|
| `idle` | Shell at a prompt, nothing running. |
| `running` | A command is executing. |
| `awaiting-input` | Running but quiet, last line looks like an interactive prompt. |
| `dead` | The pane is gone; the journal is retained. |
| `unknown` | The pane is live but pairmux cannot yet derive a confident state, for example during fresh sentinel activity or when the journal cannot be read. Usually transient; observe again before writing. |

Per-command action statuses are separate from terminal state. An interactive-shell `new` returns `created`; a program terminal's `new` (`--cmd`, or v1.9.0+ an argv after `--`) immediately returns the program terminal's derived `running` or `dead` state. `run` returns `done`, `running`, `awaiting-input`, or (v1.8.0+) `pending-approval` (an approval policy held the command back and nothing was typed; `send --text`, `send --hex`, `tell` and `ask` can return it too); `peek` returns the derived terminal status; `send`, `note`, `kill` and (v1.8.0+) `export` return `sent`, `noted`, `killed` and `exported`. The outer `log`/`ls`/`version` status is `ok` (v1.18.0+ `log --cmd` adds `exit_code` once that command has ended); `doctor` returns `ok` or `issues`; `skill install` returns `installed` or `dry-run`; v1.8.0+ `setup` returns `dry-run`, `planned`, `applied`, `partial`, `unchanged` or `cancelled`; and `update` (v0.6.0+) returns `updated` or `refreshed`. `events --wait` returns `changed`, `timeout`, or `interrupted` (a signal or `--exit-with-parent` stopped it before anything changed). `wait` outcomes are `idle`, `awaiting-input`, `pattern-found`, v1.8.0+ `stable`, `note` (`--note` woke on a note), `human-done` (`--human` woke on a note), `running` (`--human`: the prompt was answered and the terminal is moving again), `done` (`--done`, or `--human` when the command finished), `dead`, or `timeout`. v1.8.0+, when the note it woke on is a decision on a held-back command: `denied` (a human refused it), `withdrawn` (an agent dropped the request before a human decided), or, for an approval, `done` — an approved `run` is followed to completion and returns its exit code with the decision in `notes` — while `approved` is returned only for an approved `send` (or a `run` whose start the wait could not find in the journal). `prune` returns `pruned`, `ok` (with `--dry-run`, or nothing to prune) or `issues`; `report` returns `reported`; v1.8.0+ `notify` returns `ok`, `notify add` `added`, and `notify test` `sent` or `issues`. `approve` returns `approved`, `deny` returns `denied` (or `withdrawn` when run from an agent context), and `policy check` returns `ask`, `deny`, `allow`, `no-match`, or `no-policy`.

v1.12.0+. [`tell`](#tell) reports `delivered`, `sent` or `pasted`. [`ask`](#ask) and
[`wait --turn`](#wait) add `turn-end`, `turn-failed` and `blocked`. `ask` can stop at `pasted`,
and both message commands can return `pending-approval`. Check `status` even on exit 0.

With [several workers](#several-workers), `gathered` means all targets satisfied the condition. Read each
`results` entry, including any `stable` screen fallback. A partial reply marks outstanding
terminals `waiting`. A hold in `wait --turn --all` reports `pending-approval` with its own `approval`.

### Errors

An error envelope has `ok:false` and an `error` object with a stable `code`, a `message`
and a `hint`. Its status is `error` except when a multi-terminal `ask` also reports an
interrupted or timed-out wait. In that case the outer `status` describes the wait and the
failed delivery keeps its own `error` and `next` in `results`. On timeout the outer `next`
also points to the first failed delivery before suggesting a wait for outstanding replies.

If the wait itself fails, keep the answers already in `results`. An error on one worker
appears on its `waiting` row. An error listing the whole layer appears only at the top.
If the initial lookup fails after `ask` sent the messages, the rows still show the original
delivery statuses. In each case, use the wait in `next` to collect the remaining answers
without sending the messages again.

```bash
pairmux --json peek nonexistent
```

```json
{"schema":"pairmux.v1","ok":false,"status":"error","next":["pairmux ls"],"error":{"code":"E_NO_TERMINAL","message":"no terminal \"nonexistent\"; existing: build, deploy, dev","hint":"pairmux ls"}}
```

| `error.code` | when |
|--------------|------|
| `E_NO_TERMINAL` | The named terminal does not exist (the message lists the ones that do). |
| `E_EXISTS` | `new` was asked for a name already in use, or (v1.8.0+) `export` for a file that exists without `--force`. |
| `E_BUSY` | Another writer holds the lock, a prior command is running (v1.18.0+: the message and `cmd_id` name it, and `next` has `wait <name> --done --cmd <id>`), or a decision is pending. In v1.9.0+, `kill --all --server` can also find windows pairmux does not manage on the tmux server. In v1.12.0+, `ask` and `tell` can also find an agent mid-turn or at a prompt. |
| `E_DEAD` | The terminal's pane is gone. |
| `E_BAD_ARGS` | A usage or flag error (invalid name/socket/key, bad regex, wrong terminal kind, invalid `PAIRMUX_BACKEND`). |
| `E_TMUX` | The terminal backend — tmux or the built-in server — failed. The name is historical; built-in failures carry built-in-specific hints (for example, set `PAIRMUX_TMPDIR`). |
| `E_UPDATE` | v0.6.0+: persistent uv ownership, supported version, uv execution, or or post-update verification failed. Follow the recovery hint. |
| `E_SETUP` | v1.8.0+: `setup` could not complete a step it planned (an agent CLI failed, a config file could not be written). `output` lists every step's result; completed steps are not repeated on the next run. |
| `E_SCOPE` | The caller runs inside a pairmux terminal and addressed a layer above or beside its own scope. Drive your own layer and below; tell your owner with `report`. |
| `E_POLICY` | v1.8.0+: the [approval policy](guides/approval-policy.md) refused the command (a `deny` rule, or an `ask` rule on a program terminal's `new`), or the policy file cannot be read or parsed, in which case all gated commands refuse input until it is fixed. |
| `E_HUMAN_ONLY` | v1.8.0+: a command reserved for a person (`notify add`, `approve`) was run from an agent context — `PAIRMUX_SCOPE`, `PAIRMUX_NAME`, or an agent CLI's marker variable is set. Ask the human to run it. `approve` also refuses when stdin is not an interactive terminal. A guardrail for cooperative agents, not a boundary. |
| `E_INTERNAL` | An unexpected internal error. |

---

## Agent commands

### new

Create a terminal: open a pane on the selected backend (a tmux window wired to the journal with `pipe-pane`, or a pane on the built-in server, which journals from the first byte). Terminals default to 220x50. Interactive terminals receive shell integration and wait for a ready prompt; program terminals (`--cmd`, or v1.9.0+ an argv after `--`) launch the requested program and wait only for initial output to quiesce.

```text
pairmux new [--name N] [--cwd D] [--size COLSxROWS] [--env-stdin] [--bare] [--no-log]
            [--hold-output] [--no-agent-hooks | --agent-hooks] [--cmd "..." | -- <program> [args...]]
```

- `--name N` — terminal name (matches `^[a-z0-9][a-z0-9_-]{0,31}$`). Auto-generated when omitted.
- `--cwd D` — working directory (defaults to the current directory).
- `--cmd "..."` — run a shell command line instead of an interactive shell (`/bin/sh -lc` on Unix). Drive a coding agent with [`ask`](#ask) or [`tell`](#tell) and other programs with `send`/`peek`. On Windows the command runs through the terminal's shell: PowerShell `-EncodedCommand`, `cmd /s /c`, or `bash -lc` for Git Bash.
- `-- <program> [args...]` — v1.9.0+. Start a program directly, with no shell in between (see [Program terminals](#program-terminals)). Mutually exclusive with `--cmd`. To keep a recognised agent's argv intact, use `--no-agent-hooks`.
- `--size COLSxROWS` — v1.9.0+ (built-in), v1.11.0+ (tmux): the terminal's own size (columns 10-1000, rows 2-1000), e.g. `120x40`.
- `--env-stdin` — v1.9.0+: read the program's environment from stdin instead of inheriting this command's.
- `--bare` — v1.9.0+: add none of pairmux's own variables to the program's environment. Program terminals only.
- `--no-log` — v1.9.0+. Skip output logging. Hooks omit agent replies and prompt text. `peek --diff` falls back to `--screen` without saving a baseline. Program terminals only.
- `--no-agent-hooks` — v1.12.0+. Skip per-run agent settings. Program terminals only.
- `--agent-hooks` — v1.12.0+. Enable [turn reporting](#agent-hooks) with `--bare`. In this mode pairmux only adds flags. It never rewrites or replaces a host argument or touches the files those arguments name. Mutually exclusive with `--no-agent-hooks`.
- `--hold-output` — v1.10.0+: start the program, but process none of its output until the first client
  that sizes the terminal attaches (see [Held output](#held-output)). Program terminals only;
  built-in backend only.

```bash
pairmux --json new --name build
```

```json
{"schema":"pairmux.v1","ok":true,"status":"created","terminal":"build","mode":"hooks","next":["pairmux run build \"echo hello\""],"pid":48211,"cols":220,"rows":50}
```

A program terminal reports its live derived state instead of `created`:

```bash
pairmux --json new --name prog --cmd "cat"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"prog","mode":"sentinel","next":["pairmux peek prog","pairmux send prog --text ... --enter"],"pid":48230,"cols":220,"rows":50}
```

#### Agent hooks

v1.12.0+. Start the agent itself as the terminal's program. Check the `agent` field in the
reply, then look for any sign-in or trust dialog before you send a task.

```bash
pairmux --json new --name worker --size 160x200 -- claude
pairmux peek worker --screen
```

For example, `"agent":{"tool":"claude","hooks":"active"}` means that `new` configured this
run to report turns. This field is independent of `mode:"sentinel"`, which describes shell
completion. When `agent.hooks` is `none`, `next` explains why while the terminal is live.
`ls` rows and `peek` carry the same object, with [`agent.state`](#ls) (`working`, `idle`, `blocked`)
once the state is known. A host that polls one terminal with `peek` needs no second call.
An unrecognised program has no `agent` field.

- **Direct launch.** The `new` command recognises the program basename `claude`, `codex` or `agy`,
  including Windows executable suffixes. It also recognises `alc [options] TOOL`, excluding
  `alc share`. On Windows only Codex gets hooks, started as `-- codex`: Claude Code and agy
  run a hook as a command line through a shell, and the ones pairmux writes are for `sh`.
- **Unix `--cmd`.** Use one command of literal words to get hooks. It can include leading
  assignments, `exec` and `env` with `-u NAME` or assignments. For example,
  `--cmd "env -u ANTHROPIC_MODEL claude"` gets hooks. With `-- env -u ANTHROPIC_MODEL claude`,
  the program is `env` and the agent goes undetected. A pipeline, `&&`, variable expansion,
  glob or redirect runs as written without agent detection. Use `--cwd` to change directories.
- **Opt out.** Use `new --no-agent-hooks` for one launch or `PAIRMUX_AGENT_HOOKS=0` for
  subsequent launches. A host such as `alc` that starts a program with `--bare` gets no hooks
  unless it also passes `--agent-hooks`. In that mode pairmux only adds flags and leaves
  the host's arguments and the files they name untouched. Each hook names its terminal's
  state directory, so the program's environment stays unchanged. With `--no-log`, hooks
  record turn events without the agent's words.

The hook files live in the terminal's state directory. The user's configuration files stay
untouched.

| Agent | What changes for this run | What the CLI reports |
|---|---|---|
| Claude Code 2.1.76 or newer | `--plugin-dir` loads the session's hooks from `claude-plugin/` in the terminal's state directory. The caller's `--settings` and any other `--plugin-dir` flags stay in place. | `UserPromptSubmit` starts a turn. `Stop` and `StopFailure` end it. `Notification` can signal a permission prompt or a question. `PostToolUse` and `PostToolUseFailure` detect resumption after a prompt. |
| Codex | The launch adds `-c check_for_update_on_startup=false` and `-c notify=…`, plus five native hooks when supported. The top-level `notify` program from `$CODEX_HOME/config.toml` (default `~/.codex/config.toml`) still receives the same payload. An explicit command-line `notify` or a configuration pairmux cannot read disables these overrides. | Native hooks report turn starts, permission prompts, resumption, stops and interrupts. With `notify` alone, only completed turns are reported. |
| Antigravity CLI (`agy`) | Per-run `--settings` adds `pairmux hook agy statusline` as the `statusLine` command with `stack_with_default`. A bare launch with its own `--settings` gets no hooks. Other launches can merge settings into inline JSON. An existing `statusLine` or a launch through `alc` also disables hooks. | State changes signal start, tool confirmation and end. To recover a clipped final reply, pairmux looks for the full text in the adjacent `transcript_full.jsonl`. |

Claude Code reads the host's original settings file again when a background session restarts.
The plugin contains only `.claude-plugin/plugin.json` and `hooks/hooks.json` (files `0600`,
directories `0700`). If the terminal's directory is gone, Claude Code ignores the missing
plugin. Known versions before 2.1.76 get no hooks. If the version is unknown, including
behind `alc`, pairmux passes the plugin directory.

On Unix, pairmux checks the version of a directly launched Codex before adding native hooks.
For Codex 0.177.3+ it marks only its own five hooks as reviewed for that run, using command-line
settings. It writes nothing to `config.toml`. `UserPromptSubmit` confirms delivery.
`PermissionRequest` signals a prompt and the next `PostToolUse` signals that work resumed.
`Stop` supplies the final message and `Interrupt` ends a turn without one. When `notify` follows
`Stop` for the same turn, pairmux still runs the user's notifier and records the answer once.

Older or unknown versions, Windows, launches through `alc` and caller-supplied `hooks.*` keys
on `-c` or `--config` get `notify` alone. Both modes report `agent.hooks` as `active`.
If a future Codex shows **Hooks need review** under pairmux, choose **Continue without trusting**.
Turn ends still arrive through `notify`. Set `PAIRMUX_CODEX_HOOKS=notify` to skip native hooks
on future launches.

#### Program terminals

v1.9.0+. These options let a program that embeds pairmux — or an agent — start a program the way
it means to, then watch it, size it and learn how it ended. They compose freely.

**Exact argv.** Everything after `--` is the program's argv, started directly. Spaces, quotes,
empty strings, non-ASCII and words such as `--json` are preserved. A bare program name is looked
up in the program's own `PATH`. A relative path such as `./tool` is resolved against `--cwd`
and passed as an absolute path. In v1.12.0+, recognised agents also get the per-run arguments
above unless hooks are disabled. A program that cannot be found or is not executable fails
`new` with `E_BAD_ARGS` and leaves no terminal behind. On Windows each argument is quoted by the
`CommandLineToArgvW` rules; a `.bat`/`.cmd` program or `cmd.exe` parses its command line its own
way, so exactness holds only for programs that use the standard rules. An approval policy matches
the argv as one shell command line, each word quoted as a POSIX shell would need (`rm -rf 'a b'`),
and refuses it on an `ask` or `deny` rule like `--cmd`.

```bash
pairmux --json new --name argv --size 120x40 -- /bin/sh -c 'printf "<%s>\n" "$@"; stty size; sleep 30' sh 'a b' '' "it's" 'ü"x'
```

```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"argv","mode":"sentinel","next":["pairmux peek argv","pairmux send argv --text ... --enter"],"pid":59052,"cols":120,"rows":40}
```

**`--size COLSxROWS`.** The terminal starts at this size — the program's first look at its terminal
sees it — and returns to it whenever nobody attached is sizing it: after the last `attach`
detaches, and when a TUI preview's fit ends. Without it that size is 220x50. While a human is
attached their terminal sizes it, as for any other terminal.

On tmux (v1.11.0+; earlier versions refuse `--size` with `E_BAD_ARGS`) the window is resized before
the program starts, the size is recorded in the window option `@pairmux_size`, and a
`client-detached` hook on the `pairmux` session puts it back once no client is left — after a
detach and after a client that was killed. Each sized window has its own entry in the hook array,
`client-detached[1000+N]` for window `@N`; `kill` removes it, and entries of windows that ended on
their own are dropped the next time a sized terminal is created. With tmux, an `--ignore-size`
client attached alone sizes the window like any client (see [attach](#attach)).

A tall size suits another coding agent's terminal UI (Claude Code, Codex, Gemini CLI, OpenCode, …),
which runs on the alternate screen with no scrollback: at `--size 160x200` the recent exchange stays
on the screen, and `peek --screen` shows it whole.

```bash
pairmux new --name worker --size 160x200 -- claude
pairmux peek worker --screen      # check for a ready input box
pairmux ask worker "Review the diff in src/" --timeout 600s
pairmux peek worker --screen      # the whole turn; blank rows above the input box fold into one line
pairmux send worker --key WheelUp --key WheelUp   # older turns, then peek --screen again
```

**`--env-stdin`.** The program's base environment is read from stdin as NUL-separated `KEY=VALUE`
records. A trailing NUL is allowed and a later record for a key wins. See the empty-input
exception under `--bare` below. pairmux refuses interactive stdin, input over 4 MiB and records
without `=` or with an empty name (`E_BAD_ARGS`). A record error identifies the position
without quoting the content. The built-in server receives the environment over its local
socket. tmux panes read it from a `0600` file (`.pane-env`) that the pane helper removes on
startup. The records stay off the `pairmux new` command line. The program, an agent version
probe and other processes with access to their environments can still read the values.

```bash
printf 'PATH=/usr/bin:/bin\0API_KEY=%s\0' "$KEY" | pairmux --json new --name agent --env-stdin --bare -- my-agent --serve
```

**`--bare`.** pairmux adds none of its own variables: no `PAIRMUX`, `PAIRMUX_NAME`,
`PAIRMUX_SOCKET`, `PAIRMUX_STATE_DIR`, `PAIRMUX_STATE_NAMESPACE`, `PAIRMUX_TERMINAL_DIR`,
`PAIRMUX_SCOPE`, `PAIRMUX_OWNER_SOCKET` or `PAIRMUX_BACKEND`, no `PAIRMUX_BUILTIN_PANE`, no `TERM`,
and on tmux none of the variables tmux sets for a pane (`TMUX`, `TMUX_PANE`, `TERM`, `COLORTERM`,
…). Nothing is removed either: variables already in the base environment pass through untouched.
The program is not told it runs in a pairmux terminal, so a pairmux it starts behaves exactly as its
environment says instead of opening a layer below this terminal, and pairmux gives it no scope of
its own (a `PAIRMUX_SCOPE` already in the base environment still applies, as any variable there does). Set
`TERM` in the base environment if the program needs one (the built-in screen speaks
`xterm-256color`). When combining `--bare` and `--env-stdin`, supply a nonempty environment.
On the built-in Unix backend an empty list can cause the program to inherit the server's
environment. Windows adds `SYSTEMROOT` if missing. Program terminals only.

**`--no-log`.** `raw.log` stays empty and no `raw.timing` is kept. The terminal retains `meta.json`
(with `"no_log":true`) and `index.jsonl`. In v1.12.0+, hooks still record turn events, but omit
answers and prompt text and write no turn files. Use `peek NAME --screen` to read the pane.
`peek --diff` falls back to `--screen` and writes no baseline under `peek/`. See [Secrets](security.md#secrets).
`attach`, `send`, `peek --screen`/`--diff`, `wait --stable`/`--note`, `kill`, `ls` and the exit status keep
working. The tail from `peek` and the output of `log` are empty with a `next` that says why.
`wait --pattern`/`--idle` and `export` fail with `E_BAD_ARGS`. Program terminals only.

**pid, size and exit.** While the program runs, `new`, `peek --json` and each `ls --json` row carry
`pid` (the program itself: on the built-in backend the process started from the argv; on tmux the
pane's process, which the pane helper replaces with the program) and the current `cols`/`rows`. Once
it has ended they carry `exit` instead: `{"code":N}`, or `{"signal":"NAME"}` when a signal killed
it. The built-in server writes the record into the terminal's state directory (`exit.json`) the
moment the program ends, before the terminal is listed dead, so a client polling `peek --json` sees
`running` with a `pid` and then `dead` with `exit` — never `dead` without it — and the record outlives
the server. A terminal ended by `pairmux kill` records none, and on tmux nothing is recorded (tmux
removes the pane and its status with it): a dead tmux terminal has no `exit`. Shell terminals on the
built-in backend get the record too. The text form shows `pid=… size=COLSxROWS` and `exit=1` or
`signal=HUP` on the status line, and `[exit=1]` in `ls`.

```bash
kill -HUP 59052; pairmux --json peek argv
```

```json
{"schema":"pairmux.v1","ok":true,"status":"dead","terminal":"argv","mode":"sentinel","output":"<a b>\n<>\n<it's>\n<ü\"x>\n40 120","next":["pairmux log argv","pairmux new"],"exit":{"signal":"HUP"}}
```

#### Held output

v1.10.0+, built-in backend. `new --hold-output` starts the program as usual but holds what it
prints: nothing reaches the journal, the screen (`peek --screen`) or any client until the first
client that sizes the terminal attaches — `attach` or `attach --stream`; an `attach --ignore-size`
does not count — or until the program exits. That client is registered before any output is
processed, so an `attach --stream` to a held terminal receives the program's output from its very
first byte, with no synchronisation frame. The hold is released once, for good. `new`'s `next` says
the output is held.

- The program continues to run. Input (`send`, `send --hex`) still goes through the [approval policy](guides/approval-policy.md).
- What it prints while held is kept by the server, up to 4 MiB; past that the server stops reading,
  and once the operating system's buffer between them is full too, the program blocks on its next
  write until the hold ends. (On macOS a program also cannot finish exiting while output it wrote is
  unread, so one that exits with more than that pending ends only when the hold is released or the
  terminal is killed.)
- Terminal queries it sends (cursor position, device attributes, colours) are answered only once its
  output is processed, so a program that waits for an answer waits until the hold ends. On Windows
  the same holds for queries ConPTY itself sends (some versions query the terminal as the console
  starts), which can delay the program's startup until a client attaches.
- When the program exits, the hold ends: what it printed is processed and its exit is recorded as
  usual. `kill` works on a held terminal; it ends the hold too, so what the program printed reaches
  the journal as any killed terminal's last output does.
- **Whether the output is still held**: `new`, `peek` and each `ls` row carry `"held": true` while it
  is (the text forms show `held` on the status line and `[held]` on an `ls` row); the field is
  omitted otherwise, and it never comes back. Once a reply no longer says `held`, the hold has been
  released. If a client that sizes the terminal released it, that client was registered first, so it
  receives the program's output from its very first byte: a program that starts `attach --stream`
  can poll `peek --json` until `held` is gone to know its mirror is in place. `held` is also dropped
  when the program exits or the terminal is killed; then the terminal is dead or about to be, which
  `status` says. A built-in server from an older pairmux never reports `held`, which cannot be
  mistaken for a release: such a server refuses `new --hold-output` in the first place.
- `new` returns without waiting for initial output to quiesce, since there is none to watch. An
  interactive shell's `new` waits for the shell's first prompt in its output, so `--hold-output` is
  refused (`E_BAD_ARGS`) without `--cmd` or a program after `--`.
- On tmux it fails with `E_BAD_ARGS` and creates nothing: tmux reads a pane's output from its start.
  A built-in server started by an older pairmux refuses it with `E_TMUX` rather than reading the
  output.

### run

Send a command and **block until it completes, a quiet interactive prompt appears, or `--timeout` elapses**. Returns shaped output; a completed command also carries its exit code and duration. Takes the per-terminal writer lock.

```text
pairmux run <name> "<cmd>" [--timeout 60s] [--head 50] [--tail 200]
```

- The command is **one quoted argument**, matching the MCP tool contract. Passing multiple command
  tokens is an `E_BAD_ARGS` error whose hint shows the correctly quoted form — quoting your own
  shell consumed (`run t git commit -m "two words"`) can never be silently re-split.
- `--timeout` — Go duration (e.g. `90s`, `5m`). Default `60s`. If the deadline arrives without completion or a recognized prompt, the reply is `status: running`, not an error.
- `--head N` / `--tail N` — how many leading/trailing lines to keep (defaults 50 / 200). Middle lines are elided with a `truncated` pointer.
- v1.8.0+: with an [approval policy](guides/approval-policy.md), a command an `ask` rule matches is not typed: the reply is `status: pending-approval` with an `approval` object, and its `next` tells the agent to block with `wait <name> --human --notify --timeout 600s` for the human's `approve` or `deny`. A `deny` rule fails with `E_POLICY`. `pending-approval` exits 0 with `ok: true`, like `running`: a script must test `status`, not `$?` (for example `jq -e '.status=="done"'`). While a request is pending, `run`, `send --text`, `send --hex`, `tell` and `ask` on that terminal fail with `E_BUSY`. So do `--enter` and key lists containing `Enter`, `KPEnter`, `C-m` or `C-j`. Other keys such as `C-c` still work. `--timeout` does not apply to a held command.

Completed:

```bash
pairmux --json run build "echo hello world"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"duration_ms":101,"output":"hello world"}
```

Timed out (no completion observed) — this is **not** an error; pairmux returns `status: running`
without killing the command, plus the current tail and ways to observe it:

```bash
pairmux --json run build "make -j4" --timeout 5s
```

```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"build","mode":"hooks","cmd_id":1,"next":["pairmux peek build","pairmux log build --cmd 1"]}
```

#### After a timeout: whose output is it?

v1.18.0+. Every `run` reply for a command that was typed carries `cmd_id`. Ids are per terminal and start again at 1 when a terminal is killed and created again under the same name, so an id is only meaningful for the terminal instance that gave it. A held command
(`pending-approval`) has none, because nothing was typed.

The terminal stays busy until the timed-out command's own completion mark arrives. Another `run`
fails with `E_BUSY` and names the command:

```json
{"schema":"pairmux.v1","ok":false,"status":"error","cmd_id":1,"next":["pairmux wait build --done --cmd 1","pairmux peek build"],"error":{"code":"E_BUSY","message":"a command is still running (cmd 1)","hint":"pairmux wait build --done --cmd 1"}}
```

- Nothing is matched by output text. If the next command prints the same words, the ids still tell
  the two apart: keep the `cmd_id` from the `run` reply.
- `pairmux wait build --done --cmd 1` returns that command's exit code and output, even if it
  finished long ago and other commands have run since.
- `wait --pattern`, `--idle` and `--stable` are not tied to a command. Do not use them to decide
  whose output you are reading.
- `send` types into whatever is running and is not tracked as a command.

Truncated output (a 300-line command with the default head/tail):

```bash
pairmux --json run build "seq 300"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"duration_ms":101,"output":"1\n2\n3\n...\n50\n…\n101\n...\n300","truncated":{"omitted_lines":50,"get_full":"pairmux log build --cmd 3"}}
```

Blocked on a prompt instead of finishing — `run` reports `awaiting-input`:

```bash
pairmux --json run deploy "printf 'Do you want to continue? [Y/n] '; read answer"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"deploy","mode":"hooks","output":"\nDo you want to continue? [Y/n] ","next":["pairmux send deploy --text <answer> --enter"]}
```

:::note
Only one command runs per terminal at a time. Sending a command while a prior one is still running returns `E_BUSY` (v1.18.0+: `"a command is still running (cmd 7)"`, with `cmd_id` 7; the command text is not in the message). `run` refuses a command containing a newline — use `send` for interactive input.
:::

### peek

Show recent output and the derived status without waiting for the command or taking its
write lock. Only `--diff` saves a screen for the next comparison.

```text
pairmux peek <name> [--screen | --diff [--as ID] | --tail N]
```

- (default) — read at most the final 64 KiB of the raw journal, shape it, and return its tail.
  `--tail N` sets how many lines (default 60). A skipped byte prefix is reported as
  `truncated.omitted_bytes`, with `pairmux log NAME --range 1:end` as the recovery command.
- `--screen` — a live render of the current viewport (useful for full-screen TUIs): tmux `capture-pane -p` on the tmux backend, and the built-in virtual screen with the same semantics on the built-in backend. Trailing blank rows are dropped. v1.11.0+: each run of 6 or more blank (empty or whitespace-only) rows, leading ones included, is replaced by one line `… N blank rows …`, in the text and in JSON `output` alike (`--diff` is unchanged and keeps its row numbers). When the program is on the alternate screen, which keeps no scrollback, `next` adds how to see older output: `pairmux send NAME --key WheelUp` (if the program enabled mouse reporting; else `--key PPage`), then `peek --screen` again; `WheelDown`/`NPage` or typing returns to the bottom.
- v1.9.0+: a live terminal's reply carries `pid`, `cols` and `rows`; a dead one's carries `exit`
  when its end was recorded (see [Program terminals](#program-terminals)). A terminal created with
  `--no-log` has no output tail: `output` is empty and `next` points at `--screen`.
- v1.10.0+: `held` is `true` while the terminal's output is held (`new --hold-output`; see
  [Held output](#held-output)).
- `--diff` — v1.8.0+: capture the screen like `--screen`, but return only the rows that changed since this
  caller's previous `--diff` of this terminal, as `N|text` lines under a one-line summary (rows
  changed, rows unchanged, and a detected scroll as `scrolled up K (rows A-B = previous rows C-D)`).
  A scroll is reported only when at least two moved rows have text that occurs once on each
  screen, and only when it explains strictly more rows than comparing in place; repeated rows
  (`~` filler, a box's identical sides, separators) are never evidence of motion.
  The first look, a resized or cleared screen, a screen more than two thirds new, and a previous
  look that is over 30 minutes old, of an earlier terminal with the same name, or unreadable all
  return the full screen, numbered, with the reason in the summary line. `--diff` records what it
  returned; `--screen` and the default `peek` do not touch it. On a `--no-log` terminal, `--diff`
  falls back to `--screen` and saves no baseline. Not combinable with `--tail`.
- `--as ID` — v1.8.0+: with `--diff`, the caller whose previous look is compared against. Default:
  `PAIRMUX_PEEK_AS`, else the pairmux terminal the caller runs in (`PAIRMUX_SCOPE`), else `default`.
  Agents sharing a terminal from outside pairmux terminals need distinct IDs, or each sees only the
  changes since either last looked. Previous looks are stored under the terminal's state directory
  (`peek/`, files mode `0600` on Unix, at most 16 callers and 256 KiB each) and removed by `kill` and `prune`.

```bash
pairmux --json peek editor --diff
```

```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"editor","mode":"sentinel","output":"changes since caller \"default\" looked 400ms ago, 50 rows: 1 row changed, 49 unchanged\n 3|| line two","next":["pairmux send editor --text ... --enter","pairmux wait editor --stable 1500","pairmux peek editor --diff"]}
```

```bash
pairmux --json peek build
```

```json
{"schema":"pairmux.v1","ok":true,"status":"idle","terminal":"build","mode":"hooks","output":"...\n300\n\nuser@host pairmux % ","truncated":{"omitted_lines":253,"omitted_bytes":65536,"get_full":"pairmux log build --range 1:end"},"next":["pairmux run build \"echo hello\""]}
```

### ask

v1.12.0+. Send a message with [`tell`](#tell) and wait for the answer with [`wait --turn`](#wait).
Use this when the next step depends on the answer. For [several workers](#several-workers),
`ask` delivers to each, then gathers the submitted turns with one deadline.

```text
pairmux ask <name>[,<name>...] (<text...> | --file F) [--steer] [--no-brief] [--until RE] [--timeout 300s]
```

```bash
pairmux --json ask worker "Which test covers an empty response? Give the file and test name."
pairmux --json ask worker --file brief.md --until '(?m)^STATUS:' --timeout 10m
pairmux --json ask a,b "Which edge cases are missing?" --timeout 10m
```

With hooks active, `turn-end` carries the worker's final message in `output` when available.
Read it and check the evidence. A worker can finish a turn with a question or an unfinished
task. `turn-failed`, `blocked` and `timeout` have different next steps, listed under [wait](#wait).
v1.14.0+: `--until RE` validates the Go regular expression before delivering anything and passes
it to [`wait --turn`](#wait) (applied per terminal in a multi-terminal `ask`).
The timeout covers the wait after delivery. On `timeout`, resume with `pairmux wait worker --turn`
to avoid sending a duplicate. Without hooks — or (v1.13.1+) when an active-hook turn holds its
rendered screen still for 30 seconds by default without reporting its end — `ask` returns `status: stable`
with the settled screen in `output`.

### tell

v1.12.0+. Give a worker a task without waiting for the answer. For example, send two tasks
and wait for whichever worker answers first. Check each delivery before waiting.

```text
pairmux tell <name>[,<name>...] (<text...> | --file F) [--steer] [--no-brief]
```

```bash
pairmux tell a --file review.md
pairmux tell b "Check the tests for missing edge cases."
pairmux wait a,b --turn --timeout 10m
```

`tell` and `ask` accept text arguments joined with spaces or a file (`--file -` for stdin).
Use `--` before a message that starts with a dash. Before sending, pairmux normalises line endings, keeps
tabs and internal newlines, removes other ASCII control characters and trims outer whitespace.
The resulting message must be non-empty and at most 1 MiB.
The first message tells the worker who will receive its final answer, names the terminal and
asks it to begin with `DONE`, `BLOCKED` or `QUESTION` and describe its changes and checks.
`--no-brief` skips this introduction. The first paste counts even if it returns `pasted`.

An agent can treat `send --text … --enter` as a burst of pasted keys and leave the message
unsent. When the program enables bracketed paste, pairmux sends one paste and checks the
screen for up to six seconds (three before v1.21.0) for newly visible text or a new `[Pasted …]` marker before
pressing Enter. The built-in backend uses `send-paste`. On tmux, `paste-buffer -p` is used
when `#{bracket_paste_flag}` is `1`. If the program did not request bracketed paste or the
backend cannot provide it, pairmux types the text without the screen check.

Some agents tell their model that a pasted block asks for nothing by itself. When the input box folds the
message up behind a `[Pasted …]` marker, pairmux (v1.21.0+) types one sentence beside it, which says that the
pasted text is the message.

Both `tell` and `ask` record the paste before pressing Enter. If recording fails at this step,
pairmux withholds Enter and returns `E_INTERNAL`. Inspect `pairmux peek NAME --screen` first.
Do not paste the message again. If Enter was already withheld because the paste was not visible,
the status stays `pasted` and `next` warns if the record failed.

| `tell` status | What to do |
|---|---|
| `delivered` | The CLI reported a turn start or already finished. Collect the answer with `wait NAME --turn`. |
| `sent` | Enter was pressed without confirmation. Expect this with Codex using `notify` alone, with `--steer` or without hooks. A CLI may also take longer than the four-second confirmation window. Inspect the screen before retrying. |
| `pasted` | Enter was withheld. Inspect `peek NAME --screen` for a dialog or startup screen. Use `send NAME --enter` only if the intended message is waiting in the input box. `ask` also stops here. |

With hooks active, a reported prompt or a recently active turn can cause `E_BUSY`. The
mid-turn check uses the start event, or the last submitted message for Codex with `notify`
alone. It treats five seconds without output as a possible interruption. Check the screen
first. `--steer` deliberately sends into the current turn or
dialog. There may be no separate answer, and Claude Code can take the text as a refusal
with feedback. The [approval policy](guides/approval-policy.md) for `send` still applies.
On `pending-approval`, nothing was typed. Follow `next` for the human decision. Approval
sends the held text and Enter as ordinary input, without the brief or paste check. Inspect the
screen before using `wait NAME --turn`.

#### Several workers

v1.13.0+. Give `ask` or `tell` one comma list without spaces. Use names or paths in
a single layer. Repeated names count once, in first occurrence order. A single distinct
target keeps the original reply.

```bash
pairmux tell a,b,c --file brief.md
pairmux ask a,b "What did we miss?"
```

Words after the first positional argument are message text. For example, `ask a b needs help`
sends “b needs help” only to `a`. Combining those words with `--file` returns `E_BAD_ARGS`
before any delivery. The file or stdin is read once. To use separate words for targets,
close the list explicitly with `--`, as in `pairmux ask a b -- "What did we miss?"`.
Place options before that boundary.

Text output marks each terminal and status with a header and indents the answer.
**Use `--json` to attribute answers mechanically** by reading `results[].terminal`
alongside `results[].output`.

Each terminal gets its own first-message brief, busy check and approval check.
`--no-brief` and `--steer` apply to every target. Check each row's `error` and `next` for
delivery failures and journal warnings, even when an answer arrived. If a request already
holds a terminal, its row shows `pending-approval`, the **original** `approval` and `E_BUSY`.
The new message is refused there. Other deliveries proceed.

- `tell` reports `delivered` if all confirmed, or `sent` if all submitted but any
  confirmation is missing. `next` suggests a wait for just the submitted messages.
- `ask` waits for the `sent` and `delivered` targets and returns their [wait](#wait)
  results. A `pasted` or `pending-approval` entry stays in the array with its own
  instructions. A `pasted` row or a newly held request keeps exit 0 and `ok:true` on its own.
  When the outer status is `pending-approval`, its `approval` object matches the named
  worker’s request. Other requests have their own `approval.id` in `results`.
- A delivery error such as `E_BUSY` or `E_NO_TERMINAL` leaves other deliveries in place.
  The process exits 1 with `ok:false` and the first error in name order. A wait that
  stops early or times out still reports that outcome at the top. Otherwise the first
  error takes precedence, then the first `pasted` or `pending-approval`. **Never resend
  the whole list** to recover one delivery.

See [the coordinator recipe](guides/agent-hierarchy.md#a-coordinator-recipe) for two
implementers and a reviewer.

### hook

```text
pairmux hook <claude|codex|agy> <event>
```

v1.12.0+. The [agent hooks](#agent-hooks) installed by `new` invoke this command automatically.
It reads a CLI payload on stdin or as the final argument, records a turn event when possible,
prints nothing and exits 0. You do not need to run it yourself.

The terminal's `index.jsonl` records `turn_start`, `turn_blocked` (up to 600 bytes of prompt
text) and `turn_end`. Each event identifies the `tool` and includes a `turn` ID when the CLI
supplies one. A non-empty final answer has a preview of up to 400 bytes in `text` and,
when saved, a relative `file` path to `turns/<UTC timestamp>.md` (0600). If the file cannot
be read, the preview is used. A failed turn is a `turn_end` with a `reason`. With `--no-log`,
hooks keep the event without the message, prompt text or file.

### wait

Block until the terminal satisfies a condition. It takes no lock and (v1.8.0+) records only the end of a command whose completion it reports, so a human and an agent can both wait on the same terminal. Name several terminals in one layer with spaces or commas. By default the first to satisfy a condition ends the wait and the reply names it.

```text
pairmux wait <name>[,<name>...] [--all] [--turn [--until RE]] [--idle MS] [--stable MS [--ignore-rows ROWS] [--ignore RE]] [--pattern RE] [--note [--until RE]] [--done [--cmd ID [--after N]]] [--human] [--notify] [--timeout 300s]
```

- `--all` — v1.13.0+. Gather at least two distinct terminals under one deadline.
  Use `pairmux wait a,b --turn --all` (with optional `--until RE`) for workers or `pairmux wait build,test --done --all`
  for shell commands. Only `--timeout` (and `--until` with `--turn`) may accompany that pair of flags. Combining
  conditions, `--human` or `--notify` returns `E_BAD_ARGS`. Hand off one prompt at a time.
  - `gathered` means all targets satisfied the condition. Read `results` in name order.
    Each entry has its own `status` and the usual fields such as `output`, `duration_ms`,
    `truncated.get_full`, `notes` and, on `done`, `exit_code`. A nonzero shell exit still
    counts as completion. Without hooks (or, v1.13.1+, when an active-hook turn goes still
    for 30 seconds by default without reporting its end) a worker can satisfy `--turn` with `stable`.
  - With `--turn`, a pending request ends the gather early, even without hooks. Its row
    reports `pending-approval` with the request in `approval`. Use that row's `--human` wait
    separately. A prior turn or a still screen cannot satisfy this held row.
  - `blocked`, `turn-failed` or `dead` also ends the gather immediately. The outer `terminal`
    identifies the worker. Inspect its entry for the prompt or failure and its own `next`.
    If several need attention in one poll, the first in name order is named.
  - On any early stop or `timeout`, keep the completed entries. The retry in `next` names
    only `waiting` entries. For example, if `a` answered and `b` and `c` are still working,
    a 30s timeout suggests `pairmux wait b,c --turn --all --timeout 1m`. For just `c`
    it drops `--all`. Resume a blocked worker separately after the decision.
- `--turn` — v1.12.0+. Wait for the latest turn end since the driver's last input or a current
  agent prompt. An answer already recorded returns at once and is available on repeated waits
  until the next input. An agent that goes on by itself (a background job reporting in, a
  steering message it takes as a turn of its own) ends more than one turn for one message:
  while a newer turn is under way the wait is for that one, and `next` says how many earlier
  turns ended and where their final messages are. With several names, follow `next` to wait
  for the remaining workers.
  - `turn-end` returns the final message in `output` when provided and `duration_ms` when the
    start was reported. For a saved reply over 24 KiB the middle is omitted. Read the file
    named in `truncated.get_full`. If `output` is absent, use `peek NAME --screen`.
  - `turn-failed` means the CLI reported a failure or interruption. With Codex native hooks,
    pressing Esc during a turn or refusing a permission request leaves the agent idle and
    reports `interrupted` in `next`. Inspect the screen before sending another task.
  - `blocked` carries the prompt in `output` when available. For agy this is a generic notice.
    Inspect `peek NAME --screen`. Leave decisions outside your authority to the human. After the
    decision, resume `wait NAME --turn`. If a human refused Claude Code's request in the pane,
    the block can persist. Confirm the prompt has gone before sending a new task with
    `tell NAME --steer "…"`.
  - On `timeout`, check the pane for an unreported dialog. Codex's own question dialog can
    go unreported, as can permission prompts with `notify` alone. Resume the wait without
    repeating the message.
  - Without active hooks the fallback is `stable` after two seconds of
    unchanged screen text unless you set `--stable` yourself. Use `peek NAME --diff` to read
    the screen. [`ask`](#ask) includes the settled screen in its reply.
  - v1.13.1+: with active hooks, if a turn is open (`turn_start` or a submitted `tell` with no
    following `turn_end` or `turn_blocked`) and the rendered screen stays unchanged for 30 seconds
    by default (override with `PAIRMUX_TURN_QUIET`, comparing rendered text, not raw bytes),
    `wait --turn` records `turn_quiet` and returns `status: stable` with `next` noting that this
    is the screen rather than the agent's final message. `agent.state` returns to `idle`, the next
    `tell` or `ask` is accepted normally, a repeated `wait --turn` returns the same `stable` reply
    until a new message is sent (or a late `turn_end` arrives), and [`ask`](#ask) puts the settled
    screen in `output`.
- `--until RE` — v1.14.0+ (requires `--turn`, or a note condition; a bad regex or neither returns `E_BAD_ARGS`).
  Match `RE` (Go RE2 syntax) against the **whole** final message of each normal `turn_end` (not
  the clipped `output`). A matching end returns immediately with `until: "matched"`. A
  non-matching end is passed over while the wait continues for a later turn. Non-normal outcomes
  (`turn-failed`, `blocked`, `pending-approval`, `dead`, and `stable` from `turn_quiet`) return at
  once with no `until` field. If the rendered screen holds still for the turn-quiet window (30s by
  default, `PAIRMUX_TURN_QUIET`) after a non-matching end with no new turn starting **and** no
  process the agent started since your message is still running, that end is returned with
  `until: "unmatched"`, an explanatory first `next` line, and no new journal event. A job that
  detached itself from the agent is not seen; where the process table cannot be read, the still
  screen alone decides and `next` says so. On `timeout`, `next` reports how many turn ends arrived
  without matching (and names any live child process holding the wait, or notes when a newer turn
  is open). Terminals without turn hooks do not apply `--until` and say so in `next`.
  v1.21.0+: with `--note` or `--human` and no `--turn`, `RE` chooses among notes. A note that does not
  match is passed over and stays unread.
- `--idle MS` — after `MS` milliseconds of output silence (default 800ms), refresh state and resolve
  only when the shell is truly `idle`; quiet running commands keep waiting, while prompts and dead
  panes return their real status.
- `--stable MS` — v1.8.0+: resolve with `status: stable` once the rendered screen's text has been identical
  for `MS` milliseconds. For full-screen programs that keep writing bytes while nothing visibly
  changes (repaints of the same frame, cursor moves), where `--idle` may never fire. Any character
  change counts, so a spinner or timer keeps it waiting; cursor position, cursor visibility and
  colour never count. The screen is sampled every `MS/5` (clamped to 200–500ms, jittered ±20%); the
  first sample starts the clock. Before returning `stable` it confirms the pane is alive and
  returns `dead` otherwise. While a command on the terminal is pending approval, or while a
  `--human` wait is following an approved run to completion, the screen is not sampled: a held or
  momentarily quiet screen is not news, and the clock restarts afterwards. Replaces the default idle condition, like `--pattern`. No `output`;
  `next` offers `peek --diff`.
- `--ignore-rows ROWS` — v1.8.0+: with `--stable`, leave these rows out of the comparison: 1-based from the
  top, negative from the bottom, single rows or `A..B` ranges, comma-separated (`-1`,
  `1..2,-3..-1`, `3..-1`).
- `--ignore RE` — v1.8.0+: with `--stable`, delete every match of the RE2 regex from every row before
  comparing (`--ignore '[0-9]+'` ignores changing numbers such as a clock).
- `--pattern RE` — resolve when output appended **after this wait starts** matches the RE2 regex `RE`.
  Existing journal content never satisfies a new pattern wait, except with `--done --cmd ID`.
- `--note` — resolve with `status: note` on a new or unseen note. Use this for a worker's
  unsolicited `report` or a human's `note`. A prompt alone leaves the wait running. To collect
  an agent's answer to a task, use `--turn`.
- `--cmd ID` — v1.18.0+, with `--done`: wait for command `ID`, the `cmd_id` of a `run` reply. If `ID` is
  the pending command this is plain `--done`. If `ID` has already ended, the reply comes at once with
  its recorded `exit_code`, `duration_ms` and output, and it does not consume or disturb a different
  pending command; asking again returns the same result. An id the terminal never had is `E_BAD_ARGS`.
  `--cmd` without `--done`, or with several names, is a usage error (exit 2). v1.20.0+: `--pattern`
  and `--stable` can go with it (before, only `--timeout`). `--pattern` then searches all of that
  command's output, including what it printed before this wait, but not the command line itself. Once
  the command has ended the reply is `done`, whether a line matched or not. A `pattern-found` reply
  has `after`, and `next` has the wait that goes on from there.
- `--after N` — v1.20.0+, with `--cmd` and `--pattern`: search only what follows position `N`, the
  `after` of an earlier reply (`pattern-found`, `stable` or `timeout`). Each matching line is then
  reported once, none is missed between two waits, and a long log is not read again. When the line was
  still being written as it matched, what is added to it is passed over, up to the next line or redraw.
  A position past the end of the output is `E_BAD_ARGS`.
- `--done` — resolve with `status: done` and the `exit_code` (and, v1.18.0+, `cmd_id` when the command had
  started before the wait) when the running command finishes, or
  when the next one does if the terminal is idle. v1.8.0+: a command that `run` reported as `running`
  or `awaiting-input` and that has finished since, with no `run` or `wait` having reported it done,
  resolves the wait at once (with no `duration_ms`, which is unknown by then, and with any unseen
  notes in `notes`); one already reported done never does, nor does one followed by a `run` that an
  approval policy held back. Shell terminals only: a `--cmd` program terminal emits no completion marks and
  returns `E_BAD_ARGS`.
- `--human` — hand off to a human. Resolves on a `note` (or an unseen one already waiting, returned
  in `output`), and on the human being finished: the prompt is answered and the terminal is visibly
  moving again (`status: running`, whose `next` offers `--done` for following the rest), or the
  command finished outright (`status: done` with its `exit_code`). A prompt never resolves a
  `--human` wait, and a re-prompt after a rejected answer keeps it blocked. No `output` is returned
  for those two outcomes — see the note below. v1.8.0+: on a terminal with a command held by an
  [approval policy](guides/approval-policy.md) it wakes on the decision: `denied`, `withdrawn`,
  `approved` for a `send`, and for a `run` it follows the approved command to completion and
  returns `done`.
- `--notify` — summon a human: a desktop notification (best-effort: `osascript` on macOS,
  `notify-send` on Linux, Windows PowerShell on Windows), plus, from v1.8.0, every off-desk target
  the human configured with [`notify`](#notify-v180) (ntfy, Slack, Discord, Telegram, Bark, a JSON webhook, or a
  command). Off-desk pushes are sent in the background while the wait blocks, all at once, each
  bounded to 5 seconds, never retried. The envelope that ends the wait reports each delivery in
  `notified` — `target` (`desktop`, or the target's kind plus scheme and host, never its path,
  query or token), `status` (`sent`, `failed`, `skipped` when the same terminal was pushed less than
  60 seconds ago, or `cancelled` when the wait ended before the push finished) and an optional
  `detail`. A failed push never fails the wait. The desktop notification is not rate-limited.
- `--timeout` — overall deadline (default `300s`). On `timeout` the retry in `next` keeps
  the same conditions and doubles the deadline, with a minimum of `300s` for a handoff.
  A gather retries only the remaining names.
  A handoff (`--human`) that timed out means the human has not come, so its retry also has
  `--notify`, added when the first wait lacked it, with a `# --notify added: ...` comment saying why.

Because `wait` takes no lock while it blocks, any number of agents can hold a `--done` wait on
one terminal and every one of them wakes on the same completion mark. That is the whole subscription
mechanism — there is nothing to register with, and no daemon involved. It also covers a command a
human typed into the pane directly. v1.8.0+: the one thing `wait` records is the end of a command started by
`run` whose completion it reports (`--done` or `--human`), once, however many subscribers report it.
That is what keeps a later `--done` from being handed the same completion again, and it puts the
end in the index when it was observed rather than when the next `run` happens: its `ts` is the time
the wait saw the completion, and its `offset` is where the completion mark starts, as for an end `run`
records. Every subscriber already waiting when the command finishes gets the completion; after
that, the first wait to start gets it and later ones wait for the next command.
A `--done --all` wait records its completions when it returns the results. Cancelling
it before it returns leaves those completions available to another wait. If the journal
cannot record a reported completion, the result stays `done` with a warning in that row's
`next`. A later wait may report the same completion again.

:::caution A resolved handoff returns no output
`--human` exists because a human is typing something the agent must not see. The span the command
occupied is exactly that span, so `wait --human` never quotes it back — it returns the fact and the
exit code. Use `peek` or `log` if the output is needed. (`--done` is not a handoff and does return
the tail, like `run`.)
:::

If the pane is already dead when `wait` starts, the command returns `E_DEAD`. The successful
`status: dead` outcome means the pane disappeared while the wait was in progress.

Idle:

```bash
pairmux --json wait build --idle 800
```

```json
{"schema":"pairmux.v1","ok":true,"status":"idle","terminal":"build","mode":"hooks","next":["pairmux peek build","pairmux run build \"...\""]}
```

Stable (v1.8.0+; a full-screen program's frame stopped changing):

```bash
pairmux --json wait editor --stable 1500
```

```json
{"schema":"pairmux.v1","ok":true,"status":"stable","terminal":"editor","mode":"sentinel","next":["pairmux peek editor --diff","pairmux send editor --text ... --enter"]}
```

Pattern found (returns the matching line with context):

```bash
pairmux --json wait dev --pattern "listening on port"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"pattern-found","terminal":"dev","mode":"hooks","output":"\nnow listening on port 3000","next":["pairmux peek dev"]}
```

Human done (the note text is the output):

```bash
pairmux --json wait dev --human
```

```json
{"schema":"pairmux.v1","ok":true,"status":"human-done","terminal":"dev","mode":"hooks","output":"the token is fixed, go ahead","next":["pairmux peek dev"]}
```

Handoff resolved without a note — the human answered the prompt in the pane and the migration is
running again. This says *execution resumed*, not *the command finished*: a password answered at
second two can be followed by a five-minute migration, and the agent is released at second two.

```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"dbmigrate","mode":"hooks","next":["pairmux wait dbmigrate --done","pairmux peek dbmigrate"]}
```

Nobody has answered yet — not a failure, and not a cue to act:

```json
{"schema":"pairmux.v1","ok":true,"status":"timeout","terminal":"dbmigrate","mode":"hooks","next":["the human has not answered yet — do NOT type the secret","pairmux wait dbmigrate --human --notify --timeout 10m","pairmux peek dbmigrate"]}
```

Subscribed to a command another agent started:

```bash
pairmux --json wait build --done --timeout 600s
```

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"output":"\nBUILD SUCCESSFUL","next":["pairmux peek build"]}
```

### send

Deliver raw input to the program in a terminal: text, then keys, then Enter (in that order). Does not take the write lock, so it can answer a running program. The [approval policy](guides/approval-policy.md) checks `--text` and printable lines from `--hex`. Named keys are outside regexp matching. A pending request still blocks `--enter` and submit keys. This guardrail helps a cooperating agent avoid mistakes. It is not a sandbox. An agent can split a command across calls.

```text
pairmux send <name> [--text S] [--key K ...] [--enter]
pairmux send <name> --hex HEX...
```

- `--text S` — text delivered literally (via `send-keys -l` on the tmux backend); pairmux does no
  further shell expansion or key interpretation. The shell launching pairmux still expands its own arguments, so
  quote them when necessary (for example, `--text '$HOME'` sends the six literal characters).
- `--key K` — a named key; repeatable. Allowed: `Enter Escape Tab Space Up Down Left Right Home End PPage NPage BSpace DC`, `F1`–`F12`, `C-a`..`C-z`, `M-a`..`M-z`, v1.11.0+ `WheelUp` `WheelDown`, and v1.16.0+ `BTab` (Shift+Tab) `C-\` `C-]` `C-^` `C-_` `C-Space`.
- `--key WheelUp` / `--key WheelDown` — v1.11.0+: one mouse-wheel notch at the centre of the screen,
  for a program that enabled mouse reporting — how an agent's terminal UI on the alternate screen is
  scrolled back. The event is encoded as the program asked: SGR (`ESC[<64;X;YM`, 65 for down) with
  mode 1006, URXVT with 1015, UTF-8 coordinates with 1005, else X10 (`ESC[M` and three bytes, a
  coordinate past 223 clamped to 223, still inside the screen). A built-in server started by an
  older pairmux does not report the encoding; SGR is assumed there, as every current full-screen
  program that enables mouse reports asks for it. It is sent as exact bytes, in order with the other
  keys. A program that has not enabled mouse reporting would read the event as typed text, so the
  send fails with `E_BAD_ARGS`, sends nothing, and the hint points at `--key PPage`/`NPage`.
- `--enter` — append a final Enter.
- `--hex HEX...` — v1.9.0+: deliver exact bytes instead. Every argument after `--hex`, up to the next flag, is
  an even-length hex string (upper or lower case), and their bytes are sent concatenated in order:
  no key names, no LF-to-CR translation (also on Windows), no UTF-8 requirement, so a lone `ff`, half
  of a multi-byte character, `02` (the attach prefix key) or `1b` arrive exactly as given. It cannot
  be combined with `--text`, `--key` or `--enter` (`E_BAD_ARGS`, exit 2); an argument that is not
  even-length hex is an `E_BAD_ARGS` error naming it, and nothing is sent. Policy checks each
  printable line in the combined bytes, including an unfinished line. CR and LF count as submits.
  pairmux checks the text with controls dropped, with complete CSI, OSC and SS3 sequences
  removed (ESC or C1 forms), and with basic edits applied after sequence removal. Bare ESC
  leaves the next letter intact. Ctrl-U and Ctrl-C split lines, Backspace and DEL erase a
  character, and Ctrl-W erases the previous word. A `deny` in any view refuses the entire call.
  Otherwise an `ask` holds all bytes for exact replay on approval. This guardrail does not
  simulate a line editor. Edits using arrows, Ctrl-A, Ctrl-K or Alt-Backspace are out of scope.
  The tmux backend uses
  `send-keys -H` for up to 512 bytes and a raw paste buffer (as for long `--text`) above that; the
  built-in one queues the bytes as one piece. A built-in server started by an older pairmux cannot do
  it and the send fails with `E_TMUX`. Large payloads: Linux limits one argument to 128 KiB, so split
  hex longer than that across several arguments (`--hex <first half> <second half>`).

At least one of `--text` / `--key` / `--enter` / `--hex` is required.

```bash
pairmux --json send deploy --text y --enter
```

```json
{"schema":"pairmux.v1","ok":true,"status":"sent","terminal":"deploy","mode":"hooks","next":["a command is running; sent input goes to it","pairmux peek deploy"]}
```

```bash
pairmux --json send editor --hex 02 3a   # Ctrl-b then ':'
```

```json
{"schema":"pairmux.v1","ok":true,"status":"sent","terminal":"editor","mode":"sentinel","next":["a command is running; sent input goes to it","pairmux peek editor"]}
```

### log

Read a recent view or explicitly select complete history from the journal. The four modes are mutually exclusive.

```text
pairmux log <name> [--cmd N | --grep RE | --range A:B|A:end]
```

- (default) — a bounded recent view: read at most the final 4 MiB of raw journal, then return the
  last 500 shaped lines. A skipped byte prefix is reported with `omitted_bytes` and an executable
  `pairmux log NAME --range 1:end` recovery.
- `--cmd N` — the complete, unbounded output region of recorded command number `N`. v1.18.0+: the
  reply also has `cmd_id`, and `exit_code` once the command's end is recorded, which happens when
  `run`, `wait --done` or the next `run` reports it. A completion mark that is in the journal but that
  no caller has been told about yet gives no `exit_code`. `status` stays `ok`.
- `--grep RE` — every matching line from the complete shaped journal, prefixed with its 1-based line number.
- `--range A:B` / `--range A:end` — a complete 1-based inclusive shaped-line range; `end` means the final line.

The explicit selectors can return large replies because they intentionally do not apply the default byte or match caps.

```bash
pairmux --json log build --cmd 1
```

```json
{"schema":"pairmux.v1","ok":true,"status":"ok","terminal":"build","mode":"hooks","cmd_id":1,"exit_code":0,"output":"\nhello world"}
```

```bash
pairmux --json log build --grep "hello"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"ok","terminal":"build","mode":"hooks","output":"6:hello world\n9:hello world"}
```

### ls

List every terminal with its derived status, mode, current command, lock holder, unseen-note count, and last-activity time (v1.9.0+: and a live terminal's `pid`, `cols` and `rows`, a dead one's `exit`; see [Program terminals](#program-terminals); v1.10.0+: and `held` while a terminal's output is held, `[held]` in the text listing). `--tree` (alias `-r`) also lists every live layer below — the terminals your terminals are driving, and theirs — with a `path` on each row that addresses it (`worker/tests`). A row whose terminal drives a layer carries `child_socket`, and (v1.8.0+) one with a held-back command carries `approval` (the text listing shows `[approval: <command>, requested 12m ago]`). `list` is an alias.

```text
pairmux ls [--tree] [--plain]
```

v1.12.0+. Agent rows can show `[claude idle]`, `[codex working]` or `[agy blocked]`.
`agent.state` is independent of terminal `status`. It is absent on dead terminals and without
hooks (for example `[agy, no hooks]`). It normally appears with the first turn signal.
For Codex with `notify` alone, the first submitted `tell` or `ask` shows `working`, as does
input after the last turn end.

A person who types a bare `pairmux ls` at an interactive terminal gets [`tui`](#tui), the session
manager, instead of a table. The listing is printed whenever any flag (`--plain` asks for exactly
that) or `--json` is given, output is piped or captured, or the caller runs inside a pairmux
terminal (`PAIRMUX_SCOPE`/`PAIRMUX_NAME`) or an agent CLI's tool shell (`CLAUDECODE`,
`CODEX_SANDBOX`, `GEMINI_CLI`, `OPENCODE`), so agents and scripts keep getting the listing. Set
`PAIRMUX_NO_TUI=1` to turn the switch off. On Windows the same holds in a console (Windows
Terminal, or Windows 10 1809+ conhost); where the console has no VT input, or the stream is a Git
Bash (mintty) pipe, `ls` prints the table. Windows decides "interactive terminal" with
`GetConsoleMode`, so `NUL` and mintty pipes do not count.

```bash
pairmux --json ls
```

```json
{"schema":"pairmux.v1","ok":true,"status":"ok","terminals":[{"name":"build","status":"idle","mode":"hooks","last_activity":"2026-07-18T15:13:38Z"},{"name":"web","status":"idle","mode":"hooks","last_activity":"2026-07-18T15:13:37Z"}]}
```

The text form has four columns. A lock holder, unseen-note count, and RFC 3339 last-activity time are appended to `CMD` when present:

```text
ok
  NAME       STATUS          MODE   CMD
  build      running         hooks  sleep 8  [lock:22018]  (2026-07-20T09:14:03Z)
  dbmigrate  awaiting-input  hooks  read -s password  [notes:1]  (2026-07-20T09:14:00Z)
  dev        idle            hooks  -  (2026-07-20T09:13:58Z)
```

#### Terminal paths

Every command that takes a terminal name also accepts a **path**: `worker/tests` is terminal `tests`
in the layer that terminal `worker` drives, at any depth, relative to the current endpoint. Replies
show the path in `terminal` and in their `next` commands. `new --name worker/lint` creates directly in
that layer. A multi-terminal `wait`, `tell` or `ask` names terminals of a single layer.

### events

Report changes to the fleet: terminals that appear, disappear, or change state. By default, `events`
prints a JSON-lines stream (`pairmux.events.v1`) for front ends. With `--wait`, it blocks and returns
one `pairmux.v1` envelope for agents. See [Integrations](integrations.md) for the event schema and
a reference client.

```text
pairmux events [--tree] [--wait] [--status S,S] [--max N] [--timeout D] [--interval 1s] [--no-snapshot] [--exit-with-parent]
```

| flag | effect |
|---|---|
| `--tree` (`-r`) | also follow every live layer below; rows are addressed by `path` |
| `--wait` | return one envelope after the first change: `status` is `changed`, `timeout`, or `interrupted` (a signal such as Ctrl-C or SIGTERM, or `--exit-with-parent`, stopped it before anything changed; exit code 0), `events` lists the changes, and `next` says what to do. The default timeout is 10m |
| `--status S,S` | report only `added` and `changed` events that leave a terminal in one of these states: `running`, `idle`, `awaiting-input`, `dead` (removals always pass). v1.8.0+: `pending-approval` is not a terminal state but is accepted here: it keeps changes that bring a new [approval request](guides/approval-policy.md) |
| `--max N` | stop after N changes (the stream ends with an `end` line) |
| `--timeout D` | stop after D, a Go duration such as `30s` or `10m` (the stream ends with an `end` line, and `--wait` replies `timeout`) |
| `--interval D` | how often to sample the fleet; default 1s |
| `--no-snapshot` | skip the stream's first `snapshot` line |
| `--exit-with-parent` | stop once the process that started `events` has exited (checked every `--interval`). The stream ends with an `end` line whose `reason` is `parent-exited`; with `--wait`, the reply is `interrupted` if nothing had changed. The exit code is 0. Off by default, so `nohup pairmux events > file &` keeps running. When pid 1 started `events` (PID 1 in a container, a systemd unit, a launchd agent), the flag has no effect, because pid 1 outlives it. On macOS and Linux, a parent that exits before `pairmux` has started, as in `sh -c 'pairmux events --exit-with-parent &'`, is not detected |

The stream's lines are `snapshot`, `added`, `changed` (with `changes` and, when the status changed,
the previous status in `from`), `removed`, and `end` (with `reason`: `max`, `timeout` or
`parent-exited`). A stream stopped by a signal, such as Ctrl-C, exits with code 0 and no `end` line.
New output alone is never a change; read it with `peek` or `log`.

In v1.12.0+, a change to a row's agent or its state adds `agent` to `changes`. The journal
events [`turn_start`, `turn_end` and `turn_blocked`](#hook) stay in the terminal's index.
Use `wait --turn` to collect the answer. `--status` filters terminal status, so omit it to
see changes to `agent.state` alone.

This call blocks until a worker in the tree needs input or dies:

```bash
pairmux events --tree --wait --status awaiting-input,dead --timeout 30m
```

```text
changed
  changed lead/api/tests  running → awaiting-input  (status, lock_holder)
next:
  pairmux peek lead/api/tests   # it needs input: read the prompt before answering
  pairmux events --wait --tree --status awaiting-input,dead   # keep watching
```

### kill

Kill a terminal (or, with `--all`, every managed terminal). **Journals are retained on disk** either way; v1.8.0+ also deletes the screens `peek --diff` kept for comparison. On Windows, killing a terminal ends its whole process tree through a job object.

```text
pairmux kill <name> | --all [--server]
```

```bash
pairmux --json kill deploy
```

```json
{"schema":"pairmux.v1","ok":true,"status":"killed","terminal":"deploy","next":["journal retained under the pairmux state namespace","pairmux prune deploy reclaims its disk when the history is no longer needed","pairmux ls"]}
```

Killing a terminal that drives a nested layer (see [Agent hierarchy](guides/agent-hierarchy.md)) also kills
every terminal of that layer and below and stops their servers; `next` lists the layers torn down.

**`--all --server`** (v1.9.0+) also stops the endpoint's multiplexer server once its terminals
are killed, and returns only when the server is gone: for a program that gives each session a
private `--socket` and wants the server stopped when the session ends. `--server` is valid only
with `--all`; with a name, or alone, it is `E_BAD_ARGS` and nothing is killed.

- Built-in backend: when the command returns, the server process has exited and its socket, lock
  and current log are removed (otherwise an idle server lingers about 30 seconds). The wait is
  bounded, at most a few seconds while the server's terminals drain; a server still running then
  is `E_TMUX`, naming the terminals already killed. This also removes stale runtime files. An archived `.log.1` survives.
- tmux: the endpoint's server is `tmux -L <socket>`, stopped with `kill-server`. If it holds
  windows pairmux does not manage — a window a human opened in the `pairmux` session, or another
  session — it is not stopped: the command fails with `E_BUSY`, lists those windows, and kills
  nothing. The window tmux creates with the `pairmux` session counts as pairmux's own.
- No server running is a success with `server: not_running`, so the command can be repeated.
- The envelope is `kill --all`'s (the names killed in `output`, journals kept) plus `server`, and
  `next` opens with what happened to the server. Scope rules are those of `kill --all`: from inside
  a terminal, only its own layer (and the layers below) can be addressed.

```bash
pairmux --socket session-42 --json kill --all --server
```

```json
{"schema":"pairmux.v1","ok":true,"status":"killed","output":"build\nshell","next":["server of endpoint \"session-42\" stopped: no process, socket, lock or log left from this run; the next pairmux new starts a fresh one","journals retained under the pairmux state namespace","pairmux prune reclaims dead-terminal disk when the history is no longer needed","pairmux ls"],"server":"stopped"}
```

### prune

Remove retained journals whose terminals are gone: state directories of **dead** terminals plus
`.prev` archives left when a terminal name was reused. This is the documented exit for `kill`'s
retain-the-journal default — pruned history is unrecoverable, so read or export anything you still
need first.

```text
pairmux prune [name] [--older-than 7d] [--dry-run]
```

- Without a name, sweeps the current endpoint namespace: every dead terminal's directory and every
  `.prev` archive (including orphaned archives that `ls` cannot show).
- With a name: a dead terminal loses its journal and archive; a **live** terminal loses only its
  `.prev` archive. A live terminal with no archive returns `E_BUSY` (`kill` it first).
- `--older-than` — only prune directories whose last activity (raw.log mtime) is older. Accepts Go
  durations plus whole-day shorthand (`7d`).
- `--dry-run` — list what would be pruned, remove nothing.
- A directory whose write lock is currently held is always kept and reported.

```bash
pairmux --json prune --older-than 7d
```

```json
{"schema":"pairmux.v1","ok":true,"status":"pruned","output":"byebye  4KB  pruned\nrotated.prev  312MB  pruned\npruned 2 of 2, 312MB","next":["pairmux ls"]}
```

`doctor` reports total retained bytes and the largest terminal directories, and suggests `prune`
when the state root has outgrown the large-journal guard.

---

## Human commands

### attach

Put a human in the live pane. Needs an interactive terminal on stdin and stdout. Attaching records
no journal event, so a `note` is the explicit, durable hand-back signal — though a `wait --human`
also ends on its own once what the human was summoned for resolves (the command completes, or the
prompt clears). On either backend, `send` warns the agent while a human is attached.

```text
pairmux attach [name] [--ignore-size | --stream] [--quiet]
```

**tmux backend.** Hands the human a live tmux client on the pairmux session, focusing the named
window first; the pairmux process is replaced with tmux. Detach with tmux's configured binding
(default `Ctrl-b d`). Refuses when already inside tmux: a human already in tmux must detach to an
outer shell or use another terminal, because `switch-client` cannot cross from another tmux server
to pairmux's named socket. While attached, windows follow the human's terminal size; a terminal
created with `new --size` (v1.11.0+) returns to its own size once the last client has left.

On pairmux's tmux server, the session's status line puts a hint before your global
`status-right`. It uses your configured prefix (normally `Ctrl-b`). If prefix `?` still runs
`list-keys -N`, it opens a **pairmux** menu. Press `d` to detach, `[` to scroll back (`q` leaves
copy mode), `n` or `p` for the next or previous terminal, `w` to choose a terminal, `N` to leave
a note for the terminal in the current window, or `?` for all tmux keys. The note item needs
tmux 3.3 or newer (older ones get the menu without it): its popup runs `pairmux note` directly,
with no shell in between, for the terminal pairmux recorded on the pane — never the window's
name, which a program can change. A custom or unbound `?` stays as it is,
and the hint only mentions detach. The status and menu settings are shared by clients on this
server. Setup is best effort and does not prevent an attach.

**Built-in backend.** Attaches *this* terminal straight to the pane — no session or window list, no
status bar — on the alternate screen, so the human's own scrollback is preserved.
The bottom row shows a hint for four seconds or until the first key, which works as usual.
Press `Ctrl-b` to see the available keys until you press the next one.

| keys | effect |
|------|--------|
| `Ctrl-b ?` | open help over the live screen |
| `Ctrl-b d` | detach and leave the program running |
| `Ctrl-b n` | leave a [note](#note) without typing it into the program |
| `Ctrl-b s` | detach and open the [session manager](#tui), or return to it if you came from there |
| `Ctrl-b r` | redraw the screen |
| `Ctrl-b Ctrl-b` | send a literal `Ctrl-b` to the program |
| `Ctrl-b` + any other key | dropped |

In help, press `d`, `n`, `s` or `r` directly. Any other key closes help without reaching the
program. The note editor accepts one line of up to 1,000 Unicode characters. Backspace or
`Ctrl-h` removes the last character, `Ctrl-u` clears the line, and Enter saves it. An empty
line, Esc, `Ctrl-c` or `Ctrl-g` cancels. Bracketed paste turns line breaks into spaces.
While a hint, help or prompt is visible, the client repaints from a local copy of the
program's screen. Effects outside the screen, such as bells and clipboard writes, do not
pass through during that time.

- With no name, opens the only live terminal; with several, fails with `E_BAD_ARGS` listing them.
- Works inside tmux (there is no nesting refusal), but refuses to attach a pane to itself.
- While attached, the pane takes the human's terminal size; with several humans attached, the most
  recent attach or resize sets it. It returns to its own size (`new --size`, 220x50 by default) when
  the last human detaches. On tmux,
  attach first releases any size the TUI set for its preview, so every window you switch to follows
  your terminal.
- On detach it prints `[detached from NAME] tell the agent what you did: pairmux note NAME "..."`;
  if the program exits while attached, it prints the exit message instead.

**`--ignore-size`** (v1.9.0+) attaches without a say in the terminal's size: attaching, resizing this window
and detaching never resize it, so you can watch a terminal from a second, smaller (or larger) window
without changing its size for whoever is working in it, or for the agent. The window shows the
terminal's screen anchored at the top-left: clipped to its top-left corner when the window is
smaller (a wide character cut by the right edge shows as a blank), padded with blank space when it
is larger, and the same as an ordinary attach when the sizes match. Typing, `Ctrl-b d` and the other
keys work as above, and the modes the program switched on (cursor and keypad keys, bracketed paste,
mouse and focus reporting) are set in this window too; mouse positions are the terminal's own, since
the corner is shared.

- Built-in backend: the screen is rendered for this window by the server rather than relayed as the
  program's output, which is drawn for another size. Updates are coalesced (at most about 60 a
  second, only the rows that changed), inside synchronized-update brackets; the cursor is hidden
  while it is outside the window. Only screen state is shown: the bell, OSC 52 clipboard writes,
  hyperlink targets and images are not passed on. The terminal keeps the size it has with nobody
  sizing it — its own size (`new --size`, 220x50 by default), or the size of a TUI preview fit that
  was already in effect — and an
  ignore-size client still counts as attached for `send`'s warning, `PaneAudience` and the TUI (which
  does not fit a terminal anyone is attached to). A built-in server started by an older pairmux
  cannot do this: the attach fails with `E_TMUX` rather than resizing the terminal.
- tmux backend: `tmux attach-session -f ignore-size`. tmux ignores the client's size only while a
  client without the flag is attached; when every attached client has it, tmux sizes the window from
  them.

**`--quiet`** shows no initial hint, sets up no tmux menu and omits the built-in
`Ctrl-b s` shortcut. On tmux the status line and the key table belong to every attached
client, so a quiet attach leaves in place what another attach set up; only
`PAIRMUX_ATTACH_HINT=0` removes it. Set `PAIRMUX_ATTACH_HINT=1` to show the hint and tmux menu even with
`--quiet`, or `PAIRMUX_ATTACH_HINT=0` to turn them off for an ordinary attach. The built-in
prefix key list and help still work. A quiet attach (v1.9.0+) prints nothing of pairmux's
own once the attach ends (no `[detached from …]` line, no
exit message), for a program that wraps `attach` and reports the outcome itself. The terminal is
still restored. On tmux, tmux's own `[detached (from session pairmux)]` line is discarded too: tmux
runs as a child process with its standard output (where that line goes) discarded, instead of
replacing the pairmux process.

**`--stream`** (v1.10.0+, built-in backend) attaches as a *stream client*: this terminal receives
the program's output as a stream, the way a terminal of its own would, and is never sent a redraw
of the screen in place of it. It is for a program that wraps `attach` and processes what it receives
— for example a filter that masks secrets by matching contiguous bytes before the output reaches a
page others can see. An ordinary attach is sent a rendering of the screen, drawn row by row, when it
attaches, when the terminal is resized, when it falls more than 4 MiB behind, and when the program
switches to or from the alternate screen or resets the terminal; in such a rendering a long line
that wrapped is no longer contiguous (and after a resize, rows are cut or padded).

What a stream client is guaranteed:

- **No rendering in place of output**, with one exception: when it attaches to a terminal that has
  already printed something, it is first sent one synchronisation frame — `ESC[?1049h` if the
  program is on the alternate screen, then a rendering of the current screen. A stream client that
  attaches before any output was processed (in particular to a [held](#held-output) terminal) gets
  no such frame: its stream begins with the program's first byte.
- **Never redrawn on a resize**, by anyone. The program is resized and told so (`SIGWINCH`) as
  usual, and repaints if it wants to.
- **Alternate screen switches and resets pass through as written**: `ESC[?47h/l`, `ESC[?1047h/l`,
  `ESC[?1049h/l` and `ESC c` reach this terminal, so it switches screens itself. (An ordinary attach
  keeps the terminal on the alternate screen and redraws instead.)
- **Lossless, with backpressure**: when more than 4 MiB is queued for a stream client, the terminal
  stops reading the program's output until the client catches up or leaves; nothing is dropped and
  nothing is replaced by a rendering. The program then blocks on its writes once the operating
  system's buffer is full, as it would on a terminal that is not keeping up. Everything else goes on
  meanwhile: `peek`, `send`, `kill`, `kill --all --server`, other attaches and detaches.

What it is not:

- **Not every byte the program wrote.** The output passes the same filter as an ordinary attach:
  terminal queries are answered by the server and removed (a cursor-position report must describe
  the terminal the program draws into), and the few mode changes that would break the attached
  terminal are removed (the kitty keyboard protocol, Win32 input mode, `DECCOLM`). A `DECSET` that
  also switches the alternate screen is passed on without those modes. See `internal/vt/doc.go`.
- **On Windows the output is ConPTY's**: conhost renders the console the program draws into as a VT
  stream, so what the program wrote is already re-rendered before pairmux sees it, and a long line
  may arrive split by cursor movement. The guarantees above concern what pairmux adds.

Other behaviour:

- It sizes the terminal exactly as an ordinary attach does, and counts as attached for `send`'s
  warning, `PaneAudience` and the TUI. With an ordinary attach on the same terminal, each gets its
  own stream.
- Nothing is written to this terminal except the program's output: no alternate screen of the
  attach's own, nothing restored on the way out except the terminal's input mode (raw mode is set
  and restored). It implies `--quiet`.
- There is no prefix key: every key, `Ctrl-b` included, goes to the program as typed. The attach
  ends when the program exits, or when the `attach` process receives `SIGINT`, `SIGTERM` or `SIGHUP`
  (in raw mode `Ctrl-C` is a key for the program, so these come from outside); the exit status is
  as for `--quiet`.
- Cannot be combined with `--ignore-size` (`E_BAD_ARGS`). On tmux it fails with `E_BAD_ARGS`: tmux
  redraws its clients from its own copy of the screen, so it has no such stream. A built-in server
  started by an older pairmux refuses it with `E_TMUX` rather than attaching an ordinary client.

### tui

An interactive session manager for humans, and what a bare `pairmux ls` opens at an interactive
terminal: the whole layer tree below this endpoint with live status, a preview of the selected
terminal, and single keys to attach (and come back on detach), create a terminal at the top or under
the selected one, kill or delete, delete every dead terminal's journal, leave a note, send a line,
fold subtrees and filter. Destructive actions ask first.

Every region is a box with its name and controls set into its border, and the key for each control
is highlighted. Every control is also a mouse button: click a row to select it, click it again to
attach, and scroll with the wheel. The TUI shows command output you need to read inside itself
instead of in scrollback. `1`/`2` (or `tab`) switch the preview between the terminal's **screen**
and its **activity** (what it is, then every command with exit code and duration, and each note and
whether its agent has seen it). `o` opens either view full screen and scrollable; the screen view
then shows the whole retained output history. `x` deletes every dead terminal's journal and shows
what it removed. `:` runs any pairmux command in the background and shows its readable output in the
same reader; `{}` stands for the selected path, and `↑` recalls the last command. The preview
shows the selected terminal's running command on its first line. While a terminal running a
full-screen program (Claude Code, Codex, vim…) is selected, its pane is resized to the preview box
so the program redraws to fit; shells and builds are never resized, a terminal someone is attached
to keeps their size, and the TUI gives every pane back its size when it quits. See
[The TUI](guides/tui.md) for a tour and the key map. `tui` needs an interactive terminal. On Windows it runs in Windows Terminal and in
Windows 10 1809+ conhost; a console without VT input fails with `E_BAD_ARGS` (use `ls --tree`,
`watch` or `attach` there), and a Git Bash (mintty) window is not a console. With Quick Edit on,
mouse clicks select text and the TUI receives none; the keyboard still works. `ui` is an alias.

```text
pairmux tui [--interval 1s]
```

### watch

Render a self-refreshing dashboard of every terminal until `Ctrl-C`. Awaiting-input rows are flagged `!!`, dead rows `xx`. In v1.12.0+ the row of a terminal that holds a coding agent ends in what its CLI last reported (`[claude working]`, `[codex idle]`, `[agy blocked]`), and an agent stopped at a permission prompt is flagged `!!` as well.

```text
pairmux watch [--interval 2s]
```

### report

From inside a pairmux terminal, push an update to its owner without waiting for a question.
`report` is the only command that crosses the caller's scope upward. It leaves a note on the
reporter's own row. The owner sees it in `notes` on the next `run` or `peek` on that terminal,
or wakes on it with `wait <name> --note`. Outside a terminal `report` fails with `E_BAD_ARGS`.

For a task the owner assigns, use [`ask`](#ask) or [`tell`](#tell) with `wait --turn`. With
hooks active, the worker's final answer comes back automatically.

```text
pairmux report <text...> | --file F
```

`--file F` (v1.21.0+) takes the report from a file, `-` from stdin, up to 1 MiB. Use it for an answer of many
lines, or with signs that a shell would change:

```bash
pairmux report --file - <<'END'
DONE. `go test ./...` passes; I added 3 tests.
END
```

```json
{"schema":"pairmux.v1","ok":true,"status":"reported"}
```

### note

Record a message for the agent driving a terminal. Unseen messages appear in the `notes` field of a subsequent `run` or `peek` envelope. `wait --human` resolves with the note text in `output`. An ordinary idle/pattern wait does not add a `notes` field. A note left while [attached](#attach) goes to the same journal.

```text
pairmux note <name> [text...]
```

When stdin and stdout are terminals, `pairmux note build` prompts with
`note for the agent driving build: ` and reads one line. An empty line returns
`cancelled` and records nothing. With `--json`, the prompt goes to stderr. If either
stream is redirected, supply the text as an argument or the command exits with usage error 2.

```bash
pairmux --json note build "use the staging token, not prod"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"noted","terminal":"build","next":["the agent sees this note in its next run/peek, or as output from pairmux wait build --human"]}
```

The note then surfaces on a subsequent `run` or `peek`:

```bash
pairmux --json run build "echo resumed"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"duration_ms":101,"output":"resumed","notes":["use the staging token, not prod"]}
```

### export (v1.8.0+)

Write a terminal's journal (live, dead or killed) as a replay: an asciicast v2 file or one
self-contained HTML page with a player. Redaction is on by default and is best effort; see
[Export and replay a session](guides/export-replay.md) for the timing and redaction model and the
list of what it does not catch.

```text
pairmux export <name> (--cast | --html) [-o FILE|-] [--force] [--cmd N | --range A:B|A:end] [--prev]
               [--idle-limit 2s] [--size COLSxROWS] [--max-size 64MB]
               [--redact RE]... [--keep-identity | --no-redact]
```

- `-o`/`--output` names the file (default `<name>-<UTC time>.cast|.html` in the current
  directory; a path's `/` becomes `_`). `-o -` writes to stdout and the summary to stderr; it
  cannot be combined with `--json`. On macOS and Linux files are created 0600; an existing file is refused with
  `E_EXISTS` unless `--force`.
- `--cmd N` exports one command, `--range A:B` commands A through B (`A:end` to the end), `--prev`
  the `<name>.prev` archive.
- `--idle-limit` caps every pause (default `2s`, `0` keeps real gaps). `--size` sets the screen
  size (default: the built-in backend's recorded size, else the live pane's, else 220x50).
- `--max-size` bounds the HTML page (default 64 MB); a larger one fails with `E_BAD_ARGS`.
- `--redact RE` adds a pattern (repeatable), `--keep-identity` leaves the home directory, user name
  and host name unmasked, `--no-redact` masks nothing. OSC/DCS strings and device queries are
  dropped in every case.
- `timing` is `recorded` (built-in backend, from `raw.timing`, v1.8.0+), `reconstructed` (tmux, or older
  journals: estimated between journal events) or `mixed`.

```bash
pairmux --json export build --cast -o build.cast
```

```json
{"schema":"pairmux.v1","ok":true,"status":"exported","terminal":"build","export":{"path":"/home/me/build.cast","format":"cast","bytes":3821,"timing":"reconstructed","duration_ms":2652,"events":26,"markers":5,"from_offset":0,"to_offset":2573,"redacted":true,"masked":{"github-token":4,"identity-user":6,"secret-prompt":2},"dropped_sequences":15},"next":["redaction is best-effort: review /home/me/build.cast before sharing it","timing is reconstructed: output between journal events is placed at the start of its gap, not at its real pace"]}
```

`export` is a human command and has no MCP tool.

### approve (v1.8.0+)

Run the command an [approval policy](guides/approval-policy.md) held back on a terminal, exactly
as `run` would have started it (or deliver the held-back `send`), and wake the agent waiting on the
decision. It does not wait for the command; the agent's `wait --human` follows an approved `run` to
completion and returns `done`, and returns `approved` for an approved `send`.
`--id` pins the request you read, so a request that replaced it is not approved by mistake.
Approval previews escape Unicode format characters, including bidirectional overrides and
zero-width joiners. If the dialog marks a preview as truncated, read `pairmux ls --plain --tree`
before deciding. `pairmux --json ls --tree` includes the original held command, rule and reason.

```text
pairmux approve <name> [--id ID]
```

Only a person may approve. It fails with `E_HUMAN_ONLY` inside a pairmux terminal
(`PAIRMUX_SCOPE`/`PAIRMUX_NAME` set), in an agent's tool shell (`CLAUDECODE`, `CODEX_SANDBOX`,
`GEMINI_CLI`, `OPENCODE`), and when stdin is not an interactive terminal. It is not an MCP tool.
These checks stop an agent approving its own request in the normal course of things; they are
environment checks that a determined process can get around. If a command is still running in the
terminal, approve fails with `E_BUSY` and the request stays pending. A failure to record the
decision returns `E_INTERNAL` and leaves the request pending without typing anything. Check
`next` for warnings about missing records after delivery. Only a known failure before input
can restore a request. If a write might have reached the pane, the request stays cleared and
a note warns the agent (`human-done` on `wait --human`). Check `pairmux peek NAME --screen`
first. Do not retry the input.

```json
{"schema":"pairmux.v1","ok":true,"status":"approved","terminal":"build","mode":"hooks","approval":{"id":"ce2aa9361fc7","kind":"run","command":"git push --force","action":"ask","rule":"...","reason":"force push rewrites remote history","source":"/home/me/.config/pairmux/policy:13","requested_at":"2026-12-01T09:12:40Z","requester":"pid 4242, agent shell ($CLAUDECODE)","cmd_id":7},"next":["pairmux attach build   # watch it","pairmux peek build"]}
```

### deny (v1.8.0+)

Drop the held-back command and leave the reason for the agent as a note. Anyone may deny, the agent
included (to withdraw a request): it is the direction that runs nothing.

```text
pairmux deny <name> [reason...] [--id ID]
```

The agent's `wait --human` wakes with status `denied` and the reason in `output`. Run from an agent
context (`PAIRMUX_SCOPE`, `PAIRMUX_NAME`, or an agent tool-shell variable set), it is not a human's
decision: the reply, the journal note, and the waiting agent's `wait` all say `withdrawn` instead.

### policy (v1.8.0+)

Show, test, or create the approval policy file. None of these touch a terminal.

```text
pairmux policy [show]           # path and rules, or no-policy
pairmux policy check "<cmd>"    # which rule (if any) a command matches; nothing is run
pairmux policy init             # write the starter rules; refuses to overwrite
```

```json
{"schema":"pairmux.v1","ok":true,"status":"ask","approval":{"command":"git push --force","action":"ask","rule":"...","reason":"force push rewrites remote history","source":"/home/me/.config/pairmux/policy:13"},"next":["run would hold it until a human runs pairmux approve"]}
```

### notify (v1.8.0+)

Configure and test where `wait --notify` reaches you when you are away from the desk. This is a
human command; `note` is the different thing — a message to the agent. **New in v1.8.0**: on
v1.7.0 and older, `pairmux notify` is an unknown command and `wait --notify` sends only the desktop
notification, with no `notified` field.

```text
pairmux notify                 # show the targets in effect, credentials redacted
pairmux notify add [TARGET]    # append a target to the config file (read from stdin when omitted)
pairmux notify test            # send a test notification to the desktop and every target
```

A target is one of:

| target | delivery |
|--------|----------|
| `https://ntfy.sh/<topic>` | ntfy: `POST` of the message as text, with `Title`, `Tags: computer` and `Priority: high` headers |
| `https://hooks.slack.com/services/...` | Slack incoming webhook: `{"text": ...}` |
| `https://discord.com/api/webhooks/...` | Discord webhook: `{"content": ...}` |
| `https://api.telegram.org/bot<token>/sendMessage?chat_id=<id>` | Telegram `sendMessage`: `{"chat_id": ..., "text": ...}`; other query parameters (e.g. `message_thread_id`) are passed through |
| `https://api.day.app/<device key>` | Bark: `{"title": ..., "body": ..., "group": "pairmux"}` |
| any other `http(s)://` URL | generic webhook: `{"schema":"pairmux.notify.v1","title","message","host","terminals":[...],"projects":[...],"attach":[...]}` (`projects` aligned with `terminals`, `""` when unknown) (`"test": true` from `notify test`) |
| `<kind>+<url>` | an explicit kind (`ntfy`, `slack`, `discord`, `telegram`, `bark`, `webhook`) for a URL whose host is not recognised, e.g. a self-hosted `ntfy+https://ntfy.example.com/alerts` |
| `cmd <command line>` | runs the command with `/bin/sh -c` (PowerShell on Windows). The notification is in `PAIRMUX_NOTIFY_TITLE`, `PAIRMUX_NOTIFY_MESSAGE`, `PAIRMUX_NOTIFY_TERMINALS` (space-separated), `PAIRMUX_NOTIFY_ATTACH` (one command per line), `PAIRMUX_NOTIFY_PROJECTS` (one per line, aligned with the terminals, empty when unknown), `PAIRMUX_NOTIFY_HOST`, and `PAIRMUX_NOTIFY_TEST=1` for a test; stdin carries the title and message. The command line is never built from the notification. Its output is discarded and only its exit status is reported. `PAIRMUX_NOTIFY` and `PAIRMUX_NOTIFY_CMD` are removed from its environment. |

Configuration, highest precedence first: `PAIRMUX_NOTIFY` / `PAIRMUX_NOTIFY_CMD` (either one set
replaces the file entirely; `PAIRMUX_NOTIFY=off` disables off-desk delivery), then the config file
(`$XDG_CONFIG_HOME/pairmux/notify.conf`, else `%AppData%\pairmux\notify.conf` on Windows, else
`~/.config/pairmux/notify.conf`): one target per line, `#` comments. `notify add` creates the file
with a commented template. On macOS and Linux it is mode `0600`, an existing file is tightened to
`0600`, and `notify`/`doctor` flag a file other users can read. On Windows mode bits do not
describe access: pairmux sets no access list, the file inherits that of its directory (`%AppData%`
is private to the user by default), and no permission check is made. There is no
flag that takes a target: a URL on a command line would land in `ps`, shell history and the agent's
transcript. An invalid entry is skipped and reported by its position, never quoted.

What a notification contains: the terminal(s) as you would address them from the top of the tree
(`worker/tests` for a sub-agent's terminal); each terminal's project, the basename of the directory
it was created in (recorded by `new` as `cwd` in its metadata; a terminal created before that was
recorded names none); the host name; and the command that attaches (`pairmux attach worker/tests`,
or `pairmux --socket S attach NAME` for an endpoint that is not below the default one). Never
terminal output, the prompt, or a full path. There is no option to leave the project out; for a
different message use a `cmd` target.

`notify add` is for the human. It fails with `E_HUMAN_ONLY` when any agent marker is set —
`PAIRMUX_SCOPE`, `PAIRMUX_NAME`, or a variable agent CLIs export to their tool shells (`CLAUDECODE`,
`CODEX_SANDBOX`, `CODEX_SANDBOX_NETWORK_DISABLED`, `GEMINI_CLI`, `OPENCODE`) — whether or not stdin
is a terminal. `notify` and `notify test` work everywhere. This is a guardrail for cooperative
agents, not a boundary: the file belongs to the user and any process running as the user can edit
it. No MCP tool configures targets.

`notify` and `note` are one letter apart: `pairmux notify deploy "..."`, where `deploy` is a
terminal (or more words follow), fails with a hint to use `pairmux note deploy "<text>"`, and
`pairmux note add|test|status ...` with no terminal of that name points at `pairmux notify`.

```json
{"schema":"pairmux.v1","ok":true,"status":"sent","output":"source: /home/me/.config/pairmux/notify.conf\ntargets:\n  ntfy https://ntfy.sh\n","notified":[{"target":"desktop","status":"sent"},{"target":"ntfy https://ntfy.sh","status":"sent"}]}
```

`notify test` reports `status: issues` when any delivery failed. `doctor` lists the targets in
effect (redacted) under `off-desk notify`.

### doctor

Probe the environment. The first check, `backend`, names the selected backend, why it was chosen
(for example `tmux is installed` or `tmux is not installed`), and the tmux version or the built-in
server's socket path; it notes `tmux not installed (not required)` when relevant. The remaining
checks cover state-namespace writability, per-shell completion tier (probed on an isolated throwaway
endpoint of the selected backend), the coding agent CLIs on `PATH`, the approval policy, the
notification backend, and the off-desk `notify` targets in effect (redacted; a skipped entry, or on
macOS and Linux a config file other users can read, is an issue).

One row per agent CLI found (`agent claude`, `agent codex`, `agent agy`; a single `agents` row when
none is on `PATH`) says what `ask` and `wait --turn` will get from it on this machine: `reports its
turns to pairmux`, `reports completed turns only`, or `does not report turns` with the reason, in
which case those commands fall back to the screen holding still. The answer comes from the code
`new` uses when it starts that CLI, so it depends on the CLI's version and the operating system.
To find it, `doctor` runs `<program> --version` and reads what `new` reads (Codex's `config.toml`
for a `notify` program to keep, agy's `settings.json`); it writes nothing and starts no agent. These
rows never turn the status to `issues`: an agent pairmux cannot listen to is not a broken install.

The `approval policy` row gives the policy file's path and number of rules, never a rule's text.
A policy that cannot be read or parsed is an issue, because every gated command is refused with
`E_POLICY` until a human fixes it.

A completed probe keeps `ok:true` and uses
`status:"ok"` when every required check passes or `status:"issues"` with a fix hint otherwise.
Invalid arguments and invalid socket configuration still return a normal error envelope.

```text
pairmux doctor
```

From v1.15.0, with `--json` the answer also lists every check under `checks`, in the order of the
report:
`name`, `ok`, `detail` and, when there is one, `fix`. `ok: false` is a failed check. A `fix`
beside `ok: true` is a suggestion and does not make the status `issues`. Match on `name`, which
stays the same between releases: `backend`, `state dir`, `live probe`, `agent claude`,
`agent codex` and `agent agy` (or a single `agents` row when none is on `PATH`),
`approval policy`, `notifier`, `off-desk notify` and, when they apply, `secret prompts`,
`built-in server log` and `previous server log`. `detail` is written for a person and its
wording can change. To print the failed checks:

```bash
pairmux --json doctor | jq -r '.checks[] | select(.ok | not) | "\(.name): \(.detail)"'
```

When present, `doctor` prints the paths of the built-in server's current log and the previous
crash log for this endpoint. JSON includes the same paths in `server_logs.current` and
`server_logs.previous`. The next server saves the last 1 MiB of a nonempty log in `.log.1`
before starting a fresh log. Clean exits normally remove the current log. If the archive
cannot be written, startup continues with a warning. If the current log exceeds 4 MiB at that
point, the server keeps its newest 2 MiB in place. A clean exit preserves the unarchived log.

The report is environment-dependent: it prints the absolute endpoint-specific state namespace and
only the shells available to the probe. A healthy text response begins with `ok`; a completed probe
with failed checks begins with `issues` and lists the corresponding fixes.

`hooks-no-C` is a diagnostic tier for shells (notably bash 3.2, and PowerShell on Windows) that emit
OSC 133 A/D marks but no C mark; those terminals still store `mode:"hooks"`. Fish 4+ supplies OSC 133 natively. If fish emits
no ready mark, `new` degrades it to `mode:"sentinel"` and uses fish's `$status` in the marker.

### version

Print the build version.

```bash
pairmux --json version
```

```json
{"schema":"pairmux.v1","ok":true,"status":"ok","output":"0.1.0-dev"}
```

### update (v0.6.0+)

Update **only the currently running, verified persistent uv tool installation** of pairmux,
including one created by the Bash/WSL installer. No tmux installation or terminal access is needed.

**On Windows** the command works for a persistent uv install, with the differences described under
Ownership checks and Windows replacement below. Managed terminals may stay open: the built-in
server runs from its own copy of the executable.

```text
pairmux update
```

There are no command-specific flags or positional arguments; global `--json` is supported. No
force, version-selection, source-selection, bootstrap, sudo, or automatic-update mode is provided.
The command never installs or updates uv, edits shell profiles, or touches tmux terminals. It does
not convert or change Homebrew, RPM, pipx/pip, manual/development installs, or temporary uvx runs.

**v0.5.3 and older lack this command.** First use `uv tool install --upgrade pairmux` with normal
uv configuration to obtain v0.6.0+ when available. Other installation types should use their own
manager or manual replacement, not this command.

**Ownership checks.** The resolved running executable, its regular non-symlink `uv-receipt.toml`,
and `uv tool list --show-paths` must agree on one persistent pairmux tool and its single entrypoint.
The entrypoint must be a symlink resolving to that executable. On Windows uv copies its entrypoint
instead of linking it, so the recorded `pairmux.exe` must be a regular, non-link file whose bytes
equal the tool environment's `Scripts\pairmux.exe`; when the copy is the running executable, the
environment is found from uv's listing of its default tool directory. An install made with a custom
`UV_TOOL_DIR` is therefore refused in that case, with a hint to run that tool environment's
`pairmux\Scripts\pairmux.exe update`. Verified custom tool/bin directories
are retained, not inherited `UV_TOOL_DIR`/`UV_TOOL_BIN_DIR` guesses. Missing, malformed, oversized,
ambiguous, escaped/multiline-path, or control-character receipt/listing data fails closed. Paths
containing ` (` are unsupported because uv's unquoted name/path display would be ambiguous. The
receipt and entrypoint are checked again before reinstalling; these checks are not a guarantee
against all races or a network-free/write-free preflight (uv's list query may take its tool-root
lock).

**Source and version policy.** uv must already be installed. The updater clears every inherited
`UV_*` setting, ignores uv configuration, and reinstalls only wheels from
**`https://pypi.org/simple`**, with persistent cache disabled and no source builds. It replaces old
exact pins, constraints, indexes, and extras rather than retaining them. This differs from an
ordinary `uv tool install pairmux`, which uses normal environment/configuration. uv may separately
obtain managed Python from Astral upstream; that download is not from PyPI.

The selected wheel is the latest compatible **stable** release at or above the running version's
numeric core. Recognized alpha/beta/rc versions can advance to their core's final or a later stable
release, never an older stable core. Dev/snapshot or unrecognized versions are refused. After uv
succeeds, the command runs the verified installed executable's `version` to check the result.

**Result and recovery.** A version change returns `updated`; a same-version reinstall returns
`refreshed`, not a no-op. `output` contains old/new versions, the fixed source index, and the
absolute installed entrypoint; no new envelope fields are added. For example, a same-version run
after v0.6.0 is available:

```bash
pairmux --json update
```

```json
{"schema":"pairmux.v1","ok":true,"status":"refreshed","output":"pairmux 0.6.0 -> 0.6.0\nsource: https://pypi.org/simple\ninstalled: /home/alice/.local/bin/pairmux"}
```

**Windows replacement.** Windows cannot overwrite or delete a running executable, but it can rename
one. Before uv runs, the copy in uv's executable directory and the environment's
`Scripts\pairmux.exe` are renamed to `pairmux.exe.old-<pid>` (in that directory and in the tool root,
respectively). If uv fails, they are renamed back, unless uv already created a new file there; the
error message says where the previous executables are. After a successful update the command deletes
them, and one that is still running (this process) is deleted by the next update, which also removes
leftover `.old-*` files from earlier runs. Programs already running keep running the old executable
until restarted.

Ownership, unsupported-version, missing-uv, subprocess, and post-update verification failures emit
`ok:false`, `status:"error"`, and `error.code:"E_UPDATE"` with an actionable `error.hint` mirrored
into `next`. Automatic rollback is not guaranteed; inspect `pairmux version` and use the original
manager, or manually recover a uv install with `uv tool install --upgrade pairmux` (normal uv
configuration applies). The updater never bootstraps uv as error recovery. For example, if uv is
missing:

```json
{"schema":"pairmux.v1","ok":false,"status":"error","next":["Install uv from https://docs.astral.sh/uv/getting-started/installation/ and retry pairmux update."],"error":{"code":"E_UPDATE","message":"uv was not found on PATH or in ~/.local/bin","hint":"Install uv from https://docs.astral.sh/uv/getting-started/installation/ and retry pairmux update."}}
```

Exit codes are **0** for `updated`/`refreshed`, **1** for `E_UPDATE`, and **2** for invalid arguments
(`E_BAD_ARGS`). uv's subprocess output is captured rather than mixed into the single JSON envelope.

### skill install

Install the embedded canonical Agent Skill. A named target creates its skill directory; `all` only
installs into agent configuration directories that already exist and reports the rest as skipped.

```text
pairmux skill install [--target T|all] [--dry-run]
```

`-t` is an alias for `--target`; for example, `pairmux skill install -t all`.

Targets: `claude-code`, `codex`, `gemini`, `antigravity` (alias `agy`), `cursor`, `opencode`,
`copilot`, `windsurf`, `kiro`, `amp`, `cline`, `roo-code`, `kilo-code`, `droid` (Factory),
`qwen-code`, `goose`, `crush`, `augment`, `continue`, `junie`, `trae`, `trae-cn`, `qoder`,
`codebuddy`, `iflow`, `lingma`, `openhands`, `mistral-vibe`, `devin`, `rovodev`, `tabnine`,
`forgecode`, `zencoder`, `command-code`, `grok`, `hermes`, `cortex`, the `~/.agents/skills` readers
`kimi`, `warp`, `zed` and `pi`, and the cross-agent `agents` directory.
See [Agent Skills](skills.md) for paths and evals. `skill install -t cursor` writes the
project-relative `.cursor/skills/pairmux/`; [`setup`](#setup-v180) uses Cursor's user-level skills instead. `-t all` looks for `.cursor` in the current directory only; when it skips Cursor there
while `~/.cursor` exists, the skip line says so and points at `setup` or at running it inside a project.

### setup (v1.8.0+)

Connect pairmux to the coding agents on this machine in one step: install the skill for each
detected agent and, with `--mcp`, register `pairmux mcp serve` with the agents pairmux knows how to
configure. Works without a multiplexer. **New in v1.8.0**: on v1.7.0 and older, `pairmux setup` is
an unknown command; use [`skill install`](#skill-install) and the MCP configuration under
[`mcp serve`](#mcp-serve) instead.

```text
pairmux setup [--agent A[,B]] [--mcp | --no-mcp] [--no-skill] [--yes] [--dry-run]
```

| flag | meaning |
|---|---|
| `--agent A[,B]` | Only these agents (repeatable; `-t`/`--target` are aliases). Names and aliases are the [`skill install`](#skill-install) targets. Default: every agent detected in your home directory, by the same directory checks `skill install -t all` uses (Cursor by `~/.cursor`). |
| `--mcp` | Also register the MCP server. Off by default (see below). |
| `--no-mcp` | Do not register the MCP server (the default; accepted so scripts can say so). |
| `--no-skill` | Do not install the skill (needs `--mcp`). |
| `--yes`, `-y` | Apply without asking. |
| `--dry-run` | Print the plan and write nothing. |

**When it writes.** setup always prints its plan first. At a person's interactive terminal it then
asks `Apply these N changes? [Y/n]`. Anywhere else (stdin or stdout not a terminal, `--json`,
`TERM=dumb`, inside a pairmux terminal, or an agent's shell such as Claude Code's or Codex's) it
never prompts and never writes without `--yes`: it returns status `planned` with
`pairmux setup --yes …` in `next`. An agent that runs `pairmux setup` therefore gets the plan back
immediately.

**Scope.** Everything is user-global: the skill goes to the agent's user skills directory (as
`skill install` writes it), and MCP registrations go to the agent's user configuration.

**Cursor's skill.** Cursor's documentation describes user-level skills in `~/.cursor/skills/` and
says Cursor also loads `~/.claude/skills/`. When this run installs, or finds up to date, the skill in
`~/.claude/skills/pairmux/`, setup reports Cursor's skill as `covered` and writes no second copy
(a skill in both places appears twice in Cursor; setup says so when it finds an old
`~/.cursor/skills/pairmux/`). Otherwise it installs to `~/.cursor/skills/pairmux/`. It does not rely
on `~/.agents/skills/` for Cursor. This follows Cursor's documentation and has not been checked
against a running Cursor. `pairmux skill install -t cursor` is unchanged and still project-relative.

**Why MCP is opt-in.** The skill and the MCP server expose the same operations; an agent with a shell
tool needs only the skill. An MCP client loads every tool schema into every session: pairmux's 12
tool definitions are about 10 KB of JSON, while a skill costs its front matter (about 1 KB) until it
is used. Add `--mcp` when your client prefers typed tools or has no shell tool.

**MCP registration.** Only when `--mcp` is given:

| agent | how | file |
|---|---|---|
| Claude Code | `claude mcp add --scope user pairmux -- <pairmux> mcp serve`, when `claude` is on PATH. Otherwise the command and JSON are printed; setup never edits `~/.claude.json`, which holds Claude Code's session state and is rewritten by running sessions. | `~/.claude.json` (`$CLAUDE_CONFIG_DIR/.claude.json` when set) |
| Codex | `codex mcp add pairmux -- <pairmux> mcp serve`, when `codex` is on PATH. Otherwise setup appends a `[mcp_servers.pairmux]` table, unless the file defines `mcp_servers` another way or has multi-line strings. | `~/.codex/config.toml` (`$CODEX_HOME/config.toml` when set) |
| Cursor | Inserts `mcpServers.pairmux` into the JSON file, or creates the file. | `~/.cursor/mcp.json` |
| OpenCode | `opencode mcp add --global pairmux -- <pairmux> mcp serve`, when `opencode` is on PATH. Otherwise the command and JSON are printed, because the file's shape depends on the OpenCode version. | `~/.config/opencode/opencode.json` |

`<pairmux>` is an absolute path, because GUI clients do not inherit your shell's PATH, and Claude
Code's and Codex's configuration is shared with their desktop and IDE surfaces. It is the `pairmux`
found on PATH, exactly as found: a stable entry such as `~/.local/bin/pairmux` or
`/opt/homebrew/bin/pairmux`, never the version-specific file a link points to. Only when pairmux is
not on PATH is the running executable used; if its path contains a package manager's directory
(`Cellar`, `Caskroom`, `uv/tools`, `pipx/venvs`, `site-packages`) or a version-number directory
(such as `1.7.0`), the plan warns that the entry will break when pairmux is upgraded or moved, and
that putting pairmux on PATH and rerunning fixes it. An executable that will not exist later (a
`uvx` run, a `go run` build, anything in the temp directory) is never registered; setup skips MCP
and asks you to install pairmux persistently (`uv tool install pairmux`). The plan says the server
"can be registered"; only the results say "registered".

**Safety rules for config files.**

- An existing `pairmux` entry is never changed, whatever it runs. One that runs a `pairmux` (any
  path) with `mcp serve` is reported `already registered`; anything else is reported and left
  unchanged. One whose command is an absolute path that no longer exists (for example after an
  upgrade removed a versioned directory) is reported `stale`, with the agent's remove-and-add
  commands, or the replacement JSON for Cursor, under `manual steps`.
- Codex's `config.toml` is appended to only when that is certain to stay valid: setup refuses when
  `mcp_servers` is a root key or inline table, an array of tables, when a plain `[mcp_servers]`
  table already defines `pairmux` as a key, or when the file has multi-line strings.
- A JSON edit inserts the new member at a byte offset found by parsing the file; every other byte
  (key order, unknown fields, formatting) stays as it was. A file with comments or trailing commas
  (JSONC), a parse error, a non-object root or `mcpServers`, or a repeated key is not edited: setup
  prints the snippet and the file path instead, and the step is `manual`.
- Before an existing file is edited, it is copied to `<file>.pairmux-backup-<UTC timestamp>`. The
  new content is written to a temporary file in the same directory and renamed over the old one,
  keeping its permissions. A symlinked config (for example from a dotfiles manager) is followed and
  the link is kept.
- Agent CLIs run with no stdin and a 60-second deadline.

Running setup again changes nothing that is already in place and says so (`unchanged`). A skill
whose files differ from this executable's bundle is reported as `update` and refreshed.

```bash
pairmux --json setup --mcp
```

```json
{"schema":"pairmux.v1","ok":true,"status":"planned","output":"pairmux setup (user-global; skill bundle from pairmux X.Y.Z)\nMCP server command: /home/alice/.local/bin/pairmux mcp serve (can be registered for claude-code, codex, cursor and opencode)\n38 other supported agents not detected (add one with --agent NAME)\n\nplan:\n  claude-code  skill install ~/.claude/skills/pairmux\n  claude-code  mcp   run     claude mcp add --scope user pairmux -- /home/alice/.local/bin/pairmux mcp serve  (writes ~/.claude.json)\n  codex        skill install ~/.agents/skills/pairmux\n  codex        mcp   run     codex mcp add pairmux -- /home/alice/.local/bin/pairmux mcp serve  (writes ~/.codex/config.toml)\n","next":["pairmux setup --yes --mcp   # apply this plan (nothing was written)"]}
```

| status | meaning |
|---|---|
| `dry-run` | `--dry-run`: the plan, nothing written. |
| `planned` | No `--yes` and no person to ask: the plan, nothing written. |
| `applied` | Every planned step was done. |
| `partial` | The planned steps were done, and some steps need you (snippets under `manual steps`). |
| `unchanged` | Nothing to do. |
| `cancelled` | The person answered no. |

A step that fails does not stop the others; the reply is then an `E_SETUP` error whose `output`
lists every result. Exit codes: **0** for the statuses above, **1** for `E_SETUP` or an unknown
agent, **2** for invalid flags.

### mcp serve

Serve typed pairmux tools over the newline-delimited MCP stdio transport. The server implements MCP
protocol revision `2025-11-25`; stdout is reserved for JSON-RPC messages and diagnostics go to stderr.

```text
pairmux mcp serve [--layer NAME] [-- COMMAND ARGS...]
```

`-- COMMAND ARGS...` (v1.20.0+) serves nothing. It runs one pairmux command as the client of that
server would, in the same layer and with the same limits, prints the JSON reply and exits. An
integration adds it to the command line its client is configured with, and needs no rules of its own:
`pairmux mcp serve --layer trainer -- wait train --done --cmd 1`. Only the
commands that the server's tools run are accepted (`events` with `--wait`), so each call gives one reply.
v1.21.0+: with `--layer`, `deny` too, with which an agent takes back its own held input.

`--layer NAME` (v1.19.0+) gives the client a [layer](guides/agent-hierarchy.md#an-agent-outside-pairmux)
of its own below the endpoint it is started on. It can drive the terminals it opens there and
whatever those drive, not yours or another client's, and the commands kept for a person refuse it.
Started again with the same name, it finds the same terminals. From above you address them as
`NAME/<terminal>`; `pairmux ls --tree` and the TUI list them, and `pairmux kill NAME` ends the whole
layer.

Configure an MCP client to launch `pairmux` directly with arguments `["mcp", "serve"]`. `tools/list`
advertises `pairmux_new`, `pairmux_run`, `pairmux_peek`, `pairmux_wait`, `pairmux_send`,
`pairmux_ask` (v1.12.0+), `pairmux_log`, `pairmux_ls`, `pairmux_events`, `pairmux_kill`,
`pairmux_note`, `pairmux_report` and `pairmux_doctor`, each with a closed JSON Schema.

`pairmux_ask` requires `terminal` and `message`. It waits by default. Pass `timeout` as a Go
duration or `until` (v1.14.0+, Go regex) while waiting, or set `wait:false` to use `tell` and
omit `timeout` and `until`. Optional `steer:true` and `no_brief:true` correspond to `--steer`
and `--no-brief`. Both tools accept a comma list in `terminal` for one layer. `pairmux_ask`
gathers answers by default. For example, send
`{"terminal":"a,b","message":"Find missing tests","wait":false}`, check each delivery and
then call `pairmux_wait` with `{"terminal":"a,b","turn":true,"all":true}` (and optional `until`
with `turn:true`). Omit `all` for first-wins or a single worker. For shells use `done:true` with
`all:true`.

`skill install` is intentionally not exposed because it writes agent configuration.

Every tool invokes this same executable with an argv array and `--json`; no wrapper shell is involved.
When that subprocess returns a valid `pairmux.v1` envelope, the envelope is exposed in
`structuredContent` and duplicated as JSON text for compatibility. An envelope with `ok:false`
becomes a tool result with `isError:true`. Schema validation failures, executor/capture failures,
malformed MCP requests, and unknown tools are MCP-level errors and do not carry a CLI envelope. Tool
annotations conservatively flag command execution, input, and terminal kills as potentially
destructive so clients can request user approval.

The server caps each tool subprocess's stdout at 1 MiB and stderr at 64 KiB. If either stream exceeds
its limit, the call returns an actionable tool error instead of forwarding partial output. Narrow a
large `pairmux_log` call with `command_id`, `grep`, or a smaller `range`; the underlying journal
remains complete.

See the official [MCP lifecycle](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle),
[stdio transport](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports), and
[tool result semantics](https://modelcontextprotocol.io/specification/2025-11-25/server/tools).
