# Troubleshooting

Recovery recipes for the states you'll actually hit. Every error envelope carries a `hint`/`next` that
usually tells you the fix — read it first.

## E_BUSY — the terminal is taken

**`tell` or `ask` found a busy agent** (v1.12.0+). Check `pairmux peek worker --screen`.
For a turn in progress, use `pairmux wait worker --turn`. For a permission prompt, resolve it
first. Use `--steer` only for deliberate input into the current turn. Claude Code can interpret
text at a permission prompt as a refusal with feedback. Other causes of `E_BUSY` follow.

**A command is still running** — you tried a second `run` (or `run` while a prior command is going):
```json
{"schema":"pairmux.v1","ok":false,"status":"error","cmd_id":1,"next":["pairmux wait build --done --cmd 1","pairmux peek build"],"error":{"code":"E_BUSY","message":"a command is still running (cmd 1)","hint":"pairmux wait build --done --cmd 1"}}
```
Fix: `wait <name> --done --cmd <id>` with the id in the message (v1.18.0+; older versions say "a command
is still running" without the id: `peek`, then `wait --done`), or open a **separate** terminal with
`pairmux new` for parallel work. One command runs per terminal at a time.

**Another writer holds the lock** — a different agent/process is writing this terminal:
```json
{"schema":"pairmux.v1","ok":false,"status":"error","error":{"code":"E_BUSY","message":"another writer holds the lock: … held by pid 22018 …","hint":"pairmux peek build"}}
```
**An approval request is pending** (v1.8.0+) — the terminal holds a command the human's policy
stopped. Until a decision, `run`, `send --text`, `send --hex`, `tell` and `ask` there return `E_BUSY`.
So do `--enter` and key lists containing `Enter`, `KPEnter`, `C-m` or `C-j`. Other named keys
such as `C-c` still work.
```json
{"schema":"pairmux.v1","ok":false,"status":"error","next":["pairmux wait sh --human --notify --timeout 600s   # wait for the human's decision; do not retry"],"error":{"code":"E_BUSY","message":"an approval request is already pending on sh: git push --force origin main","hint":"…"}}
```
Follow `next`: block on the handoff wait. Do not retry, and do not run the held command in another
terminal or your own shell. See [collaboration.md](collaboration.md#approval-holds).

On `E_BUSY`, pairmux does not queue the task. Inspect `ls`/`peek`/`log`, then use an
appropriate blocking wait (`--done --idle 800` for the current shell command) or another terminal.
Do not build a sleep/retry polling loop. `ls` shows the holder pid inline.

## Some workers are missing from a gather

Read every `results` row, even on `ok:false`. Never resend the list. A delivery error,
`pasted` or `pending-approval` has its own recovery steps. For an interrupted `ask` or
`wait --all`, save completed answers and follow `next` for only the `waiting` workers.
Handle `blocked` separately and resume that worker after the decision. A turn gather also
stops for `pending-approval`. Follow that row's `--human` hint. If a `tell` or `ask` row has
both `pending-approval` and `E_BUSY`, the original request is still pending and the new
message was refused there. On `turn-failed` or `dead` inspect the affected terminal first.

If `tell` or `ask` cannot record the paste before submission, it withholds Enter and returns
`E_INTERNAL` for that worker. Inspect `pairmux peek NAME --screen` first. Do not paste again.
Check `next` on each row for journal warnings, including on `pasted` and `done`. If a command's
completion could not be recorded, another wait can report the same result.

If the wait fails, save the completed answers. A `waiting` row with an `error` still
needs a wait. A failure to list the layer can leave the original `sent` or `delivered`
rows in place. Follow the outer `next` without sending again.

Use one comma list for `tell` or `ask`, as in `tell a,b --file brief.md`. If
`pairmux wait --help` lacks `--all`, send one `tell` per worker and collect answers
with `wait a,b --turn`, dropping each name as it answers.

## `pasted` — Enter was withheld (v1.12.0+)

`tell` or `ask` could not see the paste appear. Run `pairmux peek worker --screen`. If the
message is waiting in the input box, use `pairmux send worker --enter` once, then
`pairmux wait worker --turn`. Otherwise check for a startup menu or dialog before retrying.

## `blocked` — the worker needs a decision (v1.12.0+)

Check `output` if present and `pairmux peek worker --screen`. Answer only an authorised prompt or use
`pairmux wait worker --human --notify`. Resume `wait worker --turn` after the decision. If a
human refused a Claude Code request in the pane, the block can outlive the prompt. Confirm
the composer is ready before sending the next task with `tell worker --steer "…"`.

Codex 0.177.3+ with native hooks reports a permission request as `blocked`. Approval lets it
resume. Refusal or pressing Esc during the turn returns `turn-failed` with `interrupted` in
`next` and leaves the agent idle. On `timeout`, check for an unreported dialog with
`pairmux peek worker --screen`. Older or unknown versions, Windows, launches through `alc`
and explicit `-c hooks.*` overrides get only turn ends through `notify`.

## Codex shows “Hooks need review” at startup

Choose **Continue without trusting**. Turn ends still arrive through `notify`. Set
`PAIRMUX_CODEX_HOOKS=notify` before the next `new` to use only those notifications.
For that run, pairmux normally marks only its own five hooks as reviewed. It writes nothing
to `config.toml`, and a future Codex version may check those reviews differently.

## `stable` from a terminal with active hooks (v1.13.1+)

The agent's CLI said a turn started but never said it ended, and the text on its screen then did
not change for 30 seconds. Codex does this when it withholds its final message or reaches its
usage limit. pairmux records `turn_quiet`, answers `status: stable` and sets `agent.state` to
`idle`. What you have is the screen, not the agent's message: with `ask` it is in `output`,
otherwise run `pairmux peek worker --screen`. Read it before deciding.

- Usually the agent has stopped. Send the next message normally with `tell` or `ask`.
- If the screen shows it still working, do not repeat `wait --turn` in a loop: it answers `stable`
  at once until you send something. Run `pairmux wait worker --stable 10000`, then `wait --turn`
  again. A real turn end that arrives late is recorded and returned as `turn-end`.
- `PAIRMUX_TURN_QUIET=2m` on the waiting command lengthens the 30 seconds for a CLI whose screen
  can sit still that long.

## `hooks: none` — no turn events (v1.12.0+)

Read `new`'s `next`. Check `--no-agent-hooks`, `PAIRMUX_AGENT_HOOKS=0`, `--bare` without
`--agent-hooks`, and conflicting settings such as a per-run Codex `notify` or agy `statusLine`.
With `--bare --agent-hooks`, pairmux only adds flags and leaves the host's arguments and
the files they name untouched. A bare agy launch with `--settings` therefore gets no hooks.
Claude Code hooks need 2.1.76 or newer. They load from a separate `--plugin-dir` in the
terminal's state directory, so keep your `--settings` flag. With no `agent` field, try a direct
`new --name worker -- claude` launch in a fresh terminal. For the current terminal, `wait --turn`
uses 2 s of screen stability. Inspect `peek worker --diff` or tune `wait worker --stable 1500`.
A quiet screen alone cannot establish success.

## `ask`, `tell` or `wait --turn` is unknown — CLI older than v1.12.0

Type the message and press Enter as **two calls**. One `send --text … --enter` arrives as a single
burst: Codex keeps it in the input box, and so does Claude Code for long or multi-line text.

```bash
pairmux send worker --text "Read ./brief.md and do what it says."   # one line; a long task goes in a file
pairmux send worker --key Enter
pairmux peek worker --screen                    # the input box is empty and the agent is working
pairmux wait worker --stable 2000 --timeout 30s
```

On `timeout` with a spinner showing, wait again. `stable` means the screen stopped changing, not
that the task is done: read the answer on screen. Or upgrade (`pairmux --version`).

## A hung / stuck command

If a command hangs (infinite loop, waiting on something that won't come), interrupt it with Ctrl-C,
then reuse the terminal. Confirm the terminal has actually gone `idle` before you run the next
command — the interrupt is asynchronous:
```bash
pairmux run stuck "echo start; sleep 30" --timeout 2s   # -> status: running
pairmux send stuck --key C-c                             # interrupt (returns immediately)
pairmux wait stuck --idle 800                            # wait for it to settle -> status: idle
pairmux run stuck "echo recovered"                       # -> status: done
```
If you skip the `wait` and run too soon, you'll get `E_BUSY` because the interrupt has not landed.
Wait again and inspect the returned state: `awaiting-input` is not `idle`, and timeout is not recovery.
Ctrl-C is asynchronous and may be handled/ignored by the program. If it cannot be interrupted, use
only an authorized program-specific exit or escalate to the human; kill/recreate is a last resort
when a fresh terminal is explicitly acceptable. Do not offer unsupported control keys: `--key`
accepts `C-a`..`C-z`, not arbitrary signal shortcuts.

For a `new --cmd` program terminal, Ctrl-C does not turn it into a shell. Continue with `send`/`peek`
and an idle/event wait, or observe `dead` if the program exits; `run` remains invalid.

## E_DEAD — the pane is gone

The terminal's pane died (someone closed it, the shell exited, the tmux or built-in server was
killed):
```json
{"schema":"pairmux.v1","ok":false,"status":"error","error":{"code":"E_DEAD","message":"terminal \"build\" is dead","hint":"pairmux new --name build"}}
```
The journal is still on disk — `pairmux log build` still works for post-mortem. To keep going, `new` a
fresh terminal (reuse the name after `kill`, or pick another).

## E_NO_TERMINAL — wrong name

```json
{"schema":"pairmux.v1","ok":false,"status":"error","next":["pairmux ls"],"error":{"code":"E_NO_TERMINAL","message":"no terminal \"biuld\"; existing: build, deploy","hint":"pairmux ls"}}
```
The message lists the names that **do** exist — you probably have a typo. `pairmux ls` to confirm.

## Startup is silent, unknown, or returned `running` / `timeout`

Submit the command first, then estimate time to the first meaningful signal, not total runtime.
Generally make the initial observation bounded to 30s, shorter for fast tasks; `run --timeout 30s`
can serve as that observation. Inspect returned output/status, or a safe `peek` if needed. If `run`
already returned enough evidence of completion or healthy startup, do not add a redundant wait.

Before unrelated work or a long wait, verify expected progress/readiness and look for early errors or
prompts. Unknown/silent is not healthy, and `running` only means the command remains active. A timeout
is not failure either: investigate the missing signal, rather than treating silence as success or
blindly following a longer `next` wait. For a shell needing more observation, use a bounded
`wait --done --idle 800 --timeout 30s` (shorter when appropriate). Programs use bounded `--idle`,
future `--pattern`, or `--note` waits, never `--done`; read readiness already printed instead.

Prefer event-aware bounded `run`/`wait`. A brief sleep is only a fallback when no suitable blocking
observation is available, followed by a safe check, not repeated blind polling. Long subscriptions
such as 600s fit verified healthy work or intentional passive listening, not an unchecked startup.
**Credential handoffs are excluded from the 30s startup rule**: keep `--human --notify` at ≥300s,
repeat after interruption/timeout, and never read secret spans to check startup.

## After a timeout: whose output is it? (v1.18.0+)

`run` timed out at 30s, the command printed "passed" at 35s, and the next command prints "passed"
too. Which output is which?

- The terminal stays busy (`E_BUSY`) until that first command's own completion mark arrives. A new
  `run` cannot start before then, so two commands never share one output stretch.
- Nothing is matched by output text. Keep the `cmd_id` from the `run` reply (it is also in the
  `E_BUSY` message).
- `pairmux wait <name> --done --cmd <id>` returns that command's `exit_code` and output, even if it
  finished long ago and other commands ran since. `pairmux log <name> --cmd <id>` returns its whole
  output with `cmd_id` and, once its end is recorded, `exit_code`. Ids are per terminal and start again at 1 when a terminal is killed and created again under the same name, so an id is only meaningful for the terminal instance that gave it.
- `wait --pattern`, `--idle` and `--stable` without `--done --cmd <id>` are not tied to a command. Do
  not use them to decide whose output you are reading.
- `send` types into whatever is running and is not tracked as a command; it has no `cmd_id`.

## `wait --pattern` returned `timeout` but the text is right there

`--pattern` matches output produced **after the wait starts** — it does not scan what was already
printed. A common trap: a dev server prints `Serving HTTP …` during the initial `run`, then you
`wait --pattern "Serving HTTP"` — which times out, because that line is already in the past.

```json
{"schema":"pairmux.v1","ok":true,"status":"timeout","terminal":"api","mode":"hooks","next":["pairmux peek api","pairmux wait api --pattern \"Serving HTTP\" --timeout 16s"]}
```

Fixes:
- If the readiness line **may already be present**, read it instead of waiting: check the `run`
  output, or `pairmux peek api` / `pairmux log api --grep "Serving HTTP"`. `new --cmd` returns a
  status, not startup output; read `peek`/`log` after creating the program.
- For a command started with `run`, v1.20.0+: `pairmux wait api --done --cmd <id> --pattern "Serving HTTP"`
  searches everything that command has printed. An older CLI answers `E_BAD_ARGS`.
- Otherwise use `--pattern` only for a line you expect to appear in the **future** (a slow boot, a later log
  event). Start the `wait` before the event, then trigger it.

## A quiet command did not satisfy `wait --idle`

This is intentional. `--idle MS` first observes `MS` ms of output silence, then refreshes terminal
liveness and status. A command that is sleeping, blocked on I/O, or otherwise still running remains
`running`; pairmux keeps waiting until the shell is actually idle or the overall timeout expires.
A prompt returns `awaiting-input`, and a vanished pane returns `dead`.

For finite **shell** commands, use `run`, then `wait --done --idle 800` if needed: exact completion
races verified idle/prompt detection, without sleeping. For long-lived programs, read already-printed
readiness or use `wait --pattern` for a future event. Silence in a program terminal does not invent
shell completion; raw-mode inferred `awaiting-input` is not proof a turn finished or input is safe.

This idle/prompt behavior is armed only when idle is the default condition or `--idle` is explicit.
`wait --pattern ...` and `wait --done` keep blocking at a prompt until their requested condition,
pane death, or timeout. Add `--idle MS` when either condition should race idle/prompt detection.

`wait --human` is the exception: a prompt never resolves it, with or without `--idle`. Handing off
*because* of a prompt and then being handed that prompt straight back is a spin, so `--human` waits
for the prompt to be **answered** — a human `note`, the terminal visibly moving again (`running`),
or the command completing (`done`). If it times out, the human has not come yet: the `next` repeats
the same wait with a longer deadline (adding `--notify` if you left it out), and following it is the
correct move. If the tool client
interrupts, reissue that handoff immediately; keep the 300s default or an explicit duration ≥300s.
A resumed program uses `--idle 800`, never `--done`. A `human-done` note alone is not completion;
check state with `ls` before another wait: on v1.8.0+ pure `--done` at idle returns a finished,
unreported command at once with its whole span (possibly what the human typed), otherwise it
subscribes to a future command. Do not automatically `peek` a sensitive span: handoff suppression is not redaction or
journal secrecy. Never put credentials in notes. See [collaboration.md](collaboration.md).

## A note from inside a pane says E_NO_TERMINAL or wakes the wrong waiter

Inside the pane, `PAIRMUX_SOCKET` points to its child layer. For an unsolicited update, use
`pairmux report "The API schema changed"`. It leaves a note on the worker's row in the owner's
layer. The owner uses `pairmux wait worker --note` for that update and `wait worker --turn` for
the agent's answer. See [the runnable recipe](collaboration.md#reporting-from-inside-a-pane).

## E_SCOPE — a layer outside your scope

You run inside a pairmux terminal and addressed a layer above or beside your own (the top, your
owner, a sibling) — typically a `--socket` copied from a hint or log. That is refused by design:
control flows down only. Drive your own layer and below (`pairmux ls --tree` shows them), and ask
your owner for anything else with `pairmux report "..."`. Do not unset `PAIRMUX_SCOPE` or change
`PAIRMUX_SOCKET` to get around it. See [hierarchy.md](hierarchy.md).

## E_POLICY / E_HUMAN_ONLY — the human's guardrails (v1.8.0+)

`E_POLICY`: the human's approval policy refused the command with a `deny` rule (the message gives the
reason), refused `new --cmd` because a rule matched it (open a shell terminal and `run` it there, which
can be held for approval), or the policy file is unreadable/malformed. A broken file stops every
[gated command](collaboration.md#approval-holds) until the human fixes it. `E_HUMAN_ONLY`: `approve` or `notify add` ran from an
agent context. In every case tell the human and change approach; never edit the policy, unset agent
variables, or run the command through another route.

## `E_BAD_ARGS: unknown flag --stable` (or `--diff`, `--ignore-rows`)

The installed pairmux is older than v1.8.0. Fall back: `wait --stable` → `wait --idle` or a future
`--pattern`; `peek --diff` → `peek --screen`. Do not update pairmux yourself mid-task.

`unknown flag --until`: older than v1.14.0. Fall back: `ask` or `wait NAME --turn` without it, read
the message, and run `wait NAME --turn` again for as long as the message lacks the line you asked
for and the agent is still working (`peek NAME --screen`).

## `wait --stable` never returns `stable`

Something on the screen keeps changing. A spinner or elapsed-time counter means the program is still
working: keep waiting (repeat the `next` on `timeout`). A row that changes while the program is idle
(a clock, a token or cost counter, a blinking status) must be masked: `--ignore-rows -1` or
`--ignore '[0-9]+'`. Read `peek --screen` once to find it.

## E_TMUX — the terminal backend failed

`E_TMUX` (historical name) means the backend failed: tmux, or pairmux's built-in server. Run
`pairmux doctor`; its first line says which backend is in use, why, and the socket path or tmux
version.

**tmux backend.** If tmux reports `Permission denied`, `No such file or directory`, or
`File name too long` under `/tmp/tmux-*`, point its socket root at a short writable directory and
retry:

```bash
export TMUX_TMPDIR="$TMPDIR"
pairmux doctor
```

pairmux honors `TMUX_TMPDIR`. This also avoids macOS sandbox restrictions and the Unix socket path
length limit.

**Built-in backend.** Its socket, lock, and log live in a runtime directory: on Unix
`$PAIRMUX_TMPDIR`, else `$TMUX_TMPDIR`, else `/tmp`, then `pairmux-<uid>/` (must be yours and mode
0700); on Windows `%PAIRMUX_TMPDIR%`, else `%LOCALAPPDATA%\pairmux`, then `run\`. A "runtime
directory" / "too deep" / "unsafe runtime directory" / permission error means: set `PAIRMUX_TMPDIR`
to a short writable directory you own and retry (socket paths are limited to about 100 bytes; pairmux
refuses a directory another user owns or can reach). If the server "did not start",
run `pairmux doctor` for the current log and any archived crash log (`server_logs.current` and
`server_logs.previous`). A clean exit normally removes the current log. The next start after a
crash saves the last 1 MiB as `<socket>.log.1`. If archiving fails, startup continues with a
warning and keeps the current log, trimming it to the newest 2 MiB if it exceeds 4 MiB.

Keep the same `PAIRMUX_BACKEND`, `PAIRMUX_TMPDIR`/`TMUX_TMPDIR`, `PAIRMUX_SOCKET`, and
`PAIRMUX_STATE_DIR` in every process that needs to share a terminal.

## A child agent runs the wrong model or endpoint

A terminal inherits its creator's environment, including proxy settings such as
`ANTHROPIC_BASE_URL` / `ANTHROPIC_MODEL` exported by wrappers like `alc`. Pass the model explicitly
in `--cmd`, clear unintended variables there (`env -u VAR …` on POSIX), and check variable **names**
in a fresh shell terminal (`env | cut -d= -f1 | grep '^ANTHROPIC_'`), never secret values.

**pairmux 1.5.1 and older, tmux backend:** new terminals got the tmux server's *global* environment —
captured from whichever process first started that server (e.g. a stale `alc --codex claude`
session) — instead of the caller's. Fixed in pairmux 1.6.0. On older versions, with the same
`TMUX_TMPDIR`, inspect and clear the stale variables (socket `pairmux` is the top layer; a nested
layer's socket is its `PAIRMUX_SOCKET` / the `[layer:…]` badge in `ls`):

```bash
tmux -L pairmux show-environment -g | cut -d= -f1 | grep '^ANTHROPIC_'
tmux -L pairmux set-environment -g -u ANTHROPIC_BASE_URL
```

This affects terminals created afterwards. Alternatively restart the server
(`tmux -L pairmux kill-server`) — only when `pairmux ls --tree` shows no work running in it; it
ends every terminal on that socket.

## A terminal I created is missing from `ls`

The two backends keep separate terminals and state, and `ls` lists only the selected backend's
terminals (live or dead). Automatic selection prefers a built-in server already running for the
socket (unless a tmux server runs there too), then tmux 3.2+ if it is on PATH, so a different
environment (another `PAIRMUX_BACKEND`, or `PATH` without tmux) can select the other backend. Check `pairmux doctor`'s `backend` line, and use
the same `PAIRMUX_BACKEND` (`tmux` or `builtin`) as the process that created the terminal. An invalid
`PAIRMUX_BACKEND` is `E_BAD_ARGS`; `PAIRMUX_BACKEND=tmux` on Windows is an error.

## Output was truncated

Never re-run to see more — the journal already has everything. Follow the `truncated.get_full`
pointer, or query the journal directly:
```bash
pairmux log build --cmd 3          # the whole command's output
pairmux log build --grep "error|FAIL"   # just matching lines, with line numbers
pairmux log build --range 400:460  # a specific line range
pairmux log build --range 1:end    # every shaped line (can be large)
```
`peek` and default `log` intentionally read bounded journal tails and report both line shaping and any
skipped raw-byte prefix. Explicit `--cmd`, `--grep`, and `--range` selectors read the complete selected
history and can return large results, so prefer a narrow regex or bounded range for dense logs.

## Journal grew huge / state dir eating disk

Journals are retained on `kill` so post-mortem `log` keeps working; the flip side is that a chatty
dev server or `tail -f` grows its `raw.log` indefinitely, and dead terminals keep their history
until you reclaim it. When a reply warns `journal is large (…MB)`:

```bash
pairmux kill chatty && pairmux new --name chatty   # rotate: old journal becomes chatty.prev
pairmux prune chatty                                # reclaim the archived journal's disk
pairmux prune --older-than 7d --dry-run             # sweep preview: all dead terminals + archives
pairmux prune                                       # actually reclaim
```

Pruned history is unrecoverable — `log --cmd N` for anything you still need first. `pairmux doctor`
shows total retained bytes and the largest terminals.

## Sentinel mode / `--cmd` terminals

A terminal created with `--cmd` reports `mode:"sentinel"` but is a **program**, not a shell:
`run` and `wait --done` return `E_BAD_ARGS`. For a coding agent use `ask` or `tell` and `wait --turn`
(v1.12.0+). For other programs use `send`/`peek`, `--idle`, a future `--pattern` or an explicit
`report` with `wait --note`. Program exit gives `dead`.

An unknown interactive **shell**, or a shell whose OSC 133 probe failed, can also report `sentinel`.
There, injected markers still support `run`/`--done`: POSIX-like shells carry `$?`, Fish uses `$status`,
and `cmd.exe` uses `ERRORLEVEL`. `mode` alone does not identify the terminal kind.

## Environment check

If terminals behave oddly (no completion detected, notifications missing), run the doctor:
```bash
pairmux doctor
```
It reports the backend (tmux, which needs **≥ 3.2**, or the built-in multiplexer, which needs no
tmux), state-dir writability, the per-shell completion tier (`hooks`, `hooks-no-C`,
`hooks-degraded->sentinel`, or `sentinel`), and notifier availability. `hooks-no-C` means completion
works but human-interleave correlation is slightly weaker (e.g. bash 3.2, PowerShell). Fish 4+
supplies native OSC 133 marks; older/degraded Fish uses its sentinel fallback. pairmux runs natively
on macOS, Linux, and Windows 10 1809+ (built-in backend; from v1.0.0), and inside WSL. Shell
selection is `PAIRMUX_SHELL` > `SHELL` > OS fallback; on Windows `SHELL` must name a real file, else
pwsh → Windows PowerShell → COMSPEC/`cmd.exe`. Secret detection there reads the console input mode, and falls back to wording for tools that
read key by key and for terminals created before an upgrade.
`doctor` can return `ok:true,status:"issues"`; read the report and fixes, not just the success flag.
From v1.15.0 the report has a row for each agent CLI on `PATH` (`agent claude`, `agent codex`,
`agent agy`): `reports its turns to pairmux`, `reports completed turns only`, or `does not report
turns` with the reason, which is when `ask` comes back `stable` with a screen instead of a final
message. It also has an `approval policy` row; a policy that does not load is an issue there. With
`--json`, every row is an object in `checks` (`name`, `ok`, `detail`, optional `fix`): match on
`name`, and `ok:false` marks the failed ones. On an older CLI `checks` is absent: read `output`.
