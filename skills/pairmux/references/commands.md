# pairmux command reference

## Contents

- [Invocation, backend and shell selection](#invocation-backend-and-shell-selection)
- [The envelope schema](#the-envelope-schema)
- [Agent commands](#agent-commands)
- [Human and maintenance commands](#human-and-maintenance-commands)
- [Completion-detection modes](#completion-detection-modes)

## Invocation, backend and shell selection

Ordinary CLI replies support `--json` (before or after the command) for compact `pairmux.v1`
envelopes; without it you get friendly text. Exceptions: `help` is plain text even with `--json`,
`attach`/`watch` are interactive human interfaces, and `mcp serve` speaks MCP JSON-RPC over stdio,
not CLI envelopes. Global flags:

| flag | meaning |
|------|---------|
| `--json` | emit a compact JSON envelope instead of the text block |
| `--socket S` | use endpoint `S` (tmux socket or built-in server name; isolates a set of terminals); overrides `$PAIRMUX_SOCKET` |
| `--` | end global-flag parsing, for a command that itself contains `--json`/`--socket` |

`PAIRMUX_BACKEND=auto` (or unset), from v1.0:

1. **Windows:** built-in ConPTY backend (Windows 10 1809+); no tmux required.
2. **Unix endpoint already running built-in:** keep using it, unless tmux is also available and a
   tmux server is running for that endpoint too; when both run, tmux wins.
3. **Otherwise:** available tmux 3.2+ → tmux; absent or known-too-old tmux → built-in PTYs.

Explicit `PAIRMUX_BACKEND=tmux` or `builtin` pins the backend; `tmux` on Windows is `E_BAD_ARGS`.
Terminals inherit the selected backend, keeping nested layers on it. `doctor` shows the choice/reason.
Each endpoint has an isolated hashed directory beneath `<state root>/.sockets/`, separately per backend;
equal names cannot share metadata, and `ls` lists only the selected backend's terminals.

**Shell precedence:** `PAIRMUX_SHELL` > `SHELL` > OS fallback. Unix falls back to `bash`.
Windows honors `SHELL` only when it names a real file (an exported `/usr/bin/bash` often does not);
its fallback is `pwsh.exe`, then `powershell.exe`, then `COMSPEC`, else `cmd.exe`. Write `run` commands
in the selected shell's syntax. PowerShell is a fallback, not an unconditional Windows shell.

Other environment variables:

- `PAIRMUX_SOCKET`: default endpoint. **Inside a pane this is its child layer**, not the layer
  that owns the pane; report to the owner with `pairmux report` (see
  [collaboration](collaboration.md#reporting-from-inside-a-pane)).
- `PAIRMUX_SCOPE` (set inside every pane): the highest layer its processes may address — its own
  child layer. Anything above or beside it is `E_SCOPE`. `PAIRMUX_OWNER_SOCKET`: the owner's layer,
  where `report` writes. See [hierarchy.md](hierarchy.md).
- `PAIRMUX_AGENT_HOOKS=0` (v1.12.0+) — disable turn hooks for new program terminals.
- `PAIRMUX_CODEX_HOOKS=notify` (v1.12.0+) — keep only Codex's end-of-turn notification.
- `PAIRMUX_NO_TUI`: non-empty keeps a bare `ls` a listing even at an interactive terminal.
- `PAIRMUX_STATE_DIR`: journal root; otherwise `$XDG_STATE_HOME/pairmux`, then `~/.local/state/pairmux`.
- `PAIRMUX_TMPDIR`: built-in runtime directory for the socket, locks, `<socket>.log` and any `<socket>.log.1` crash log. See troubleshooting.
- `PAIRMUX_SECRET_PROMPT_RE`: extra secret-prompt wording (RE2), validated by `doctor`.
- `PAIRMUX_CONSOLE_PROBE=0|off|false|no`: Windows only; stops the helper that reads a console's input mode.
- `PAIRMUX_NAME`, `PAIRMUX_STATE_NAMESPACE`, `PAIRMUX_TERMINAL_DIR`: pane identity and canonical state
  locators supplied by pairmux; do not derive other endpoints from them.

## The envelope schema

In CLI envelopes, `schema` and `ok` are always present; other fields are contextual (empty optional
fields are omitted, but zero `exit_code`/`duration_ms` values are meaningful).

| field | type | meaning |
|-------|------|---------|
| `schema` | string | always `"pairmux.v1"` |
| `ok` | bool | `true` on success, `false` on error |
| `status` | string | result state (see below) |
| `terminal` | string | the terminal acted on |
| `mode` | string | `hooks` or `sentinel`; program terminals also report `sentinel`, without shell completion support |
| `agent` | object | v1.12.0+ on recognised programs. `tool` is `claude`, `codex` or `agy`, `hooks` is `active` or `none`, optional `state` is `idle`, `working` or `blocked` |
| `exit_code` | int | shell command's exit code on `done` (`run` / completion wait), not pairmux's process exit code |
| `duration_ms` | int | command or turn duration when the start is known |
| `until` | string | v1.14.0+: `"matched"` or `"unmatched"` on `turn-end` when `--until` was given |
| `output` | string | command-specific text, including a turn's final message, a report or a prompt |
| `truncated` | object | present when `output` was elided: `{omitted_lines, omitted_bytes?, get_full}` |
| `terminals` | array | the `ls` listing (one object per terminal) |
| `results` | array | `wait --all` and multi-target `ask` or `tell` replies in name order. Each entry has `terminal`, `status` and its own reply fields |
| `notes` | array of string | unseen messages from a human/agent via `note` or `report`. Read and follow within task authorization |
| `next` | array of string | optional ordered hints: prose/safety, placeholders, and applicable commands |
| `approval` | object | v1.8.0+, on `pending-approval`: the held `command`, `rule`, `reason`, `source` (file:line), `id`, `requester`. For sends, `input` previews the text or bytes, ordered keys and whether it submits. `keys`, `enter` and `submits` omit empty or false values. |
| `notified` | array | v1.8.0+, on a `wait --notify` reply: per target `{target, status, detail?}`; `status` is `sent`, `failed`, `skipped` (same terminal pushed <60s ago) or `cancelled` (the wait ended first) |
| `error` | object | present when `ok:false`: `{code, message, hint}` |

**Statuses depend on the command, not just the terminal:**

| command / context | statuses |
|-------------------|----------|
| `new` shell | `created` |
| `new` program (`--cmd` or `--`) | `running` or `dead`. Inspect with `peek --screen` |
| `run` | `done`, `running`, `awaiting-input`, v1.8.0+ `pending-approval` (held; nothing was typed) |
| `peek` | derived terminal status: `idle`, `running`, `awaiting-input`, `dead` (not generic `ok`) |
| `ls` | top-level `ok`; each terminal row has its derived state |
| `wait` | requested-condition outcomes: `idle`, `awaiting-input`, `done`, `running`, `pattern-found`, `note`, `human-done`, `dead`, `timeout`; v1.8.0+ `stable`, and on a held command's decision `denied`, `withdrawn`, or `approved` (an approved `send`; an approved `run` is followed to `done`) |
| `wait --all` / multi-target `ask` | `gathered` when all turns or commands settled. Check `stable` fallbacks. A held turn reports `pending-approval`. Outstanding rows stay `waiting` |
| `tell` (v1.12.0+) | `delivered`, `sent`, `pasted` or `pending-approval` |
| `ask` / `wait --turn` (v1.12.0+) | `turn-end`, `turn-failed`, `blocked`, `timeout`, `dead` or `stable` without hooks. `ask` can also stop at `pasted` or `pending-approval` |
| `send` / `note` / `report` / `kill` | `sent` / `noted` / `reported` / `killed`; `send --text` and `send --hex` can also return `pending-approval` |
| `log` / `version --json` | `ok` |
| `doctor` | `ok` or `issues`, both with `ok:true`; read the failed checks and fixes |
| `skill install` | `installed` or `dry-run` |
| `prune` | `pruned`, `ok` (dry-run/nothing to prune), or `issues` (partial failure) |
| `update` (v0.6.0+) | `updated` or `refreshed` |
| human-only (v1.8.0+): `setup`, `export`, `approve`/`deny`, `policy check` | `dry-run`/`planned`/`applied`/`partial`/`unchanged`/`cancelled`; `exported`; `approved`/`denied`/`withdrawn`; `ask`/`deny`/`allow`/`no-match`/`no-policy` |

`awaiting-input` can be inferred, especially in raw-mode TUIs: it is not proof of completion or safe
input. `human-done` means a note arrived, not that the command finished. A newly held request
returns `pending-approval` with exit 0 on its own. Check `status` and each row's `error`.

**Error codes** appear in `error` with `ok:false`. A multi-terminal `ask` can retain its wait outcome as the outer `status`.

| code | when |
|------|------|
| `E_NO_TERMINAL` | the named terminal does not exist (message lists the ones that do) |
| `E_EXISTS` | `new` asked for a name already in use |
| `E_BUSY` | another writer, a running command, a pending approval, or (v1.12.0+) `tell`/`ask` found a worker mid-turn or at a prompt |
| `E_DEAD` | the terminal's pane is gone |
| `E_BAD_ARGS` | usage/flag error (invalid name/key, bad regex, wrong terminal kind, invalid `PAIRMUX_BACKEND`) |
| `E_TMUX` | the terminal backend failed — tmux or the built-in server (historical name); see troubleshooting |
| `E_UPDATE` | unsupported/unverified installation, uv failure, or post-update verification failure |
| `E_SCOPE` | from inside a pane, a layer above or beside your scope was addressed; see [hierarchy.md](hierarchy.md) |
| `E_POLICY` | v1.8.0+: a `deny` rule refused the command, an `ask`/`deny` rule matched `new --cmd` (it cannot be held), or the policy file is unreadable/malformed (then every gated command fails until a human fixes it). Report it; do not work around it |
| `E_HUMAN_ONLY` | v1.8.0+: a human-only command (`approve`, `notify add`) ran from an agent context. Do not retry it another way |
| `E_SETUP` | v1.8.0+: a `setup` step failed (after the other steps ran) |
| `E_INTERNAL` | an unexpected internal error |

---

## Agent commands

### new — create a terminal
```text
pairmux new [--name N] [--cwd D] [--size COLSxROWS] [--bare] [--no-agent-hooks | --agent-hooks]
            [--cmd "..." | -- <program> [args...]]
```
- `--name N` — name matching `^[a-z0-9][a-z0-9_-]{0,31}$`; auto-generated if omitted.
- `--cwd D` — working directory (defaults to the current directory).
- `--size COLSxROWS` — the terminal's own size (default 220x50): the program starts at it and the
  terminal returns to it whenever nobody attached is sizing it (a human who attaches gets their own
  terminal's size). Use a tall one such as `160x200` for another coding agent's UI so `peek --screen`
  shows a whole turn. v1.9.0+ on the built-in backend, v1.11.0+ on tmux (older: `E_BAD_ARGS`, drop it).
- `--cmd "..."` or an argv after `--` — start a program terminal. Check `peek NAME --screen` for
  startup dialogs. Use `ask` or `tell` for a coding agent and `send` for other programs.
  `run` and `wait --done` reject program terminals with `E_BAD_ARGS`, even though they report
  `mode:"sentinel"`.
- v1.12.0+ recognises `claude`, `codex` and `agy` by program name, also as `alc [options] TOOL`.
  On Unix, `--cmd` must be one command of literal words. It can start with assignments, `exec`
  or `env -u NAME KEY=value`. Expansions, pipes, redirects and chained commands run unchanged
  without an `agent` field. On Windows only Codex gets hooks, started as `-- codex`.
- Claude Code hooks need 2.1.76 or newer. The added `--plugin-dir` points to `claude-plugin/`
  in the terminal's state directory. Existing `--plugin-dir` and `--settings` flags stay in
  place. Claude Code continues to read the original settings file if the host updates it.
  If the version is unknown, including behind `alc`, pairmux still passes the plugin directory.
- A direct Codex 0.177.3+ launch on Unix reports turn starts, permission prompts, resumption,
  stops and interrupts. For that run, pairmux marks only its own five hooks as reviewed and
  writes nothing to `config.toml`. It still chains the user's configured `notify` program.
  Older or unknown versions, Windows, `alc`, caller-supplied `-c hooks.*` settings and
  `PAIRMUX_CODEX_HOOKS=notify` get turn ends only. Both modes show `agent.hooks` as `active`.
- Inspect `agent.hooks` on `new`, `ls` or `peek`. `active` means pairmux added hooks for that run only.
  The user's config stays untouched. `none` means the CLI was recognised but hooks were
  disabled or could not be installed. Read `next` for the reason. `--no-agent-hooks` (program
  terminals only) and `PAIRMUX_AGENT_HOOKS=0` disable them.
- `--bare` disables hooks by default. With `--bare --agent-hooks`, pairmux only adds flags.
  It leaves all host arguments, the files they name and the program's environment untouched.
  If the host already passes `--settings` to agy, the bare launch gets no hooks.
  `--no-log` keeps turn events but omits prompt and answer text. Use `peek NAME --screen` to read them.
- Without a program, `new` creates a shell and returns `created`. Sequential `run` calls share its state.
```json
{"schema":"pairmux.v1","ok":true,"status":"created","terminal":"build","mode":"hooks","next":["pairmux run build \"echo hello\""]}
```

### run — send a command and block until it completes or times out
```text
pairmux run <name> "<cmd>" [--timeout 60s] [--head 50] [--tail 200]
```
- **The command is one quoted argument** (same contract as the MCP tool). Multiple command tokens
  return `E_BAD_ARGS` with a hint showing the correctly quoted form — quoting your shell already
  consumed is never silently re-split.
- `--timeout` — Go duration (`90s`, `5m`); CLI default `60s` (not a startup recommendation).
  **On timeout the reply is `status:"running"`, not an error** — it carries the tail and a `next`
  for further observation. Submit the command, estimate time to its first meaningful signal rather
  than total runtime, and generally use an initial bounded observation of 30s, shorter for fast tasks
  (for example `pairmux run build "make -j4" --timeout 30s`). This bounded `run` counts as observation:
  inspect its returned output/status before adding a wait. If it already supplies enough evidence of
  completion or healthy startup, do not add a redundant wait.
- `--head N` / `--tail N` — leading/trailing lines to keep (defaults 50 / 200); the middle is elided
  with a `truncated` pointer.
- Refuses a command containing a newline (use `send` for interactive input). Takes the writer lock.
  Shell terminals only: `--cmd` programs reject `run`. Can return `awaiting-input` before timeout;
  answer safe prompts once or hand off secrets. `running` alone does not prove healthy startup:
  check returned output/status or a safe `peek` for expected progress/readiness, early errors or a
  prompt before unrelated work or a long wait. Unknown/silent is not healthy; investigate missing
  evidence rather than assuming success or automatically increasing the wait.
- v1.8.0+: if the human configured an approval policy, a matching `ask` rule returns
  `status:"pending-approval"` with an `approval` object, and **nothing was typed**. Do not retry,
  rephrase, split, or run it another way; block with the `wait <name> --human --notify --timeout 600s`
  in `next` (see [collaboration.md](collaboration.md#approval-holds)). `--timeout` does not apply to a
  held command. A `deny` rule fails with `E_POLICY`.
- If further observation is needed, prefer `wait <name> --done --idle 800 --timeout 30s` (shorter for
  fast signals) to race completion against verified idle/prompt detection. Event-aware bounded
  `run`/`wait` can return early; a brief sleep is only a fallback when no suitable blocking observation
  is available, followed by a safe check, never repeated blind polling. Credential handoffs are
  excluded from the 30s startup rule: use `--human --notify` with at least 300s and never read secret spans.

Done, and with a non-zero exit the `output` field may be absent (nothing was printed):
```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":1,"duration_ms":101}
```
Timed out (still running — an outcome, not an error):
```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"build","mode":"hooks","cmd_id":1,"output":"\nstarting","next":["pairmux peek build","pairmux log build --cmd 1"]}
```
v1.18.0+: every `run` reply for a command that was typed (`done`, `running`, `awaiting-input`) has
`cmd_id`, the command's number on that terminal. A held command (`pending-approval`) has none, since
nothing was typed; `approve` reports the number it was started as. Ids are per terminal and start again at 1 when a terminal is killed and created again under the same name, so an id is only meaningful for the terminal instance that gave it.

**After a timeout: whose output is it?** The terminal stays busy until the timed-out command's own
completion mark arrives. A second `run` then fails with `E_BUSY` and names that command:
```json
{"schema":"pairmux.v1","ok":false,"status":"error","cmd_id":1,"next":["pairmux wait build --done --cmd 1","pairmux peek build"],"error":{"code":"E_BUSY","message":"a command is still running (cmd 1)","hint":"pairmux wait build --done --cmd 1"}}
```
- Nothing is matched by output text. If the next command prints the same words as the first, the ids
  still tell them apart: keep the `cmd_id` from the `run` reply.
- `wait <name> --done --cmd <id>` returns that command's `exit_code` and output, even if it finished
  long ago and other commands have run since. Use `log <name> --cmd <id>` for its whole output.
- `wait --pattern`, `--idle` and `--stable` without `--done --cmd <id>` are not tied to a command. Do
  not use them to decide whose output you are reading.
- `send` types into whatever is running and is not tracked as a command: it has no `cmd_id`.
Truncated (a 300-line command, default head/tail):
```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"duration_ms":101,"output":"1\n2\n…\n50\n…\n101\n…\n300","truncated":{"omitted_lines":50,"get_full":"pairmux log build --cmd 3"}}
```

### ask — send a task and get the worker's answer

```text
pairmux ask <name>[,<name>...] (<text...> | --file F) [--steer] [--no-brief] [--until RE] [--timeout 300s]
```

v1.12.0+. `pairmux ask api "Review the new route and name any missing tests"` does `tell`, then
`wait --turn`. Read `output` on `turn-end` and verify the evidence. The agent may still have a
question. On `timeout`, inspect `peek api --screen` and resume with `wait api --turn`. Repeating
`ask` sends the task twice. With no hooks, `ask` returns the settled screen on `stable`.
v1.14.0+: `--until RE` validates `RE` before sending anything and skips interim turn ends whose
full message does not match (applied per worker in a gather).

With gather support (`pairmux wait --help` lists `--all`), `pairmux ask api,web "Which cases are missing?"`
sends to both and waits for all submitted turns under one deadline. Read each `results` entry.
A failed delivery, `pasted` or `pending-approval` stays in its own row without a turn wait.
An existing hold blocks even `--steer`. Follow that row’s `--human` hint.

### tell — send now and collect the answer later

```text
pairmux tell <name>[,<name>...] (<text...> | --file F) [--steer] [--no-brief]
```

v1.12.0+. Use `tell` for each task, then `wait a,b --turn` for the first answer. Both `tell` and `ask`
accept text or a file (`--file -` reads stdin), up to 1 MiB. The first message names the terminal
and asks for a final answer starting with `DONE`, `BLOCKED` or `QUESTION`. `--no-brief` skips that introduction.

- With bracketed paste, pairmux waits for the message or a new `[Pasted …]` marker to appear
  before Enter. `pasted` means it withheld Enter. Check `peek NAME --screen` before doing anything
  else. Without bracketed paste it types the text without that screen check. v1.21.0+: when the box folds
  the message up behind a marker, pairmux types one sentence beside it, saying it is the message.
- Both commands record the paste before pressing Enter. A recording failure at this step
  returns `E_INTERNAL` and withholds Enter. Inspect `peek NAME --screen` first. Do not paste again.
- `delivered` means a turn was confirmed. `sent` means Enter was pressed without confirmation,
  as expected for Codex with `notify` alone. Check the screen if in doubt.
- `E_BUSY` can mean a turn is in progress or an agent prompt needs a decision. Inspect the
  prompt first. `--steer` deliberately sends into the current turn or dialog and may get no
  separate answer. The `send` approval policy still applies. On `pending-approval` follow `next`.

Give `tell` and `ask` a single comma list from one layer, as in `pairmux tell a,b --file brief.md`.
Trailing words are the message. Mixing message text and `--file` returns `E_BAD_ARGS`
before sending anything. Each terminal gets the same policy, pending-approval and busy
checks as a single target, even when other deliveries fail. `--steer` and `--no-brief` apply to all names.

Read `results` even on exit 1. Only the outer envelope carries `schema` and `ok`.
Check each row's `error` and `next`, including journal warnings. A `pasted` row or a new
`pending-approval` request keeps exit 0 on its own. If a request was already pending, the
row reports `pending-approval` with the original `approval` and `E_BUSY`. Other deliveries
proceed. Follow the row's `next` and never repeat a whole
delivery. `tell` suggests a turn wait for only `delivered` and `sent` rows. Over MCP use
`pairmux_ask` with `"terminal":"a,b"`, optional `no_brief:true`, `until` (v1.14.0+, while waiting),
and `wait:false` for `tell`.

### wait — block until a condition
```text
pairmux wait <name>[,<name>...] [--all] [--turn [--until RE]] [--idle MS] [--stable MS [--ignore-rows ROWS] [--ignore RE]] [--pattern RE] [--done [--cmd ID [--after N]]] [--note] [--human] [--notify] [--timeout 300s]
```
Give names or paths from one layer, separated by spaces or commas. Each distinct name
counts once. By default the first outcome wins and `terminal` says which worker answered.

- `--all` — gather at least two distinct names with `--turn` or `--done` alone. Only
  `--timeout` may also be set. Hand off one terminal at a time with `--human --notify`.
  `pairmux wait a,b --turn --all` returns `gathered` with an ordered `results` array. For
  `--done --all` check each `exit_code`, including nonzero completions. On `blocked`,
  `turn-failed` or `dead` the wait stops immediately and names the terminal. A turn gather
  also stops on `pending-approval`. Follow that row's `--human` wait separately. A `done`
  row can warn in `next` if recording the completion failed. Keep the other answers. Here and on `timeout`, follow `next` for just the `waiting` rows. It
  drops `--all` for one name. After a decision, resume the blocked worker separately.
  MCP accepts `pairmux_wait` with `{"terminal":"a,b","turn":true,"all":true}` (and optional `until` with `turn:true`, v1.14.0+).
- `--turn` — v1.12.0+. Wait for an agent's answer or a prompt. The latest turn end since the last
  input returns even if it happened before the wait; while the agent has gone on into another turn
  by itself, the wait is for that one. `turn-end` carries the final message in
  `output` when available and `duration_ms` when the start is known. For answers over 24 KiB,
  `truncated.get_full` names the file to read. `turn-failed` reports an error or an interrupt.
  Codex with native hooks reports an interrupt on Esc or refusal of a permission request.
  On `blocked` inspect the prompt with `peek NAME --screen`. On `timeout` check for an
  unreported dialog, especially with `notify` alone. The answer repeats
  until you act on the terminal again. Drop that name from a multi-worker wait as `next` suggests.
  Without hooks the fallback is `stable` after 2 s. Follow with `peek NAME --diff`.
- `--until RE` — v1.14.0+ (requires `--turn`, also with `--all`). Match RE2 regex `RE` against
  each normal turn end's full final message. Matching returns `until:"matched"`; non-matching is
  passed over while waiting for a later turn. Non-normal outcomes (`turn-failed`, `blocked`,
  `pending-approval`, `dead`, `stable`) return immediately with no `until`. If the screen holds
  still for the turn-quiet window (30s default, `PAIRMUX_TURN_QUIET`) after a non-matching end
  and no process the agent started since your message is still running, returns it with
  `until:"unmatched"` (a detached job is not seen; if the process table cannot be read, the still
  screen alone decides and `next` says so). On `timeout`, `next` counts passed-over ends and
  names any live child process or newer turn. Not applied on hookless terminals.
- `--idle MS` — after `MS` ms of output silence, refresh terminal state and resolve only when it is
  `idle`, `awaiting-input`, or `dead` (default condition, 800ms). A quiet running command keeps waiting.
- `--stable MS` — v1.8.0+: resolve with `status:"stable"` once the **rendered screen text** has been
  identical for `MS` ms (sampled every `MS/5`, 200–500ms; the call takes at least `MS`). For full-screen
  programs (another agent's UI, a TUI) that repaint while nothing changes, where `--idle` may never fire.
  Any character change counts — a spinner or timer keeps it waiting, which is how an agent UI says it
  is still working; cursor and colour never count. Exclude rows that change while idle (a clock, a
  token counter): `--ignore-rows ROWS` (1-based, negative from the bottom: `-1`, `1..2,-3..-1`) or
  `--ignore RE` (deleted from every row before comparing, e.g. `--ignore '[0-9]+'`). A mask that hides
  a row that matters can fire early. Replaces the default idle condition, like `--pattern`; no
  `output` — follow with `peek <name> --diff`. Not sampled while a command is pending approval.
- `--pattern RE` — resolve when **new** output (produced after the wait starts) matches the RE2 regex.
  It does **not** scan output already printed before the wait, except with `--done --cmd ID` — see
  troubleshooting.
- `--done` — resolve with `status:"done"` and the `exit_code` when the running command finishes.
  v1.8.0+: a command that `run` left `running`/`awaiting-input` and that finished before the wait,
  with no `run` or `wait` having reported it, resolves the wait **at once** (no `duration_ms`). Once a
  `run` or `wait` has reported a completion, it is never reported again: at idle, `--done` waits for
  the **next** command (also when the last command was followed by a held `run`). Before v1.8.0 an
  idle terminal always waited for the next command, so a fast finish after `run` returned could be
  missed; `--done --idle 800` covers both. Shell terminals only (`E_BAD_ARGS` on a `--cmd`
  terminal, which emits no completion marks). This is how you subscribe to a terminal another agent
  is driving — you do not have to be the one who started the command. The reply carries `cmd_id`
  when the wait reported a command that had already started.
- `--cmd ID` (v1.18.0+, with `--done`) — wait for command `ID`, the `cmd_id` of a `run` reply. If `ID`
  is the pending command this is the same as `--done`. If `ID` already ended, the reply comes at once
  with its recorded `exit_code`, `duration_ms` and output (the last 20 lines, `truncated.get_full`
  points at `log --cmd ID`), and it does not consume or disturb a different pending command.
  Asking again returns the same result. An id the terminal never had is `E_BAD_ARGS`. `--cmd` without
  `--done`, with several names, or with a condition other than the two below is a usage error.
- `--done --cmd ID` with `--pattern RE` and/or `--stable MS` (v1.20.0+) — one wait for a job that runs
  for hours: `done` when it ends, `pattern-found` when it printed a matching line, `stable` when the
  screen holds still. The pattern is searched in everything command `ID` has printed, before the wait
  too, but not in the command line. `pattern-found`, `stable` and `timeout` replies carry `after`;
  `--after N` goes on from there, so each matching line is reported once and none is missed between two
  waits. Follow `next`, which has it. Before v1.20.0 `--cmd` takes `--timeout` only. Over MCP: `command_id` and `after` on `pairmux_wait`.
- `--note --until RE` — v1.21.0+: pass over notes whose text does not match; they stay unread.
- `--note` — resolve on the next note (or an unseen note already waiting); unrelated completion or
  idle does not satisfy it. Use it for a worker's unsolicited `pairmux report` or a human's note.
  See [the recipe](collaboration.md#reporting-from-inside-a-pane).
- `--human` — composite handoff: note → `human-done`; answered prompt and resumed execution →
  `running`; shell command completion → `done` plus `exit_code`; v1.8.0+ a held command's decision →
  `done` (approved `run`, followed to completion), `denied`, or `withdrawn`. A rejected answer that
  re-prompts stays blocked. An unseen pending completion can return even if it happened before this
  wait. From v1.8.0 the wait that reports it records it, so it is reported once; before v1.8.0
  read-only waits did not consume it, and another human wait could return it again until the next
  `run` settles the pending completion. `send` acknowledges notes but does not settle that
  completion. After `running`, shell `wait <name> --done --idle 800` is an option only
  when the whole command span is known safe: it may replay earlier human input. Otherwise use `ls`
  or a non-sensitive note. Programs use `wait <name> --idle 800`, assessing returned output.
  `human-done` is only a note: do not blindly start pure `--done` if the shell may already be idle.
- `--notify` — best-effort desktop notification to summon a human; v1.8.0+ also pushes to every
  off-desk target the human configured (ntfy, Slack, …). The reply's `notified` says per target `sent`,
  `failed`, `skipped` or `cancelled`. If `desktop` failed and nothing else was `sent`, tell the human
  in your reply that they may not have been reached. A failed push never fails the wait. Agents never
  configure targets (`notify add` is human-only, `E_HUMAN_ONLY`).
- `--timeout` — overall deadline (default `300s`).

With no condition flag, idle is armed by default. `--pattern` alone waits for a future pattern.
A prompt does **not** end a `--pattern`- or `--done`-only wait, and never ends a `--human` wait —
`awaiting-input` is the reason you handed off, not an outcome. Combine `--pattern`, `--done`,
`--turn`, `--note`, `--human` and an explicit `--idle` only without `--all`. The first condition satisfied wins. A
pane that dies while any wait is in flight ends it as `dead`. **A `timeout` is not a failure**: the
`next` retries outstanding waits with double the deadline, and never under
`300s` for a handoff; a handoff's retry also adds `--notify` if the first wait lacked it (the human has
not come). For ordinary startup, that longer hint is not automatic escalation: inspect
returned output/status or a safe `peek`, and choose the next bounded observation based on the expected
first meaningful signal. Verify healthy startup before unrelated work or a long wait; silence and
`running` alone are insufficient. Long subscriptions (for example 600s) remain appropriate after
verified startup or for intentional passive listening, not as a substitute for a startup check.

A pane dying **during** a wait returns `dead`; an already-dead target fails with `E_DEAD` when arming.

**Handoff privacy is outcome-specific.** `--human` suppresses the terminal span for resumed/completed
handoffs. `human-done` can contain note text in `output`; `notes` can carry messages, and `dead` or
other explicitly raced conditions can return terminal output. This is not redaction and not a promise
of journal secrecy: echoed secrets can persist. Never put credentials in notes; do not automatically
`peek`/`log` the sensitive span just because a `next` hint suggests it. See
[collaboration.md](collaboration.md#privacy-boundary-not-redaction).

For human handoffs, keep the default 300s or a single valid duration of at least 300s; they are excluded
from the 30s startup rule. If the shell/tool client interrupts, immediately repeat the same handoff wait.
On timeout, repeat the same conditions with the longer deadline in `next` (it adds `--notify` if that
was missing), not an action that types the secret or reads its span.

`wait` takes no writer lock. Concurrent observers can wait on the same terminal. Reading a turn
leaves it available to later waits.
```json
{"schema":"pairmux.v1","ok":true,"status":"idle","terminal":"build","mode":"hooks","next":["pairmux peek build","pairmux run build \"...\""]}
```
```json
{"schema":"pairmux.v1","ok":true,"status":"human-done","terminal":"dev","mode":"hooks","output":"the token is fixed, go ahead","next":["pairmux peek dev"]}
```
The handoff ended without a note — the human answered in the pane and the migration is running again:
```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"dbmigrate","mode":"hooks","next":["pairmux wait dbmigrate --done","pairmux peek dbmigrate"]}
```
Subscribed with `--done` to a command another agent started:
```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"output":"…\nBUILD SUCCESSFUL","next":["pairmux peek build"]}
```
```json
{"schema":"pairmux.v1","ok":true,"status":"timeout","terminal":"api","mode":"hooks","next":["pairmux peek api","pairmux wait api --pattern ready --timeout 16s"]}
```
A handoff nobody has answered yet — wait again, longer; do not act instead:
```json
{"schema":"pairmux.v1","ok":true,"status":"timeout","terminal":"dbmigrate","mode":"hooks","next":["the human has not answered yet — do NOT type the secret","pairmux wait dbmigrate --human --notify --timeout 10m","pairmux peek dbmigrate"]}
```

### peek — recent output + status, no blocking, no lock
```text
pairmux peek <name> [--screen | --diff [--as ID] | --tail N]
```
- default: reads at most the final 64 KiB of raw journal, then returns the shaped tail (`--tail N`
  sets the line count, default 60). If an earlier byte prefix was skipped, `omitted_bytes` reports
  its size and `get_full` is the executable `pairmux log NAME --range 1:end` recovery command.
- `--screen`: a live render of the current viewport (tmux `capture-pane -p`, or the built-in virtual
  screen with the same semantics) — useful for full-screen TUIs. Trailing blank rows are dropped, and
  (v1.11.0+) each run of 6 or more blank rows becomes one `… N blank rows …` line. For a program on the
  alternate screen (no scrollback) `next` adds how to see older output: `send <name> --key WheelUp`
  (or `--key PPage`), then `peek --screen` again.
- `--diff` (v1.8.0+): capture the screen like `--screen` but return only the rows that changed since
  **your** previous `--diff` of this terminal, as `N|text` lines under a one-line summary (a scroll is
  reported as one). The first look, a resized/cleared or mostly new screen, or a look over 30 minutes
  old returns the full screen and says why. Use it after `wait --stable` instead of re-reading the
  whole screen. Callers are told apart by `--as ID`, else `PAIRMUX_PEEK_AS`, else the pairmux terminal
  you run in, else `default`: two agents sharing a terminal from outside pairmux terminals need distinct `--as`.

Safe to call any number of times from any number of agents. Surfaces `notes`.
```json
{"schema":"pairmux.v1","ok":true,"status":"idle","terminal":"build","mode":"hooks","output":"…\n300\n\nuser@host % ","truncated":{"omitted_lines":253,"omitted_bytes":65536,"get_full":"pairmux log build --range 1:end"},"next":["pairmux run build \"echo hello\""]}
```

### send — deliver raw input to a running program
```text
pairmux send <name> [--text S] [--key K ...] [--enter]
pairmux send <name> --hex HEX...
```
Applied in order: text, then keys, then a trailing Enter. Does **not** take the write lock, so it can
answer a program a prior `run` is still blocked on. It does take a short `send` lock, so two agents
delivering input to one pane cannot interleave their keystrokes into a line that is neither's; a
holder that has not finished within 2s yields `E_BUSY`. No lock reaches a **human** at the keyboard,
so when one is attached and looking at that window the reply's `next` says you are sharing its
input line.
- `--text S` — literal text (`send-keys -l` on tmux; no shell expansion, no key interpretation).
- `--key K` — a named key, repeatable. Valid: `Enter Escape Tab Space Up Down Left Right Home End
  PPage NPage BSpace DC`, `F1`–`F12`, `C-a`..`C-z`, `M-a`..`M-z`, (v1.16.0+) `BTab` (Shift+Tab)
  `C-\ C-] C-^ C-_ C-Space`, and (v1.11.0+) `WheelUp WheelDown` — one mouse-wheel notch at the screen's centre in the program's own mouse encoding; `E_BAD_ARGS`
  with nothing sent if the program has not enabled mouse reporting (use `PPage`/`NPage`). A plain
  letter like `--key q` is **rejected** — use `--text q` to type the character.
- `--enter` — append a final Enter.
- `--hex` sends exact bytes from one or more even-length hex strings. Use it alone.
- The [approval policy](collaboration.md#approval-holds) checks `--text` and printable lines
  decoded from one `--hex` call, including unfinished input. CR and LF submit a line.
  pairmux checks text with controls dropped, with complete CSI, OSC and SS3 sequences removed
  (ESC or C1 forms), and with basic edits applied after sequence removal. Ctrl-U and Ctrl-C
  split lines, Backspace and DEL erase a character, and Ctrl-W erases the previous word.
  A `deny` in any view refuses the whole call. Otherwise an `ask` holds it (`pending-approval`).
  Approval sends the original bytes. This guardrail helps cooperating agents avoid mistakes.
  It is not a sandbox or a line editor. Edits using arrows, Ctrl-A, Ctrl-K or Alt-Backspace
  are out of scope. Never split a command across calls to bypass a hold.
- Named keys are outside regexp matching. A pending approval blocks `--enter` and `--key`
  lists containing `Enter`, `KPEnter`, `C-m` or `C-j` with `E_BUSY`. Other keys such as `C-c`
  remain available.
```json
{"schema":"pairmux.v1","ok":true,"status":"sent","terminal":"deploy","mode":"hooks","next":["a command is running; sent input goes to it","pairmux peek deploy"]}
```

### log — full or filtered history from the journal
```text
pairmux log <name> [--cmd N | --grep RE | --range A:B|A:end]
```
The four modes are mutually exclusive. Resolves truncation and scrolled-off output without re-running.
- default: reads at most the final 4 MiB of raw journal, then returns its last 500 shaped lines.
  A skipped prefix is reported with `omitted_bytes` and an executable `get_full` command.
- `--cmd N` — the complete output of recorded command number `N`. v1.18.0+: the reply has `cmd_id`
  and, once the command's end is recorded (when `run`, `wait --done` or the next `run` reports it),
  its `exit_code`. A mark in the journal that no caller has been told about gives none. `status` stays `ok`.
- `--grep RE` — every RE2-matching line in the complete journal, prefixed with its line number.
- `--range A:B` / `--range A:end` — a complete 1-based inclusive shaped-line range; `end` selects
  through the final line.

Explicit selectors can return large results. Prefer a narrow regex or bounded line range when the
journal is large.
```json
{"schema":"pairmux.v1","ok":true,"status":"ok","terminal":"build","mode":"hooks","output":"6:hello world"}
```

### ls — list terminals + status
```text
pairmux ls [--tree] [--plain]          # list is an alias
```
```json
{"schema":"pairmux.v1","ok":true,"status":"ok","terminals":[{"name":"build","status":"idle","mode":"hooks","last_activity":"2026-07-18T15:13:38Z"}]}
```
Text form is a table; a lock holder pid, pending command, and `[notes:N]` / `[layer:SOCKET]` badges
show inline. `[layer:…]` means that terminal is itself driving a nested pairmux layer — an agent
running agents. `ls --tree` (`-r`) lists those layers too, each row with a `path` such as
`worker/tests`.

v1.12.0+ adds badges such as `[claude idle]`, `[codex working]` and `[agy blocked]`. The optional
`agent.state` is separate from terminal `status` and absent on dead terminals and without hooks.
It appears when the CLI reports a turn. For Codex with `notify` alone, even the first submitted
`tell` is enough to show `working`.

For a person, a bare `ls`/`list` at an interactive terminal opens `pairmux tui` instead. It prints
whenever any flag or `--json` is given, output is captured or piped, or the caller runs inside a pane
or an agent CLI's tool shell (`PAIRMUX_SCOPE`/`PAIRMUX_NAME`, `CLAUDECODE`, `CODEX_SANDBOX`, …). If
your shell has a pty and a bare `ls` ever shows a full-screen UI, use `ls --plain` or `--json` (or
set `PAIRMUX_NO_TUI=1`).

### events — follow the fleet
```text
pairmux events [--tree] [--wait] [--status S,S] [--max N] [--timeout D] [--interval 1s] [--no-snapshot] [--exit-with-parent]
```
Without `--wait` it is an endless JSON-lines stream (`pairmux.events.v1`: `snapshot`, `added`,
`changed`, `removed`, `end`) for front ends — never run that from an agent tool call. With `--wait`
it blocks until a terminal appears, disappears or changes state (status, command, lock, unread
notes, child layer or agent state) and returns one envelope: `status` `changed`, `timeout` (default 10m) or
`interrupted` (stopped by a signal first; rerun it, do not lengthen the timeout), the
changes in `events` (`path`, `terminal` row, `changes`, previous status in `from`), and `next`.
`--status awaiting-input,dead` keeps only terminals that appear in, or whose status changes into,
those states (removals always pass; the stream's `snapshot` is not filtered). Output alone is never
a change; read it with `peek`/`log`. MCP: `pairmux_events`.

### Terminal paths

Every command taking a terminal name accepts a path from where you stand: `worker/tests` is terminal
`tests` in the layer `worker` drives (any depth). Replies keep the path in `terminal` and `next`.
`new --name worker/lint` creates in that layer. A multi-terminal `wait`, `ask` or `tell` names terminals of one layer.

### report — tell your owner (inside a pane only)
```text
pairmux report <text...> | --file F
```
`--file` (v1.21.0+) takes the report from a file, or stdin for `-`, up to 1 MiB: use it for many lines or
for text with backticks and quotes, e.g. `pairmux report --file - <<'END'`.
Leaves a note on your own terminal in the layer that owns it (`status:"reported"`); the owner sees it
in `notes`, or wakes on it with `wait <name> --note`. The only command a pane may aim above its own
layer. See [hierarchy.md](hierarchy.md).

### kill — end terminal(s); journals are kept
```text
pairmux kill <name> | --all
```
Killing a terminal also tears down any nested layer it was driving, deepest first, and says which
endpoints went with it. A sub-agent left running would keep working, unlisted at every layer anyone
is likely to look at.
```json
{"schema":"pairmux.v1","ok":true,"status":"killed","terminal":"deploy","next":["journal retained under the pairmux state root","pairmux prune deploy reclaims its disk when the history is no longer needed","pairmux ls"]}
```

### prune — reclaim retained journals
```text
pairmux prune [name] [--older-than 7d] [--dry-run]
```
- Removes **dead** terminals' state directories and `.prev` rotation archives; never a live
  terminal's journal (a named prune on a live terminal reclaims only its archive, or returns
  `E_BUSY` when there is none). Pruned history is unrecoverable — read what you need first.
- `--older-than` filters by last activity (Go durations plus `7d` day shorthand); `--dry-run`
  lists without removing; a directory whose write lock is held is kept and reported.

---

## Human and maintenance commands

- `pairmux attach [name]` — put the human in the live pane; needs interactive stdin/stdout. tmux
  backend: a tmux client focused on `name`, refused inside tmux. Built-in backend: attaches their
  terminal straight to the pane (works inside tmux, not on its own pane; no name → the only live
  terminal, several → `E_BAD_ARGS`). Detach with `Ctrl-b d` on both.
- `pairmux tui [--interval 1s]` (what a person's bare `ls` opens) — interactive manager for the
  whole layer tree: live status, a Screen/Activity preview (commands, exit codes, notes), full-screen
  output history, attach and return, create (top or under a terminal), kill, delete stale, note,
  send, and a `:` line that runs any pairmux command and shows its readable output. Human-only. On Windows it
  needs Windows Terminal or a 1809+ console with VT input (otherwise `E_BAD_ARGS`).
- `pairmux watch [--interval 2s]` — a self-refreshing dashboard until `Ctrl-C`. `!!` flags
  awaiting-input, `xx` flags dead.
- `pairmux note <name> <text...>` — record a message for the agent; surfaces in the agent's next
  `run`/`peek`/`wait` `notes`, and resolves `wait --human`.
- `pairmux doctor` — first line `backend`: which backend, why, and the built-in socket path or tmux
  version. Then state-dir writability + retained journal size, per-shell completion tier (probed on a
  throwaway endpoint of that backend), notifier, and (when set) `PAIRMUX_SECRET_PROMPT_RE` validity.
- `pairmux update` — **v0.6.0+; explicit user authorization required.** Update only the currently
  running, verified persistent uv installation from public PyPI to the latest compatible stable
  wheel, without downgrading. Resets saved pins, constraints, extra requirements, and source settings;
  reports `updated`, or `refreshed` after reinstalling the same version. Supports global `--json`,
  no command-specific arguments. Requires installed uv, does not bootstrap it, and does not touch
  tmux or other package managers. Unverified/non-uv/uvx/dev installations fail with `E_UPDATE`;
  follow the hint rather than force-overwriting. Versions through v0.5.3 first need
  `uv tool install --upgrade pairmux` (which follows normal uv configuration). On Windows it always
  refuses with `E_UPDATE`; the hint is to close pairmux and run `uv tool install --upgrade pairmux`.
- `pairmux version` — print the build version.
- **Human-only (v1.8.0+); never run on your own initiative:**
  - `pairmux setup [--agent A] [--mcp] [--yes|--dry-run]` — installs the skill (and with `--mcp`
    registers the MCP server) for every detected agent. Run it, and show its plan, only when the user
    asks to set pairmux up; from an agent it only prints the plan (`planned`) unless `--yes`, which you
    add only when the user says so.
  - `pairmux export <name> --cast|--html [-o F]` — a replay of the journal; redaction is best effort.
    A transcript leaving the machine is the human's decision.
  - `pairmux notify [add|test]` — off-desk targets for `wait --notify`. `notify add` is refused from
    agents (`E_HUMAN_ONLY`); never configure targets.
  - `pairmux approve <name>` / `deny <name> [reason]` / `policy [check "<cmd>" | init]` — decide held
    commands and write the rules. `approve` is refused from agents (`E_HUMAN_ONLY`); an agent's `deny`
    is recorded only as `withdrawn` of its own request, never as a human's refusal.
- `pairmux skill install [--target T|all] [--dry-run]` (`-t` aliases `--target`) — offline installation
  of the six canonical files embedded at build time (SKILL.md + five references). Reports embedded CLI version and bundle
  SHA-256; it is not a remote-latest fetch. Always replaces managed same-name files, including local
  edits, and preserves extra files. To get latest content, obtain a fresh executable first, then
  install again and restart/reload the agent. `all` skips missing configuration roots; `cursor` is
  relative to the current working directory. `codex`/`agents` write `.agents/skills/`, not the legacy
  `.codex/skills/` tree. Rebuilding from refreshed source produces a dev build; `update` refuses dev
  builds under existing policy. See the canonical repo's `install-map.md` for all target paths.

## Completion-detection modes

| mode | how completion is detected |
|------|----------------------------|
| `hooks` | OSC 133 integration from pairmux's bash/zsh shims, the PowerShell prompt wrapper, or native Fish 4+ marks |
| `sentinel` | injected marker carrying `$?` (POSIX-like shells), `$status` (Fish fallback), or `ERRORLEVEL` (`cmd.exe`) |

`hooks` is chosen automatically for supported interactive shells. Fish versions/configurations that
emit no native marks degrade to a Fish-safe sentinel; unknown shells use a shell-compatible sentinel.
These are **shell completion modes**, not terminal kinds. A `--cmd` program also reports `sentinel`
but gets no injected per-command marker and supports neither `run` nor `wait --done`; observe it with
`ask`/`wait --turn` for agents, `peek`, `--idle`, future `--pattern`, or `--note`. `doctor` reports finer probe tiers `hooks`,
`hooks-no-C` (notably bash 3.2 and PowerShell), `hooks-degraded->sentinel`, and `sentinel` as diagnostics,
not additional envelope `mode` values.
