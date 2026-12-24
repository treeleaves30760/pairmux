---
title: Interactive programs
description: "Drive REPLs, pagers and [y/N] prompts with pairmux: how awaiting-input detection works, sending text versus keys, and why agents must never guess secrets."
---

# Interactive programs

Some programs stop and wait for input: a `[y/N]` confirmation, a Python REPL, a pager, or a
password prompt. pairmux recognizes common prompt shapes after output has been quiet for 800ms and
reports how the driving agent should proceed. It never answers a prompt automatically.

## awaiting-input

Create a shell terminal first, then run a harmless confirmation command. When the last non-blank line
matches a recognized prompt and stays quiet, the status refines from `running` to `awaiting-input`:

```bash
pairmux --json new --name confirm
pairmux --json run confirm 'printf "Continue? [y/N] "; read answer; printf "answer=%s\n" "$answer"'
```

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"confirm","mode":"hooks","output":"Continue? [y/N] ","next":["pairmux send confirm --text <answer> --enter"]}
```

The JSON examples show a hooks-mode shell. A terminal may instead report `mode: sentinel`; the
prompt and status handling described here is the same.

Answer once with `send`. It writes input but does not wait for the program to process it, so follow it
with `wait` before reading the result:

```bash
pairmux --json send confirm --text y --enter
```

```json
{"schema":"pairmux.v1","ok":true,"status":"sent","terminal":"confirm","mode":"hooks","next":["a command is running; sent input goes to it","pairmux peek confirm"]}
```

```bash
pairmux --json wait confirm --idle 800
pairmux --json peek confirm
```

`wait --idle` can return `idle`, `awaiting-input`, `dead`, or `timeout`; inspect `status` instead of
assuming the answer completed the command.

pairmux recognizes `[y/N]`/`[y/N/a]`, `(yes/no)`, secret prompts (`password:`, `PIN:`, MFA and
verification codes, API keys, and localized sudo password prompts), pagers (`--More--`, `(END)`, a
bare `:`), and "press any key". It **never auto-answers** — it only reports the state.

Recognition is **best-effort and biased toward English plus common locales**. A prompt outside the
patterns — unusual wording, another locale, or a full-screen dialog such as pinentry — is a false
negative: the terminal just stays `running`. If a command you know needs credentials sits quiet at
`running`, treat it as a handoff candidate (`peek --screen`, then `wait --human --notify`). The
`PAIRMUX_SECRET_PROMPT_RE` environment variable adds your own RE2 pattern on top of the builtin
recognition (it never replaces it); `pairmux doctor` reports whether the pattern compiles.

### Prompts on Windows

On macOS and Linux, pairmux also reads the pane's terminal: echo suppressed while a line is being
read is what `getpass()` does, so such a prompt is classified as secret whatever its wording. Windows
has no tty, but pairmux reads the pseudo console's input mode through a short-lived hidden helper
(`pairmux __console-probe`, cached for about a second): line input with echo cleared is classified
the same way. Many Windows tools read key by key and show no such mode (Win32-OpenSSH, Go's
`x/term`, Python's `getpass`, PowerShell's `Read-Host -AsSecureString`), so for those the evidence
is the prompt's wording. A PowerShell `Read-Host -AsSecureString -Prompt Password` shows
`Password: ` and is recognized by its wording; a credential prompt phrased differently needs
`PAIRMUX_SECRET_PROMPT_RE`, or the `peek --screen` then `wait --human --notify` fallback above.
Terminals created before an upgrade, and runs with `PAIRMUX_CONSOLE_PROBE=0`, use wording alone.

## The never-guess-secrets rule

When a recognized prompt is secret-shaped — a **password, passphrase, passcode, PIN, one-time or
verification code, API key, or token** — pairmux classifies it as a
secret. Its `next` field deliberately omits a `send` command and points at human handoff:

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"login","mode":"hooks","output":"\nPassword: ","next":["do NOT guess or type secrets","pairmux wait login --human --notify   # hand off to the human"]}
```

:::danger Never type or guess secrets
This is an agent rule, not an input firewall: the CLI cannot prevent someone from manually invoking
`send`. An agent must not invent a secret, recover one from output, put one in a CLI argument or note,
or send it into the pane. Hand off with `pairmux wait <name> --human --notify`, which unblocks on a
human note or on the handoff resolving by itself. The human answers through `pairmux attach <name>`
and detaches with `Ctrl-b d` (on the tmux backend, tmux's configured binding; on the built-in
backend always `Ctrl-b d`, with `Ctrl-b Ctrl-b` for a literal `Ctrl-b`). The full flow is in
[human collaboration](./human-collaboration.md).
:::

pairmux captures pane output, not a separate secret store. Password programs normally disable
terminal echo; if a program echoes typed input, that output can enter the journal. The human should
verify that the prompt hides input before entering a real credential.

## Sending input: text vs keys

`send` applies its parts in order — text, then keys, then a trailing Enter:

- `--text S` sends literal text (through tmux's `send-keys -l` on the tmux backend); pairmux performs
  no further shell or key-name interpretation. The shell that launches pairmux still expands its own arguments, so use
  shell quoting when needed: `--text '$HOME'` sends the five literal characters `$HOME`.
- `--key K` sends a named key. Repeatable. Valid keys: `Enter Escape Tab Space Up Down Left Right Home End PPage NPage BSpace DC`, `F1`–`F12`, `C-a`..`C-z`, `M-a`..`M-z`, (v1.16.0+) `BTab` (Shift+Tab, which cycles the permission mode in Claude Code), `C-\`, `C-]`, `C-^`, `C-_` and `C-Space`, and (v1.11.0+) `WheelUp`/`WheelDown`: one mouse-wheel notch, for a program that enabled mouse reporting (see [Reading a coding agent's whole turn](#reading-a-coding-agents-whole-turn)).
- `--enter` appends a final Enter.

```bash
pairmux send repl --text "print('hi')" --enter    # type a line and run it
pairmux send app  --key C-c                        # interrupt (Ctrl-C)
pairmux send menu --key Down --key Down --key Enter # navigate a TUI
```

:::note
Passing a plain character as a key is a common mistake. `--key q` is rejected — use `--text q` to type the letter, or a named key like `--key Enter`. The error hint says exactly this.
:::

## Working with a pager

A pager (`git log`, `less`) shows as `awaiting-input` with a `--More--`/`(END)`/`:` last line. Start a
terminal, run the pager, and get out by sending `q` once:

```bash
pairmux --json new --name review
pairmux --json run review "LESS= less /etc/hosts"
pairmux --json send review --text q
pairmux --json wait review --idle 800
```

To avoid pagers entirely, disable them at the source (`git --no-pager log`, `PAGER=cat`) when you create or run in the terminal.

## Python REPL round-trip

```bash
pairmux --json new --name repl --cmd "python3" # reports running; the REPL is live
pairmux --json send repl --text "2 + 2" --enter
pairmux --json wait repl --idle 800              # returns at the next quiet >>> prompt
pairmux --json peek repl                         # now the journal contains "4"
pairmux --json send repl --text "exit()" --enter
pairmux --json wait repl --timeout 10s           # observe the program exit
```

On Windows the interpreter is usually `python` or `py` rather than `python3`, and `--cmd` runs
through the terminal's shell (PowerShell `-EncodedCommand` by default).

Known REPL, TUI, and persistent-server entrypoints should use `new --cmd`, then
`send` → `wait` → `peek`; an immediate `peek` can race the program's response. A `--cmd` terminal
stays `running` while its pane lives, but `wait --idle` can still return `awaiting-input` for a
recognized quiet prompt. The final wait returns `status: dead` if the pane exits while it is waiting;
if Python exited before the wait began, it returns `E_DEAD` instead. In either case, `log` and `peek`
can still read the retained journal. If the REPL needs shell setup first, use a shell terminal and
`run`.

## Full-screen programs: `wait --stable` and `peek --diff`

*v1.8.0+.* On v1.7.0 and older `wait` has no `--stable` and `peek` no `--diff` (both fail with
`E_BAD_ARGS: unknown flag`). Fall back to `wait --idle`, or to `wait --pattern` for text that will
appear later, instead of `--stable`, and to `peek --screen` instead of `peek --diff`. The `next`
hints that suggest `--stable` or `--diff` come from v1.8.0+ itself, so they always parse on the
CLI that gave them.

A full-screen program — another coding agent's terminal UI, `htop`, an editor — keeps writing bytes
while nothing a reader would call a change happens: it repaints an identical frame, refreshes a
status line, moves the cursor. `wait --idle` measures that byte stream, so it may never fire, and
`wait --pattern` matches a redrawn frame as readily as a new one. Two tools work on the rendered
screen instead:

```bash
pairmux --json send agent --text "Summarise the failing test" --enter
pairmux --json wait agent --stable 1500 --timeout 600s   # the screen text stopped changing for 1.5s
pairmux --json peek agent --diff                          # only the rows that changed since you last looked
```

`wait --stable MS` samples the screen (the same capture as `peek --screen`) and returns `stable`
once its text has been identical for `MS` milliseconds. Identical repaints are not changes. The
first sample starts the clock, so the call takes at least `MS` even on a screen that settled long
ago. What counts as a change is deliberately plain — any character on any row:

- **A spinner or an elapsed-time counter keeps the screen unstable.** That is usually what you want:
  it is how an agent's UI says it is still working.
- **A row that changes while the program is idle** (a clock, a token counter) must be excluded
  explicitly: `--ignore-rows ROWS` leaves rows out (1-based from the top, negative from the bottom:
  `-1`, `1..2,-3..-1`), and `--ignore RE` deletes every match from every row before comparing
  (`--ignore '[0-9]+'` ignores changing numbers). Nothing guesses which rows are volatile; if a mask
  hides a row that matters, `--stable` can fire while that row is still moving.
- **Cursor movement, cursor visibility and colour never count.** The capture is text only, so a
  selection highlight that moves without changing any text is not a change either.
- Samples are taken every `MS/5` (between 200ms and 500ms, jittered by ±20% so a spinner whose
  period matches the interval cannot look frozen). A change that appears and reverts between two
  samples is not seen.

`--stable` composes like `--pattern`: it replaces the default idle condition, the first condition
to fire wins (`--stable 1500 --pattern "error"`), it works on several terminals at once
(`wait a,b --stable 1500`), and a timeout's `next` repeats the same wait with its masks. Each
sample costs one capture: on the tmux backend that is a `capture-pane` process (about 5ms each,
measured on an Apple-silicon Mac by `TestScreenSampleCost`), on the built-in backend one request
to its server (about 0.05ms).

`peek --diff` captures the screen and returns only the rows that changed since **this caller** last
ran `peek --diff` on this terminal, numbered, under a one-line summary:

```text
changes since caller "default" looked 400ms ago, 50 rows: 1 row changed, 49 unchanged
 3|| line two
```

A scroll is reported as one rather than as every row changing. Only rows whose text occurs once
on each screen count as evidence of a scroll, at least two are needed, and a scroll must explain
more rows than comparing in place; repeated rows such as vi's `~` filler or a box's identical
sides prove nothing and are reported as changed or unchanged in place:

```text
changes since caller "default" looked 400ms ago, 50 rows: scrolled up 3 (rows 2-4 = previous rows 5-7), 4 rows changed, 46 unchanged
 5|| line 9
 6|| line 10
 7|| line 11
 8|/ working
```

The first `--diff` look, and any look where a comparison would mislead — the screen was resized or
cleared, more than two thirds of it changed, the previous look is over 30 minutes old or was of an
earlier terminal with the same name, or it cannot be read — returns the full screen, numbered, and
says why:

```text
full screen, 50 rows (caller "default"): first --diff look; the next --diff shows only changes
 1|+-- fake agent --+
 2|| hello
...
10|+-- > input --+
(rows 11-50 blank)
```

The previous look is kept per caller in the terminal's state directory (`peek/`, files mode `0600` on Unix, at
most 16 callers per terminal and 256 KiB per screen), and removed by `kill` and `prune`. The caller
is `--as ID` if given, else `PAIRMUX_PEEK_AS` (the MCP server sets one per server process), else the
pairmux terminal the caller itself runs in, else `default`. Two agents that share a terminal from
outside pairmux terminals must pass different `--as` values, or each will see only the changes since
*either* of them last looked.

## Reading a coding agent's whole turn

*v1.11.0+ (`--size` on the built-in backend since v1.9.0).* Coding agents' terminal UIs — Claude
Code, Codex, Gemini CLI, OpenCode, agy — run on the alternate screen, which has no scrollback: what
scrolls off the top is gone from `peek --screen` and only the program itself can show it again. Two
things help an agent that drives one.

**A tall screen.** Start the agent with `--size`, on either backend:

```bash
pairmux new --name worker --size 160x200 -- claude
```

At 200 rows the recent exchange stays on the screen and `peek --screen` returns it whole. These UIs
pin their input box to the bottom, so a tall screen has a long empty stretch above it; `peek --screen`
folds every run of 6 or more blank rows into one line, so it costs a line rather than a hundred:

```text
⏺ Here are the 80 items you asked for:
  …
  80. item eighty
… 104 blank rows …
╭──────────────────────────────────────────╮
│ >                                        │
╰──────────────────────────────────────────╯
```

The size stays while nobody is attached; a person who attaches gets their own terminal's size, and
the terminal goes back to 160x200 when they leave.

**Scrolling back.** For a turn that scrolled off, scroll the program itself and look again:

```bash
pairmux send worker --key WheelUp --key WheelUp --key WheelUp
pairmux peek worker --screen
pairmux send worker --key WheelDown       # or start typing: back to the bottom
```

`WheelUp`/`WheelDown` send one wheel notch each at the centre of the screen, in the encoding the
program asked for (SGR for every current agent UI). A program that has not enabled mouse reporting
would read the event as typed text, so the send is refused (`E_BAD_ARGS`, nothing sent) with a hint
to use `--key PPage`/`NPage`, which pagers and editors scroll with. `peek --screen` says this itself:
whenever the program shown is on the alternate screen, its `next` carries the matching
`pairmux send NAME --key WheelUp` (or `--key PPage`) line.

## Running a program for another program

*v1.9.0+.* A program that embeds pairmux — a launcher that runs a coding agent so that a person's
terminal and another viewer can both attach to it — usually wants the program started exactly as it
specifies, at a known size, with an environment it supplies, and wants to learn how the program
ended. `pairmux new` does each of these, and they combine:

```bash
printf 'PATH=/usr/bin:/bin\0HOME=/home/me\0TERM=xterm-256color\0API_KEY=%s\0' "$KEY" |
  pairmux --json new --name agent --size 120x40 --env-stdin --bare --no-log -- my-agent --model x
```

- `-- my-agent --model x` starts the program with exactly that argv, without a shell; arguments with
  spaces, quotes or a leading `--` arrive unchanged.
- `--size 120x40` is the size it starts at and returns to when the last person detaches (built-in
  backend since v1.9.0, tmux since v1.11.0).
- `--env-stdin` makes the NUL-separated records on stdin its environment, so the key never appears
  in argv or in a file; `--bare` keeps pairmux's own variables out, so the program behaves as it
  would outside pairmux. Together, the environment is exactly the records.
- To get [agent turn events](../cli-reference.md#agent-hooks) with `--bare`, add `--agent-hooks`
  (v1.12.0+). In this mode pairmux only adds flags. It leaves the host's arguments and the
  files they name untouched. Claude Code 2.1.76 or newer loads a plugin from the terminal's
  state directory through `--plugin-dir`, keeping the original `--settings` path across
  restarts. A bare agy launch with its own `--settings` gets no hooks.
- `--no-log` keeps nothing it prints on disk; watch it with `peek --screen`, `wait --stable` or
  `attach`.

The reply carries the program's `pid` and size. Poll `pairmux --json peek agent` (it is cheap: one
round trip to the multiplexer and a few small file reads): it says `running` with the `pid` while
the program runs, and `dead` with `exit` — `{"code":0}`, or `{"signal":"HUP"}` after
`kill -HUP <pid>` — once it has ended; on the built-in backend never `dead` without `exit`. The
record stays in the terminal's state directory after the built-in server exits. tmux reports no
`exit` (and before v1.11.0 refuses `--size`); set `PAIRMUX_BACKEND=builtin` (and a `--socket` of the host's own) for
the full set. See [Program terminals](../cli-reference.md#program-terminals) for every detail.
