# Interactive programs playbook

Some programs stop and wait for input: a `[y/N]` confirmation, a REPL, a pager, a password prompt.
pairmux detects when a terminal is waiting and refines its status from `running` to `awaiting-input`,
with one hard rule for secrets.

## awaiting-input

When a command goes quiet and its last screen line looks like a prompt, `status` becomes
`awaiting-input` and `next` shows how to answer:

```bash
pairmux run deploy "terraform apply" --timeout 30s
```
```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"deploy","mode":"hooks","output":"\nDo you want to continue? [Y/n] ","next":["pairmux send deploy --text <answer> --enter"]}
```
```bash
pairmux send deploy --text yes --enter
```

pairmux decides this mostly from the **terminal itself**, not from the words on it:

- **Echo off while canonical (whole-line) input remains enabled is a credential signal** on
  macOS/Linux; it is independent of wording or language. Raw-mode TUIs also turn echo off, so
  echo-off alone is not a secret verdict. On Windows pairmux reads the pseudo console's input mode
  the same way (line input on, echo off), but tools that read key by key (OpenSSH, Python `getpass`,
  `Read-Host -AsSecureString`) show no such mode, so for them it relies on wording.
- **A recognized phrasing** — `[y/N]`, `(yes/no)`, `password:`, `PIN:`, OTP/MFA codes, API keys,
  pagers (`--More--`, `(END)`, a bare `:`), "press any key" — classifies without waiting.
- **Anything else that goes quiet mid-line** for ten seconds can be reported as unrecognized.
  `Building... ` can look like a question even while work continues: inspect before answering.
- **Raw-mode programs** can also produce inferred `awaiting-input`. Read `peek --screen`: a TUI
  redraw is not a line-oriented prompt, and inference is **not proof** that its turn is done or
  input is safe. Wait for a future named event or an explicit note when a precise boundary matters.

It **never auto-answers** — it reports an observation, and you decide. A quiet credential command
can remain `running` when detection misses its prompt; hand off anyway rather than guessing.

`PAIRMUX_SECRET_PROMPT_RE` still extends the phrase list for a prompt that echoes what you type and
is nonetheless sensitive; `pairmux doctor` validates it. On macOS/Linux it is rarely needed: a
prompt that hides your typing is already classified without it. On Windows it is how you teach
pairmux a differently worded credential prompt from a tool that reads key by key.
`PAIRMUX_CONSOLE_PROBE=0` stops the Windows console-mode helper (wording alone then).

## The never-guess-secrets rule

When canonical whole-line input hides what gets typed, or the wording is secret-shaped — a
**password, passphrase, passcode, PIN, one-time or verification code, API key, or token** — pairmux
classifies it as a secret and refuses to offer an answer. It points at a human handoff instead:

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"dbmigrate","mode":"hooks","output":"\nPassword: ","next":["do NOT guess or type secrets","pairmux wait dbmigrate --human --notify   # hand off to the human"]}
```

**Do not invent a password, and do not pull one out of earlier output or the environment.** Hand off:

```bash
pairmux wait dbmigrate --human --notify
```

This blocks and notifies the human. A note returns `human-done` (not command completion); resumed
execution returns `running`; a finished shell command can return `done` + `exit_code`. Ordinary shell
`--done --idle 800` may replay earlier human input: use it only when the whole command span is known
safe, not just later output. Otherwise use status-only `ls` or a non-sensitive human note. A program
uses `--idle 800`, never `--done`; assess any output returned. After a note, check status (`ls`)
before deciding: on an already-idle shell, pure `--done` either returns the finished command's whole
span at once (v1.8.0+, if no `run`/`wait` reported it yet) or waits for a future command. Re-prompts stay
blocked. On timeout repeat the longer handoff wait; if
the tool client interrupts, immediately reissue the same wait. Keep the 300s default or one valid
explicit duration of at least 300s.

Resumed/completed handoffs suppress the terminal span, but `human-done` can return note text and
other outcomes can carry output. This is not guaranteed redaction or journal secrecy. Never put
credentials in notes or automatically `peek`/`log` the sensitive span. See
[collaboration.md](collaboration.md) for outcome handling and privacy limits.

## send: text vs keys

`send` applies its parts in order — text, then keys, then a trailing Enter. Literal means no
expansion by pairmux; the receiving shell/REPL still interprets the text you submit.

- `--text S` sends **literal** text (via `send-keys -l` on tmux), so `$HOME`, `;`, and quotes are
  not interpreted.
- `--key K` sends a named key. Repeatable. Valid keys: `Enter Escape Tab Space Up Down Left Right
  Home End PPage NPage BSpace DC`, `F1`–`F12`, `C-a`..`C-z`, `M-a`..`M-z`, (v1.16.0+) `BTab`
  (Shift+Tab) and `C-\ C-] C-^ C-_ C-Space`, and (v1.11.0+) `WheelUp WheelDown`: one mouse-wheel
  notch at the centre of the screen, encoded the way the program asked for mouse reports. Refused
  with nothing sent (`E_BAD_ARGS`) when the program has not enabled mouse reporting; the hint says
  to use `--key PPage`/`NPage` instead. In Claude Code `BTab` changes the permission mode: how much
  an agent may do without asking is the user's decision, so send it only when they asked for it.
- `--enter` appends a final Enter.

```bash
pairmux send repl --text "print('hi')" --enter    # type a line and run it
pairmux send app  --key C-c                        # interrupt (Ctrl-C)
pairmux send menu --key Down --key Down --key Enter # navigate a TUI
```

**Common mistake:** passing a plain character as a key. `--key q` is rejected — use `--text q` to
type the letter, or a named key like `--key Enter`. The error's `hint` says exactly this.

## Answer a prompt exactly once

After a `send`, do **not** re-send the same answer or spam Enter. For a shell command, use
`wait <name> --done --idle 800 --timeout 30s` to race completion against a later prompt; for a program,
use `wait <name> --idle 800 --timeout 30s` or its explicit future event/note. Use a shorter deadline for
fast signals, inspect the returned evidence, and use `peek` only if needed and safe.
`status:"sent"` means delivery, not success, completion, or permission to send again.

```json
{"schema":"pairmux.v1","ok":true,"status":"sent","terminal":"deploy","mode":"hooks","next":["a command is running; sent input goes to it","pairmux peek deploy"]}
```

## Pagers

A pager (`git log`, `less`, `man`) shows as `awaiting-input` with a `--More--`/`(END)`/`:` last line.
Quit it by sending `q` as text:

```bash
pairmux send review --text q     # NOT --key q (that is rejected)
```

To avoid pagers entirely, disable them at the source when you run the command:
`git --no-pager log`, `PAGER=cat`, `GIT_PAGER=cat`.

## REPLs (Python, node, psql, …)

A REPL never "finishes" until you exit it. When you know the entrypoint up front, use a program
terminal and drive it with `send` + `peek`:

```bash
pairmux new --name repl --cmd "python3" # running (or dead if it already exited)
pairmux peek repl                     # inspect startup/readiness already printed
pairmux send repl --text "2 + 2" --enter
pairmux wait repl --idle 800 --timeout 5s # fast prompt/death observation, not shell completion
pairmux peek repl                     # verify "4" and the next prompt
pairmux send repl --text "exit()" --enter
```

A `--cmd` terminal is a program, even with `mode:"sentinel"`: `run` and `wait --done` return
`E_BAD_ARGS`. Its exit is `dead`. Idle waits can surface inferred prompts, not guaranteed REPL-turn
completion; have the program run `pairmux report` for a reliable protocol boundary (see collaboration).
Pattern waits match only future output: inspect startup readiness before waiting for a later event.

If the REPL needs setup performed by an existing shell, start a shell terminal first and use `run`.
A recognized quiet prompt returns `awaiting-input`, while an unrecognized REPL remains `running`:

```bash
pairmux new --name repl
pairmux run repl "source .venv/bin/activate && python3" --timeout 30s
```

## Full-screen TUIs

For a full-screen app (vim, htop, a menu), the journal tail is noisy — use the screen render instead:

```bash
pairmux peek tui --screen     # a snapshot of the current viewport (capture-pane semantics)
pairmux send tui --key Down --key Enter
pairmux send tui --key Escape
```

`--screen` folds every run of 6 or more blank rows into one `… N blank rows …` line (v1.11.0+), so a
tall, mostly empty screen costs a line, not a hundred. A program on the **alternate screen** (vim,
less, htop, every agent UI) has no scrollback: what scrolled off is only inside the program. Scroll it
back and look again — `peek --screen`'s `next` says how for the program shown:

```bash
pairmux send tui --key WheelUp --key WheelUp --key WheelUp   # mouse-aware programs (agent UIs)
pairmux send tui --key PPage                                 # programs without mouse reporting
pairmux peek tui --screen
pairmux send tui --key WheelDown                             # or NPage, or just type: back to the bottom
```

## Driving another agent's UI

**v1.12.0+.** Use `ask` to get one answer. For work you want to start now and collect later,
use `tell` followed by `wait --turn`. First check the model, login and input box. A tall screen
keeps more of the conversation visible (`--size` v1.11.0+ on tmux, v1.9.0+ built-in).

```bash
pairmux new --name agent --size 160x200 -- claude   # also codex or agy
pairmux peek agent --screen
pairmux ask agent "Which test is failing and why?"
# After reviewing the answer, give it a follow-up.
pairmux tell agent "Fix just that case and run the affected tests."
pairmux wait agent --turn --timeout 10m
```

For several ready workers, use `pairmux ask a,b "Which test failed?"` or `pairmux tell a,b --file brief.md`
and `pairmux wait a,b --turn --all`. Inspect every `results` row, especially a `stable` screen
from a worker without hooks. See [Waiting on workers](hierarchy.md#waiting-on-workers).

An agent UI may treat a burst from `send --text … --enter` as a paste and keep the Enter
inside the composer. Codex left the message unsent in testing. Claude Code can do the same
for long or multi-line text. With bracketed paste enabled, `tell` and `ask` paste once and
look for the text or a new `[Pasted …]` marker before pressing Enter. Otherwise they type the
text and press Enter without that check. Keep `send --key` for individual keys.

- `pasted` means pairmux withheld Enter. Look at `peek agent --screen` before taking action.
- On `turn-end` read `output` and verify the result. On `blocked` inspect the prompt and hand
  decisions outside your authority to the human. Codex with native hooks reports refusal
  or Esc as `turn-failed`. With `notify` alone, permission prompts can go unreported. On
  `timeout` inspect the screen, then continue `wait agent --turn` without sending a duplicate.
- Use `report` and `wait --note` for updates a worker pushes up independently of its answer.

### When the CLI reports no turns

If `agent.hooks` is `none` or the agent is unrecognised, `ask` returns the settled screen. `wait --turn`
returns `stable` after 2 s without a visible change. To tune the interval or inspect a UI mid-turn,
use the rendered screen (v1.8.0+). A UI can repaint constantly, keeping `--idle` from firing.

```bash
pairmux wait agent --stable 1500 --timeout 30s
pairmux peek agent --diff
```

- **`stable` means the screen stopped changing**, not that the turn is done or correct: read the diff.
  A spinner or elapsed-time counter keeps the screen unstable — that is the UI saying "still working";
  on `timeout` with a spinner visible, wait again rather than sending more input.
- **A row that changes while the program is idle** (a clock, a token counter) must be excluded or
  `--stable` never fires: `--ignore-rows -1` (last row; `1..2,-3..-1` for ranges) or
  `--ignore '[0-9]+'`. Nothing guesses which rows are volatile; do not mask the row you need to see.
- **Do not re-read the whole screen each turn.** The first `peek --diff` returns the full screen;
  later ones return only changed rows (`N|text`) and a one-line summary, or the full screen with the
  reason when a comparison would mislead (resize, clear, mostly new). Follow the reply's `next`
  (`send`, `wait --stable 1500`, `peek --diff`).
- **To read a whole answer**, `peek agent --screen` on the tall screen; the empty rows above the
  agent's input box fold into one `… N blank rows …` line. For turns that scrolled off, `send agent
  --key WheelUp` (repeat) and `peek --screen` again; `WheelDown` or typing returns to the bottom.
- See [hierarchy.md](hierarchy.md) to collect answers from several workers.
- On a pre-1.8 CLI the flags are unknown (`E_BAD_ARGS`): use `peek --screen` and a future `--pattern`.
