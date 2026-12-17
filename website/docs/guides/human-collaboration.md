---
title: Human collaboration
description: "Watch an agent's live pairmux terminal, take it over with attach, answer a secret prompt yourself, and hand control back with a note."
---

# Human collaboration

pairmux terminals are real PTYs — tmux panes, or panes on pairmux's built-in server — so a human
can watch them, take one over, perform an action the agent cannot or should not perform, and hand
back in the same live session. A **note**, rather
than attach/detach itself, is the explicit hand-back signal.

## The three human commands

- **`pairmux watch`** — a live dashboard of every terminal: status, lock holder, current command, last activity. Awaiting-input rows are flagged `!!`, dead rows `xx`; in v1.12.0+ so is a coding agent stopped at a permission prompt, whose row ends in `[claude blocked]`. `Ctrl-C` quits.
- **`pairmux attach [name]`** — from an interactive terminal, step into the live pane. Detach with
  `Ctrl-b d` on either backend. The command refuses a non-interactive stdin or stdout. What it opens
  depends on the [backend](../concepts.md#terminal-backends):
  - **tmux:** a tmux client focused on `name`; detach with tmux's configured binding (default
    `Ctrl-b d`). It refuses to nest inside tmux: if already inside tmux, detach to the outer shell or
    use another terminal before running `attach`, because `switch-client` cannot cross to pairmux's
    separate named socket. A terminal created with `new --size` (v1.11.0+ on tmux) goes back to its
    own size once the last client has left.
  - **built-in:** your terminal attaches straight to the pane, with no session or window list and no
    status bar, on the alternate screen so your own scrollback survives. Press `Ctrl-b ?` for
    [help](#keys-while-attached) or `Ctrl-b d` to detach. With no
    name it opens the only live terminal (several → `E_BAD_ARGS` listing them). It works inside tmux
    but refuses to attach a pane to itself. While you are attached the pane takes your terminal's
    size (with several humans, the latest attach or resize wins) and returns to its own size
    (`new --size`, 220x50 by default) when the last one detaches. Detaching prints
    `[detached from NAME] tell the agent what you did: pairmux note NAME "..."`; if the program exits
    while you are attached, you see its exit message instead.
  - **`--ignore-size`** (v1.9.0+) watches without resizing: your window never changes the terminal's size, so
    you can keep an eye on a terminal from a second, smaller window while someone else works in it
    at full size (or while the agent keeps its wide screen). You see the terminal's top-left corner
    at your window's size — clipped when it is smaller, padded when it is larger — and can still type
    and detach as usual. On tmux this is `attach-session -f ignore-size`, which only ignores your size
    while someone attached without it. See [attach](../cli-reference.md#attach).
  - **`--quiet`** (v1.9.0+) prints nothing when the attach ends, for a script that wraps `attach` and says
    its own thing.
  - **`--stream`** (v1.10.0+, built-in backend) is for a program that wraps `attach` and processes the
    output, such as a filter that masks secrets: it receives the program's output as written and is
    never sent a redraw of the screen in its place (one synchronisation frame aside), with no prefix
    key. See [attach](../cli-reference.md#attach).
- **`pairmux note <name> [text...]`** — append a non-secret message. Omit the text at an
  interactive terminal to get a one-line prompt. `run` and `peek` expose unseen notes
  in `notes`; `wait --human` returns one as `status: human-done` with the note text in `output`.
- **Subscribe** — `wait --done` blocks until the terminal's command finishes and reports its
  `exit_code`, whoever started it. Any number of agents can hold one at once. A command that `run`
  left `running` and that finished before anyone waited is reported at once (without
  `duration_ms`); the wait records it, so the next `wait --done` waits for the next command.

```bash
pairmux watch
```

```text
pairmux watch — 15:15:04 — socket pairmux  (Ctrl-C to quit)

   NAME       STATUS          MODE   LOCK   AGE  CMD
   build      running         hooks  22018  3s   sleep 8
!! review      awaiting-input  hooks  -      6s   printf 'Human approval [y/N] '; read answer
   dev        idle            hooks  -      1s   -
```

## Keys while attached

On the **built-in backend**, the hint disappears after four seconds or on your first keystroke.
Press `Ctrl-b` for a short key list or `Ctrl-b ?` for help. From help, press `n` to write a note,
`s` for the session manager, `r` to redraw, or `d` to detach. Any other key closes help. You can
also use these keys directly after `Ctrl-b`. Press `Ctrl-b Ctrl-b` to send a literal `Ctrl-b`.

On **tmux**, use the prefix shown in the status line. With the default bindings,
`Ctrl-b ?` opens the pairmux menu. Choose `N` to leave a note, `d` to detach, or `?` for
all tmux keys. If you rebound `?`, your binding stays in place.

For example, after answering a prompt, press `Ctrl-b n` on the built-in backend or
`Ctrl-b ? N` on tmux. Type `Signed in. Please continue.` and press Enter. The agent can
see the note immediately, even before you detach. An empty line cancels. Keep secrets out
of notes because the journal retains them. See [attach](../cli-reference.md#attach) for
`--quiet`, `--stream` and `PAIRMUX_ATTACH_HINT`.

## The handoff story

This reproducible loop uses a harmless approval prompt. The agent does not answer on the user's
behalf: it summons a human, the human answers in the pane, then leaves a note so the agent knows
control has returned.

**1. The agent creates a terminal and reaches a prompt that requires human authority:**

```bash
pairmux --json new --name review
pairmux --json run review 'printf "Human approval required [y/N] "; read answer; printf "answer=%s\n" "$answer"'
```

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"review","mode":"hooks","output":"Human approval required [y/N] ","next":["pairmux send review --text <answer> --enter"]}
```

The example shows `mode: hooks`; another supported shell may report `mode: sentinel` while keeping
the same handoff states.

The CLI describes how input could be sent, but the agent's authorization policy requires a human to
make this decision.

**2. The agent hands off and blocks**, firing a desktop notification:

```bash
pairmux --json wait review --human --notify --timeout 5m
```

`--notify` uses `osascript` on macOS, `notify-send` on Linux, or Windows PowerShell on Windows,
and is best-effort. From v1.8.0 it also pushes to your phone or chat when you have set that up —
see [Reach me when I'm away](#reach-me-when-im-away); on v1.7.0 and older `--notify` is the desktop
notification only. `wait --human`
returns on a note, on the handoff resolving without one (below), on pane death, or on the deadline;
its default timeout is 300 seconds. A `status: timeout` means the human has not come yet: the `next`
repeats that exact wait — conditions preserved, deadline doubled, never under 300 seconds, and with
`--notify` added if you left it out, since the human has not come — so follow it and keep waiting
instead of sleeping or acting alone.

**3. The human takes over, answers, detaches, and leaves a non-secret note:**

```bash
pairmux attach review # type y in the pane, then detach with Ctrl-b d
pairmux --json note review "approved; entered y and detached"
```

The `run` command in step 1 is POSIX shell syntax. In a Windows PowerShell terminal (the Windows
default), prompt with `Read-Host` instead; the handoff, attach, and note steps are the same.

**4. The agent's `wait` returns on the next polling pass after the note lands:**

```json
{"schema":"pairmux.v1","ok":true,"status":"human-done","terminal":"review","mode":"hooks","output":"approved; entered y and detached","next":["pairmux peek review"]}
```

**5. The agent resumes** by following `next`:

```bash
pairmux --json peek review
```

## Reach me when I'm away

*v1.8.0+.* A desktop notification only helps if you are at the desk. Configure an off-desk target
once and every `wait --notify` also goes there. With [ntfy](https://ntfy.sh) (subscribe to the same topic in its
phone app; pick a long, unguessable topic name — anyone who knows it can read it):

```bash
pairmux notify add             # paste https://ntfy.sh/<your-unguessable-topic>, then Enter
pairmux notify test            # your phone should buzz
pairmux notify                 # what is configured (credentials redacted)
```

`notify add` reads the target from stdin so it stays out of your shell history, and writes it to
`~/.config/pairmux/notify.conf` (`$XDG_CONFIG_HOME/pairmux/`, or `%AppData%\pairmux\` on
Windows), created owner-only on macOS and Linux (mode `0600`; on Windows it inherits your
profile directory's access list). Slack, Discord and Telegram webhooks, Bark, a generic JSON webhook,
and `cmd <command line>` (anything you can script: mail, a pager, a home-automation call) work the
same way; the [CLI reference](../cli-reference.md#notify-v180) lists the formats.

A file, rather than only an environment variable, because `wait --notify` runs in the *agent's*
process, not your shell. An agent started from an IDE, a desktop app or an MCP host never sees your
`~/.zshrc` exports. A sub-agent in a pairmux terminal does inherit the environment of whoever created
that terminal, but that is only as good as the top of the chain. The file is read by every pairmux
process running as you. `PAIRMUX_NOTIFY` (targets, space-separated) and `PAIRMUX_NOTIFY_CMD`
override it per process when set, and `PAIRMUX_NOTIFY=off` silences off-desk delivery.

**What is sent.** The terminal as you would attach to it from the top of the tree (a sub-agent's
terminal is `worker/tests`, however deep the agent that waited), its project — the basename of the
directory the terminal was created in, so `review` in one checkout is told from `review` in
another — your host name, and the attach command:

```text
pairmux: worker/tests (shop-api) needs you
Terminal worker/tests (shop-api) on devbox needs you.
Attach: pairmux attach worker/tests
```

A wait over several terminals puts each on its own line, with its own project. A terminal created by
a pairmux older than this feature has no recorded directory and names no project. Never terminal
output, the prompt text, or a full path: the message leaves your machine, and the screen around a
password prompt can hold things that must not. What you need to see is in the terminal you attach to.
There is no switch to drop the project; if you want a different message, use a `cmd` target and
compose it from the `PAIRMUX_NOTIFY_*` variables.

**What the agent learns.** The envelope that ends the wait carries `notified`, one entry per
delivery with the target redacted to its kind and host:

```json
"notified":[{"target":"desktop","status":"sent"},{"target":"ntfy https://ntfy.sh","status":"sent"}]
```

A push that fails is reported as `failed` and never fails or delays the wait; pushes are sent in the
background while the wait blocks, at most 5 seconds each, and not retried. The timed-out wait's
`next` always includes `--notify` (it adds it when the first wait lacked it), so the summons is
sent on each retry; a push for the same
terminal within 60 seconds of the last one is `skipped`, which stops an agent looping on short waits
from flooding your phone.

Only you add targets: `notify add` is refused when it runs where an agent does (inside a pairmux
terminal, or in a shell an agent CLI started — `CLAUDECODE`, `CODEX_SANDBOX`, `GEMINI_CLI`,
`OPENCODE`), because a target an agent picked could be its own webhook or a `cmd` line that later
runs in your other sessions. Agents may still run `pairmux notify` and `pairmux notify test`. This is
a guardrail for cooperative agents, not a boundary: the file is yours, and anything running as you
can edit it.

Webhook URLs and bot tokens are credentials. pairmux never prints them (envelopes, `doctor` and
errors show scheme and host only) and never passes them on a command line. They are not hidden from
the agent: it runs as you and can read the file and its own environment.

## Secret prompts

For recognized secret prompts — password/passphrase/passcode, PIN, one-time and verification
codes, API keys, tokens, and localized sudo password prompts — pairmux removes `send` from the
suggested next steps and recommends handoff (recognition is best-effort; a known credential prompt
sitting quiet at `running` deserves the same handoff even without the classification):

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"login","mode":"hooks","output":"Password: ","next":["do NOT guess or type secrets","pairmux wait login --human --notify   # hand off to the human"]}
```

This is guidance, not a credential vault or input firewall. The agent must not put a secret in
`send`, `note`, command-line arguments, or journal searches. pairmux captures pane output; password
programs normally suppress terminal echo, but a program that echoes typed input can put it in the
journal. Before entering a real secret, the human must confirm that the prompt hides input.

On macOS/Linux an echo-suppressed prompt is classified as secret whatever its wording. On Windows
pairmux reads the pseudo console's input mode, and line input with echo cleared is classified the
same way. Many Windows tools read key by key (Win32-OpenSSH, Go's `x/term`, Python's `getpass`,
PowerShell's `Read-Host -AsSecureString`), which that mode does not show; for them classification
relies on the prompt's wording (PowerShell's `Read-Host -AsSecureString -Prompt Password` shows
`Password: `). Extend the wording with `PAIRMUX_SECRET_PROMPT_RE` when your tools phrase credential
prompts differently. Terminals created before an upgrade, and runs with `PAIRMUX_CONSOLE_PROBE=0`,
use wording alone.

### Rehearse a secret handoff safely

This demo creates its terminal first and uses a disposable input value. The simulated program turns
terminal echo off before reading (POSIX shell):

```bash
# Terminal A: create a terminal and start the prompt.
pairmux --json new --name handoff
pairmux --json run handoff "sh -c 'printf \"Password: \"; stty -echo; IFS= read -r secret; stty echo; printf \"\\ninput received\\n\"'"

# Once run reports awaiting-input, hand off and block.
pairmux --json wait handoff --human --notify --timeout 5m
```

`sh` and `stty` do not exist in a Windows PowerShell terminal. There, start the prompt with
`Read-Host`, which masks what is typed (it reads key by key, so pairmux recognizes the prompt by its
`Password:` wording); the single quotes keep the calling shell from expanding `$p`:

```powershell
pairmux --json run handoff '$p = Read-Host -AsSecureString -Prompt Password; echo done'
```

From a second interactive terminal (on the tmux backend, outside an existing tmux client), run
`pairmux attach handoff`, type a disposable value such as `demo-only`, press Enter, and detach with
`Ctrl-b d`. The built-in backend then prints
`[detached from handoff] tell the agent what you did: pairmux note handoff "..."`. Leave the note:

```bash
pairmux --json note handoff "demo input completed"
```

The wait in Terminal A returns `human-done` with that text. Without the note it would still have
returned once the prompt was answered (see [When the human leaves no note](#when-the-human-leaves-no-note)).
Clean up with `pairmux --json kill handoff`. Never type a real secret into a demo, and never ask an
agent to guess one.

## Notes flow both ways

A note is a general side channel, not just for handoffs. A human (or another agent) can leave context at any time:

```bash
pairmux --json new --name build
pairmux --json note build "reviewed the failure; retry the local fixture"
pairmux --json peek build
```

The `peek` response includes the note in `notes`; these are the relevant fields (the full response
also carries the usual `pairmux.v1` fields and may include shell output):

```json
{"status":"idle","notes":["reviewed the failure; retry the local fixture"]}
```

`ls` shows a `[notes:N]` badge for terminals with unseen notes, so a human can see what's waiting to be picked up.

:::note
### When the human leaves no note

A human who answers a prompt and walks away records nothing at all — attaching is a live terminal
operation, and typing into the pane is not an event. So `wait --human` also ends the moment the
terminal is visibly moving again: `status: running`, whose `next` offers `wait --done` for following
the command the rest of the way. The distinction is deliberate — a password answered at second two
can be followed by a five-minute migration, and the agent is released at second two, not at minute
five. When the command instead finishes without printing anything after the answer, or had already
finished, the reply is `status: done` with its `exit_code`. A wrong password that re-prompts keeps
the wait blocked — the terminal is still awaiting input.

Waiting late is fine too: hand off, go do other work, and a completion that already landed returns
from the next `wait --human` immediately. Unlike a note, it is consumed: the wait that reports it
records the command's end, so a later `wait --human` or `wait --done` does not return it again.

Neither of those outcomes carries `output`. The span they would quote is the span the human typed
into, and a handoff exists precisely so the agent never sees it; the agent gets the fact and the exit
code, and `peek`s if it needs more. A `note` is still the only way to tell the agent *what* you did.

`wait --human` also returns immediately if a note is already waiting and unseen. `peek` and `wait`
are read-only, so neither consumes it: another `wait --human` can return the same note again. What
marks a note answered is the agent acting on the terminal — a completed `run`, or a `send`. Both are
recorded, and notes older than the latest of them are then considered seen.

`send` counts because a terminal holding a long-lived program never completes a command at all. If
only `cmd_end` closed a note, a loop of "instruct the program, wait for its reply" would get the
first note back instantly on every wait after the first, and never block.
:::

Ordinary `wait --idle` and `wait --pattern` do not copy notes into `notes`. Use `peek`/`run` to read
that field, or use `wait --human` when the note itself is the condition; the latter returns the note
in `output`, not `notes`.

## When the agent should wait for the human

While a human is typing in a pane, the agent should not fight them for it. Once the agent initiates a
handoff, it should `wait --human` rather than `run` or repeatedly `send`; `send` warns when a human
is attached. Attaching alone is a live terminal operation and creates no event, so the note — not
detach — is the machine-visible hand-back signal.

## Commands that never prompt

A handoff needs the program to ask for something. A force push or a `terraform destroy` asks for
nothing. To have pairmux hold such commands for you before they are typed, set up an
[approval policy](./approval-policy.md). The agent then blocks on the same `wait --human`, and you
answer with `pairmux approve` or `pairmux deny`.
