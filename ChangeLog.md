# Changelog

All notable changes to pairmux are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Any coding agent can work in a KohakuTerrarium team.** With the package `pairmux-terrarium` 0.2.0, a
  creature can be OpenCode, Qwen Code, Codex, Claude Code, agy or what `alc` starts: in a pairmux terminal
  that you can open at any time, with its own model, sign-in and rules. Its questions come to you as a card,
  and a resumed session finds it in the same conversation. See the KohakuTerrarium guide.
- `pairmux report --file F` takes the report from a file or stdin, so an agent can hand in an answer of many
  lines without a shell changing it.
- `pairmux wait NAME --note --until RE` wakes on a note that matches and passes over the others. A note of an
  approval decision now names its request (`approval.id`).
- `pairmux mcp serve --layer NAME -- deny TERMINAL` lets an agent take back its own held input.

### Fixed

- `tell` and `ask` say that a long message is a message. Newer agents (Qwen Code 0.36, Claude Code) tell
  their model that a folded-up paste is material the user handed over, so a model could read a brief and do
  nothing. pairmux now types one sentence beside it.
- `tell` gives a slow screen six seconds to show the message, not three, before it withholds Enter.

- In zsh, a long command line with Chinese or other wide characters no longer shows up at the start of
  the command's output, and neither does one that ends in a space, in any shell.

## [1.20.0] - 2027-01-02

For jobs that run for hours and the agents that wait for them. If you use 1.19.0 with KohakuTerrarium,
update: that version can lose jobs when KohakuTerrarium ends (see Fixed). The schema stays
`pairmux.v1`.

### Added

- **One wait for a job that runs for hours, with nothing missed.** `wait NAME --done --cmd ID` now
  also takes `--pattern` and `--stable`. The pattern is searched in everything command `ID` has
  printed, before the wait too, but not in the command line itself. The reply has `after`, and
  `--after N` goes on from there: each matching line is reported once, and a long log is not read
  again. Over MCP, `pairmux_wait` has `command_id` and `after`.
- **`pairmux mcp serve [--layer NAME] -- COMMAND ARGS...` runs one command as the client of that MCP
  server would**, in its layer and with its limits, prints the JSON reply and exits. An integration
  that has to look at a client's terminals needs no copy of those rules.
- **A KohakuTerrarium package, `pairmux-terrarium`.** A creature starts a job, ends its turn and is
  woken when the job ends, prints a text or goes still, also when KT was closed or killed meanwhile. Its
  plugin lets jobs go on when KT ends. Setup is in the
  [guide](https://pairmux-docs.treeleaves30760.com/guides/kohakuterrarium).

### Fixed

- **A job in a layer that you opened now does go on when KohakuTerrarium ends.** 1.19.0 said so, but on
  Linux, and on macOS for programs that are not part of the system, such as Python from Homebrew, KT
  still found the job by a variable it had inherited, and ended it. Terminals opened in such a layer no
  longer get that variable, nested ones included. A layer that KT itself opened first still ends with it.
- The end of a command line wider than the terminal no longer shows up as the first line of the
  command's output, in shells that redraw such a line (bash before 4.4, such as macOS `/bin/sh`, and
  zsh).
- `wait` on a dead terminal with `--cmd ID` points to `pairmux log NAME --cmd ID`, which still has what
  the command printed.

## [1.19.0] - 2027-01-01

For jobs that run for hours, and for agent frameworks that start pairmux over MCP. A job's log can
grow without slowing every status check, and each MCP client can have terminals of its own that you
can watch and take over. One order of commands that used to work is now refused; see Changed. The
schema stays `pairmux.v1`.

### Added

- **An MCP client can have a layer of its own.** `pairmux mcp serve --layer NAME` confines the client
  to the terminals it opens, as an agent in a terminal already is: it cannot address yours or another
  client's, and commands kept for a person refuse it. You see them as `NAME/<terminal>` in
  `ls --tree`, `events` and the TUI. The layer outlives the client, so one started again with the same
  name finds its terminals as it left them. A client that ends everything it started, such as
  KohakuTerrarium, needs the layer opened by you first: `pairmux new --name NAME/home`.
- `kill NAME` ends such a layer, `prune` reclaims its disk, and `prune NAME` also frees the name.
  `kill --all` leaves these layers running and names them.
- A guide to [using pairmux with KohakuTerrarium](https://pairmux-docs.treeleaves30760.com/guides/kohakuterrarium),
  and a section on jobs that run for hours in the long-running commands guide: one `wait` that ends
  when the job finishes, prints an error or goes still.

### Changed

- **A name is a terminal's or a layer's, not both.** `new --name a/x` while nothing is called `a` now
  opens a layer `a`, and a later `new --name a` is refused with `E_EXISTS`. It used to work: create
  `a` first, or free the name with `pairmux prune a`. Terminals opened that way with an earlier
  version keep their paths while they run.
- **A long job's log no longer slows pairmux down.** While a command ran, every status check
  (`ls`, `peek`, `events`, `wait`, the TUI) read its whole output again, and a reply about a
  finished command held that output in memory about three times over. Output is now read in
  pieces, and a progress line that is redrawn for hours is held once. Measured on macOS with
  200 MB of progress output: `ls` while the command runs went from 0.54 s and 204 MB to 0.03 s and
  19 MB, `wait --done` from 397 MB to 20 MB, and `log --grep` from 4.3 s and 587 MB to 1.3 s and
  23 MB. `wait --pattern` also read everything since the wait began on every poll; it now reads
  each byte once. Replies are the same as before, except that `run --head 0 --tail 0` of a command
  with no output no longer reports a line left out, and `log --grep` of an empty log matches nothing.

### Fixed

- `ls --tree`, `events` and the TUI list a terminal created as `NAME/TERMINAL` when no terminal is
  called `NAME`. It was left out of every listing.
- `prune` keeps a dead terminal while anything still runs below it. Pruning a terminal that had ended
  by itself left its sub-agents running where no listing showed them.
- `kill` also ends what runs below a dead terminal further down, and ending the dead terminal `p/q` no
  longer ends the sub-agents of a live terminal `p-q`.

### Known limits

- The completion marks still carry no command id; see 1.18.0.
- A `wait --pattern` looks at output from the moment it starts. What a job prints between two waits is
  found with `log --grep`.

## [1.18.0] - 2026-12-31

For anyone who lets `run` time out and reads the result later: every command has an id you can
see and ask by, so a reply is never matched to a command by its output text. A terminal already
stayed busy until a command's own completion mark arrived; what was missing was a way to say
which command you mean. Everything is additive and the schema stays `pairmux.v1`.

### Added

- **A command now has an id you can see and ask by.** `run` replies carry `cmd_id` (done, running
  and awaiting-input), and `wait --done` replies carry the `cmd_id` of the command they report.
  `E_BUSY` from `run` and `approve` names the command that holds the terminal ("a command is still
  running (cmd 7)", without the command text) and its `next` says `pairmux wait NAME --done --cmd 7`.
  Ids are per terminal and start again at 1 when a terminal is killed and created again under the
  same name.
- **`wait NAME --done --cmd ID` waits for that command.** One that already ended returns its
  recorded exit code and output at once, and does not consume or disturb a different pending
  command. An id the terminal never had is `E_BAD_ARGS`; `--cmd` without `--done` is a usage error.
- **`log NAME --cmd ID` also reports `cmd_id` and `exit_code`.** `exit_code` is present once the
  command's end is recorded (when `run`, `wait --done` or the next `run` reports it). `status` stays `ok`.
- The plain-text status line shows `cmd=N` at its end when a reply has a `cmd_id`.
- `wait --done --cmd ID` answers from the journal only when the record is whole: a command whose end
  was lost, or whose `cmd_end` has no exit code or a usable offset, is `E_BAD_ARGS`.
- Help, the man page, both READMEs, the CLI reference and the embedded skill (pairmux-skills
  0.15.0) have a section "After a timeout: whose output is it?".

### Changed

- The text of `E_BUSY` from `run` is "a command is still running (cmd N)". It was "a command is
  still running"; a script that matched those words keeps working. The reply's `hint` and first
  `next` entry are now `pairmux wait NAME --done --cmd N`; `pairmux peek NAME`, the old hint, is
  the second `next` entry.

### Known limits

- The completion marks carry no command id yet. A command that prints a mark of its own, or runs a
  nested shell that does, can still end early in pairmux's eyes. Putting the id into the marks is
  the next step.

## [1.17.0] - 2026-12-27

A small release, for the time right after an update: one addition to `pairmux doctor`.

### Added

- **`pairmux doctor` says when the running built-in multiplexer is another version** than the
  `pairmux` that asks, as it is after an update until its last terminal is closed.

## [1.16.0] - 2026-12-25

For whoever sits at the keyboard of a coding agent's terminal, human or agent: `Ctrl-b` keeps
working when Claude Code changes the keyboard, and `send --key` has Shift+Tab. The `Ctrl-b` fix
is in the built-in multiplexer, which keeps running the version that started it until about 30
seconds after its last terminal is closed.

### Added

- **`send --key` takes `BTab`, `C-\`, `C-]`, `C-^`, `C-_` and `C-Space`**, on both backends and in
  the MCP server's `keys`. `BTab` is Shift+Tab, which cycles the permission mode in Claude Code;
  `C-\` is the first half of the keys that detach from a shared all-code session. Until now each
  needed the exact bytes through `--hex`. They also work on terminals that were already open
  before the update.

### Fixed

- **`Ctrl-b` keeps working when a program changes the keyboard while you are attached**, on the
  built-in backend. A program that switched xterm's modifyOtherKeys on, as Claude Code does when it
  starts in a terminal it knows, switched it on in your terminal too. `Ctrl-b` then arrived as a
  control sequence that the attach client did not take for its prefix, so there was no way to
  detach, and the shell you came back to was sent another one for `Ctrl-c`. It is now kept from
  your terminal, as the kitty keyboard protocol already was. tmux handles this by itself.
- **Detaching switches off colour-scheme and window-size reports** that a program had switched on
  in your terminal, on the built-in backend.

## [1.15.1] - 2026-12-19

One fix, for WSL1. uv 0.14.0 came out two days before pairmux 1.15.0 and cannot install a wheel
into an empty cache there, so the website installer and `pairmux update` both failed on WSL1 with
it. The acceptance run for 1.15.0 caught this. Nothing changes anywhere else.

### Fixed

- **Installing and updating on WSL1 with uv 0.14.** uv 0.14.0, released on 2026-12-17, fails on
  WSL1 the first time it stores a wheel in an empty cache: WSL1 refuses to rename a directory once
  a file inside it has been hard-linked to somewhere else, and the install stops with
  `failed to rename file ... Permission denied`. `install.sh` and `pairmux update` pass
  `--no-cache`, so every attempt started from an empty cache and every attempt failed. On WSL1
  they now use an empty cache directory of their own, removed afterwards, and try once more when
  the first attempt fails; the second attempt finds the file the first one left and succeeds.
  Nothing changes on other systems, WSL2 included. A failed update left the installed version in
  place, and still does. An installation at 1.15.0 or older cannot update itself on WSL1 with
  uv 0.14: run the installer again.

## [1.15.0] - 2026-12-19

`pairmux doctor` answers two questions it left open: what each agent CLI on this machine will
report to pairmux, and whether the approval policy loads. With `--json` it now lists its checks
one by one, so a script, or another tool, can read a machine's health without parsing a report
written for a person.

### Added

- **`pairmux doctor` says what each agent CLI will report, and whether the approval policy
  loads.** `ask` returns an agent's own final message only when its CLI reports its turns to
  pairmux, which depends on the CLI, its version and the operating system; until now you found
  out by starting a terminal and reading `agent.hooks`, or by wondering why `ask` came back
  `stable` with a screen in `output`. `doctor` now has a row for each of `claude`, `codex` and
  `agy` found on `PATH`: `reports its turns to pairmux`, `reports completed turns only` (an
  older Codex, with the version that reports more), or `does not report turns` with the reason.
  It asks the code `new` uses, so the answer is the one a real start would get; to do so it runs
  `<program> --version` and reads the files `new` reads, writes nothing and starts no agent.
  These rows never make the status `issues`. A further row gives the approval policy's path and
  number of rules, never a rule's text. A policy that cannot be read or parsed is an issue there,
  with the consequence spelled out, instead of being found by the first command it refuses.
- **`pairmux --json doctor` lists its checks one by one.** The JSON answer carried the report as
  one block of text in `output`, written for a person; a script checking forty machines, or a
  tool that shows pairmux's health inside its own report, had to parse that text and broke when
  its wording changed. The answer now also has `checks`: one object per row of the report, in
  the same order, with `name`, `ok`, `detail` and, when there is one, `fix`. `ok: false` is a
  failed check; a `fix` beside `ok: true` is a suggestion. The names are part of the interface
  from here on and a test pins them. What a person reads from `pairmux doctor` is unchanged.

## [1.14.0] - 2026-12-18

One call that returns an agent's real final message. Agent CLIs such as agy and Claude Code end
a turn while a command they started is still running and go on by themselves when it finishes;
`ask` used to return the sentence in between. With `--until` it returns the turn that carries
the answer.

### Added

- **`--until RE` returns the agent's real final message in one call.** Some agent CLIs end a
  turn while a command they started is still running, and start the next turn by themselves
  when it finishes. `ask` and `wait --turn` returned at the first of those ends, with a
  sentence such as "the tests are now running" as the agent's final message, and the caller
  had to notice and wait again. `pairmux ask NAME --file brief.md --until '(?m)^STATUS:'` (and
  `wait --turn --until`, for one terminal, several, or `--all`) returns only a turn whose whole
  final message matches the Go regular expression; a turn that ends without matching is passed
  over, and stays unanswered so a plain `wait --turn` still returns it. The reply carries
  `until: "matched"`. When a turn ends without matching, the screen holds still for the
  turn-quiet window (30 seconds, `PAIRMUX_TURN_QUIET`), and no process the agent started since
  the message is still running, that turn is returned with `until: "unmatched"`: the agent looks
  finished without writing what was asked for. A job that detached itself from the agent is not
  seen; where the process table cannot be read, the still screen alone decides and `next` says
  how to wait longer. `blocked`, `turn-failed`, `pending-approval`, `dead` and `stable` return at
  once as before, and a timeout says how many turn ends were passed over. The MCP tools
  `pairmux_wait` and `pairmux_ask` take the same pattern as `until`.

## [1.13.1] - 2026-12-18

Fixes only. A turn whose end the agent's CLI never reports no longer holds `wait --turn`, `ask`
or a gather until the timeout. Eight defects found while the security pages were written are
fixed, four of them in what pairmux keeps or lets through: the screen of a `--no-log` terminal,
an empty `--bare` environment, export redaction, and the Windows runtime directory. One of the
four is in the built-in server and takes effect once a server started by an older release has
exited.

### Fixed

- **A turn whose end the agent's CLI never reports no longer holds `wait --turn` until its
  timeout.** An agent can go back to its prompt without running its stop hook: Codex does when
  it withholds its final message or reaches its usage limit. `wait --turn`, `ask` and a gather
  then waited out their whole timeout, `ls` kept showing `working`, and `tell` answered
  `E_BUSY`. While a turn is open on a terminal with active hooks, `wait --turn` now also
  watches the screen. When its text has not changed for 30 seconds (`PAIRMUX_TURN_QUIET` sets
  another window) it records `turn_quiet` and returns `status: stable`, with a first `next` line
  saying that this is the screen and not the agent's final message; `ask` puts the screen in
  `output`. The terminal's `agent.state` goes back to `idle`, the next `tell` or `ask` is
  accepted, and in a gather that row settles without stopping the others. If the agent's real
  turn end arrives afterwards and nothing has been sent since, it is recorded and the next
  `wait --turn` returns it.
- **An approved `tell` or `ask` is delivered the way an unheld one is.** `approve` used to type
  the held message as an ordinary send. It now checks again that the agent is not in the middle
  of a turn or stopped at a prompt (the request stays pending if it is), adds the first-message
  brief when the agent has not had it, pastes the message as one paste, and does not press Enter
  if the paste did not appear in an input box, saying so in its reply and in the decision note.
- **A refused `new` no longer discards history.** Reusing a dead terminal's name archived its
  directory and reclaimed its pane before the launch was checked against the approval policy, so
  a launch the policy refused still replaced the previous `.prev` archive. The policy is now
  checked first and a refused launch touches nothing.
- **`prune` looks inside an orphaned child layer before removing it.** A layer was judged as one
  directory, so a journal nested in it that was newer than `--older-than`, or still locked by a
  process settling its events, went with the rest. The layer is now kept unless everything in
  it can go.

### Security

- **`peek --diff` no longer keeps the screen of a `--no-log` terminal.** `--diff` saves the
  screen as the baseline for the next comparison, which contradicted `--no-log`. On such a
  terminal it now returns the live screen, as `--screen` does, and writes nothing.
- **An empty `--bare --env-stdin` now means an empty environment on the built-in backend.** On
  macOS and Linux the program inherited the built-in server's environment instead. The fix is in
  the server, which keeps running across an upgrade: it takes effect once the server has
  restarted, which it does by itself 30 seconds after its last terminal closes.
- **Export redaction masks the answer whatever groups `PAIRMUX_SECRET_PROMPT_RE` has.** With a
  capturing group in the pattern, `export` masked the text that group matched and left the
  answer to the prompt in the export.
- **On Windows an existing runtime directory is checked for who may access it, not only for who
  owns it.** pairmux creates the directory private to the current user, but accepted an existing
  one on ownership alone. It now refuses a directory whose access list admits anyone other than
  the current user, `SYSTEM` and the Administrators group, as it refuses a group- or
  world-accessible directory elsewhere. Anyone who can reach the socket in that directory can
  type into every terminal.

## [1.13.0] - 2026-12-18

One call now briefs several agents and gathers every answer: `tell a,b`, `ask a,b` and
`wait a,b --turn --all`. The approval policy holds more of what can submit a command, and a
decision is on record before anything is typed. This release is built with Go 1.26.12; releases
through 1.12.0 used a Go line that has left security support, so upgrade. From this release,
archives, RPMs, `checksums.txt` and the PyPI wheels carry build provenance that
`gh attestation verify` can check.

### Added

- **Brief several workers and gather their answers.** `pairmux tell a,b --file brief.md`
  reports each delivery. `pairmux ask a,b "What did we miss?"` sends the same question
  to both and waits for their answers. `wait a,b --turn --all` collects turns in name order,
  including answers already in. A permission prompt, pending approval, failed turn or dead pane
  ends the wait early.
  On those outcomes or a timeout, `results` keeps the answers and `next` waits only for the
  remaining workers. Shells support `--done --all`. The MCP tools accept the same lists.

- **Go vulnerability scans and release attestations.** CI checks all six release targets
  with `govulncheck` on pull requests, pushes to `main` and a weekly schedule. From this
  release, use `gh attestation verify` to check the origin of an archive, RPM,
  `checksums.txt` or PyPI wheel before installing.

- **Traditional Chinese documentation for Taiwan.** Choose 繁體中文 in the site navigation
  for the introduction, concepts, security, compatibility, skills, integrations and all guides.
  The CLI reference, changelog and APT migration page remain in English.

- **Security, administration and compatibility guides.** The docs explain who can control a
  terminal, what pairmux keeps on disk and how to pin and upgrade a build behind a proxy.
  The compatibility tables cover release platforms and agent hooks. `SECURITY.md` explains
  how to report a vulnerability privately.

### Changed

- **Held sends show what approval will type.** Listings show the input, keys and whether it
  submits. Exports apply the same redaction to authorization markers and decision notes.
- **Release acceptance requires an explicit tag.** The workflow no longer preselects `v0.6.0`.

### Fixed

- **Restarting the built-in server preserves the previous crash log.** The last 1 MiB is saved
  as `.log.1`. On Unix a new server reconnects its log if the previous server removed it.
  If archiving fails, startup continues and keeps the newest 2 MiB of logs larger than 4 MiB.
  `pairmux doctor` shows the current and previous log paths when they exist.
- **Notes stay visible when the clock repeats or moves backwards.** `wait --human` now
  finds an approval decision or delivery warning recorded just after an action, even
  when both share a timestamp. `peek`, `ls` and the TUI use the same journal order.
- **A partially delivered approval cannot be approved again.** If a write may have reached the
  terminal, pairmux leaves the request cleared and warns the person and the waiting agent to
  inspect the screen. Denial and withdrawal wake the agent only after the request is cleared.
- **Journal failures are visible to the caller.** `tell` and `ask` withhold Enter if the paste
  cannot be recorded. For input already sent, finished commands and killed terminals, `next`
  warns about the missing record so the caller can avoid repeating the action. In a batch,
  each terminal keeps its own error or warning in `results`.

### Security

- **Built with Go 1.26.** Go 1.25 stopped receiving security fixes, and the first scan found
  standard-library advisories in `net/http`, `crypto/x509` and `mime/multipart` that are
  fixed only in Go 1.26. In pairmux they are reachable from the code that sends push and
  webhook notifications. Releases through 1.12.0 were built with Go 1.25; upgrade to the
  next release. Building from source now needs Go 1.26.12 or newer. macOS 12 remains supported.
- **An approval must be recorded before pairmux types anything.** If the journal cannot record
  a decision, `approve` and `deny` return `E_INTERNAL` and leave the request pending.
- **The approval policy checks printable lines in `send --hex`.** A rule can hold or refuse the
  entire call, including a command submitted with CR or LF. Approval sends the original bytes.
  The check handles common escape sequences, line resets and deletions. It helps cooperating
  agents avoid mistakes. It is not a sandbox. An agent can still split a command across calls.
- **Approval previews show invisible Unicode formatting as escapes.** The dialog flags a
  shortened preview and keeps the rule, reason, submit status and decision keys in view.
- **A pending approval blocks Enter and submit keys.** Other named keys such as `C-c` still work.
- **The built-in server creates its Unix socket with private permissions.** Startup fails if
  pairmux cannot set mode 0600.

## [1.12.0] - 2026-12-17

Agents driving other coding agents get a channel that works: `ask` sends a message to the agent in
a terminal and returns the agent's own final message, with the turn's end reported by the agent's
CLI rather than guessed from the screen. A person who attaches to a terminal is shown how to get
help: `Ctrl-b ?` lists the keys.

### Added

- **`pairmux ask <name> <text...>` and `pairmux tell <name> <text...>`.** `tell` delivers a message
  to the coding agent in a terminal so that it arrives: as one bracketed paste, with Enter pressed
  only once the screen shows the text (or the CLI's `[Pasted …]` placeholder) in an input box. It
  answers `delivered` (the agent's CLI confirmed the turn started), `sent`, or `pasted` when the
  text never showed — a dialog is in the way — and Enter was therefore not pressed. `ask` is `tell`
  followed by `wait --turn`: one call that returns the agent's final message as `output`.
  `--file F` (`-` for stdin) reads a long message from a file. The first message to a terminal
  begins with one paragraph telling the agent which pairmux terminal it is in and to start its
  final message with `DONE`, `BLOCKED` or `QUESTION` (`--no-brief` omits it). A message for an
  agent that is mid-turn or stopped at a permission prompt is refused with `E_BUSY` — there the
  text would be taken as the answer to the prompt — unless `--steer` sends it on purpose. A
  message of a few letters (`ok`, `1`) counts as shown only at the end of a new line, the way an
  input box shows it: a clock that moved on a dialog's screen is not it. Why not
  `send --text S --enter`: measured against the current CLIs, Codex never submits text typed that
  way and Claude Code swallows the Enter after long or multi-line text.
- **`wait --turn` waits for an agent's turn to end.** It returns `turn-end` with the final message
  and `duration_ms`, `turn-failed`, or `blocked` with the prompt's text when the agent stopped to
  ask for permission. The latest turn that ended since the driver's last input returns at once;
  when the agent has gone on into another turn by itself, the wait is for that one, and `next`
  says how many earlier turns ended. Given several terminals it returns the first to finish and
  names the rest in `next`. A long message is cut in the middle and `truncated.get_full` names
  the file that holds all of it. On a terminal without hooks it falls back to the screen holding
  still for two seconds, and says so.
- **`new` gives a coding agent's CLI hooks for that one run.** The command recognises `claude`,
  `codex` and `agy` after `--` or in a simple `--cmd` line, including behind `alc`, `env`,
  `exec` and `NAME=value`. Claude Code 2.1.76 or newer loads a plugin from the terminal's
  state directory through `--plugin-dir`. The caller's `--settings` and other `--plugin-dir`
  flags stay in place, so a host can update its settings file while the session runs. A
  permission prompt is reported as Claude Code draws it (its `PermissionRequest` hook, about
  six seconds ahead of its notification) with the tool and the command or file it asks for.
  On Unix, a directly launched Codex 0.177.3+ reports turn starts, permission prompts,
  resumption, turn ends and interrupts. For that run, pairmux marks only its own five
  hooks as reviewed and writes nothing to `config.toml`. It keeps
  `-c notify=…` as a fallback, chains the user's configured `notify` program and records each
  turn end once. For agy, pairmux adds a `statusLine` command stacked on the default.
  The hooks run `pairmux hook <tool> <event>`, which
  records `turn_start`, `turn_end` and `turn_blocked` events on the terminal and keeps each final
  message in `<terminal dir>/turns/`. Nothing is written outside the terminal's state directory,
  and the user's own hooks keep running. The reply carries
  `"agent":{"tool":…,"hooks":"active"|"none"}`; `ls` shows `[claude working]`, `[codex idle]`,
  `[agy blocked]` and its JSON rows carry `agent.state`; `peek --json` carries the same `agent`
  object, for a host that polls one terminal. `watch` shows the same label at the end of a row
  and flags an agent stopped at a permission prompt with `!!`. `--no-agent-hooks` and
  `PAIRMUX_AGENT_HOOKS=0` start the program exactly as given. So does `--bare` by default.
  With `--bare --agent-hooks`, pairmux only adds flags. It never replaces or rewrites a host
  argument, touches the files those arguments name or adds environment variables. A bare
  agy launch with its own `--settings` therefore gets no hooks. With `--no-log`, hooks
  record turn events without the agent's words.
- **MCP: `pairmux_ask`, and `turn` on `pairmux_wait`.** `pairmux_ask` takes `terminal`, `message`,
  `wait` (false returns once the message is delivered), `steer` and `timeout`.
- **`mux.Paster`.** Both backends can paste text as a bracketed paste when, and only when, the
  program in the pane asked for bracketed paste: the built-in server through a new `send-paste`
  operation, tmux through `paste-buffer -p` after reading `#{bracket_paste_flag}`. A tmux before
  3.7 has no such format: there `paste-buffer -p` still adds the markers only for a program that
  asked, and `tell` looks for the text on the screen before pressing Enter either way. An older
  built-in server types the text as before.
- **`pairmux attach` shows how to get help and detach.** On the built-in backend the hint
  disappears after four seconds or on the first key. Press `Ctrl-b ?` for help, `Ctrl-b n` to
  leave a note, `Ctrl-b s` for the session manager, or `Ctrl-b r` to redraw. These keys also
  work with `--ignore-size`. On tmux the status line shows the configured prefix. If prefix
  `?` still lists the stock bindings, it opens a pairmux menu with `N` for a note and `?`
  for the full key list. The note item needs tmux 3.3 or newer: its popup runs `pairmux note`
  directly, never through a shell, for the terminal pairmux recorded on the pane (not the
  window's name, which a program can change). `PAIRMUX_ATTACH_HINT=0` disables the initial
  hint and removes the tmux menu. `--quiet` adds neither and omits the manager shortcut; on
  tmux, where every attached client shares the status line and the key table, it leaves what
  another attach set up. `--stream` stays unchanged.
- **The built-in attach client reads whole keys.** A key that closes the key list, the help
  or a message is consumed entire — an arrow key, a mouse report, a multi-byte character or
  a whole bracketed paste, also when it arrives in pieces — so no part of it reaches the
  program. Mouse reporting is off while a layer is open. In the note editor an Escape
  followed at once by another byte (Option-Backspace) is a key with no text, not a cancel,
  and the text that arrives right behind the Enter that saves a note (the rest of a
  multi-line paste on a terminal without bracketed paste) is dropped rather than typed into
  the program. A bracketed paste whose end never arrives stops shielding `Ctrl-b` after
  five seconds.
- **`pairmux note NAME` prompts for one line when stdin and stdout are terminals.** An empty
  line cancels. Scripts can still pass the message on the command line.

### Changed

- **Next steps for a terminal that runs a coding agent point at `ask`.** `peek` and `wait` used to
  suggest `pairmux send <name> --text ... --enter` there.

### Known limits

- Older Codex versions, Windows, launches through `alc`, an unknown version or caller-supplied
  `-c hooks.*` settings leave Codex with `notify` alone. It reports only completed turns.
  `tell` treats it as busy after a message while the screen keeps moving. On `timeout`, use
  `peek --screen` to check for prompts. Even with native hooks, Codex's own question dialog
  can go unreported. Pressing Esc during a turn or refusing a permission request with native
  hooks ends the turn with `turn-failed` and an interruption notice.
- If a future Codex shows **Hooks need review** under pairmux, choose **Continue without trusting**.
  Turn ends still arrive through `notify`. Set `PAIRMUX_CODEX_HOOKS=notify` for subsequent
  launches to skip native hooks.
- A Claude Code permission request that a human refuses in the pane ends the turn without an
  event: the terminal stays `blocked` until the next message (`tell --steer`).
- Claude Code does not say which tool call a permission prompt belongs to. When it runs several
  at once, another one finishing is taken as the prompt having been answered.
- On Windows only Codex gets turn reporting (`new -- codex`). The hook commands pairmux
  writes for Claude Code and agy require `sh`.
- A terminal keeps the final messages of its latest 200 turns as files; an older turn keeps the
  first 400 bytes in its event.
- Terminals created by `alc` are `--bare`, so they have no hooks until `alc` passes
  `--agent-hooks`.

## [1.11.0] - 2026-12-09

pairmux 1.11.0 is for agents that drive another coding agent's terminal UI. `new --size` now works
on tmux too, so a Claude Code or Codex started with `--size 160x200` keeps a whole recent exchange
on its screen, and `peek --screen` folds the long empty stretch such a screen has into one
`… N blank rows …` line. `send --key WheelUp`/`WheelDown` scroll a full-screen program back to
turns that scrolled off, and `peek --screen` says how when it looks at an alternate screen.

### Added

- **`new --size COLSxROWS` works on tmux.** It was refused there with `E_BAD_ARGS`; it now has the
  built-in backend's meaning on both: the program starts at that size and the terminal returns to it
  whenever nobody attached is sizing it. On tmux the window is resized before the program is let
  start (so its first look sees the size) and let follow its clients again, the size is recorded in
  the window option `@pairmux_size`, and a `client-detached` hook on the session restores it once no
  client is left — after `Ctrl-b d` and after a client whose process was killed. Each sized window
  has its own hook entry, `client-detached[1000+N]` for window `@N`, which `kill` removes; entries
  of windows that ended on their own are dropped when the next sized terminal is created. A TUI
  preview fit that ends returns such a window to its own size, not to the size it had when the fit
  began. Meant above all for driving another coding agent: `pairmux new --name worker --size
  160x200 -- claude` keeps a whole recent exchange on its alternate screen, which has no scrollback.
- **`send --key WheelUp` / `--key WheelDown` scroll a program with the mouse wheel.** One notch at
  the centre of the screen per key, repeatable and in order with the other keys, encoded the way
  the program asked for mouse reports: SGR (1006), URXVT (1015), UTF-8 (1005) or X10, whose
  coordinates past 223 are clamped (still inside the screen). This is how a coding agent's terminal
  UI shows turns that scrolled off. A program that has not enabled mouse reporting would read the
  event as typed text, so the send fails with `E_BAD_ARGS`, sends nothing, and points at
  `--key PPage`/`NPage`. A built-in server started by an older pairmux does not report the
  encoding, so SGR is assumed; one too old to report the screen at all fails with `E_TMUX`.
  `mux.ScreenInfo` gains `MouseEncoding` (the built-in server's `screen` reply carries it).
- **`peek --screen` tells how to see older output of a full-screen program.** When the program is on
  the alternate screen, which keeps no scrollback, `next` gains one line: `pairmux send NAME --key
  WheelUp` (or `--key PPage` without mouse reporting), then `peek --screen` again; `WheelDown`,
  `NPage` or typing returns to the bottom.

### Changed

- **`peek --screen` folds long runs of blank rows.** Each run of 6 or more blank (empty or
  whitespace-only) rows, leading ones included, is replaced by one line `… N blank rows …`, in the
  text and in JSON `output` alike. A coding agent's UI on a tall screen pins its input box to the
  bottom, which left a hundred empty rows between the conversation and the box. Trailing blank rows
  are still dropped; `peek --diff` is unchanged and keeps its row numbers.
- **The embedded skill teaches tall terminals for other agents.** `skills/pairmux/` is synced from
  pairmux-skills: start an agent CLI with `--size 160x200`, read whole turns with `peek --screen`,
  and scroll back with `send --key WheelUp` (or `PPage`).

## [1.10.0] - 2026-12-02

pairmux 1.10.0 is for programs that embed pairmux and process what a terminal prints.
`attach --stream` receives a program's output as a stream — its bytes, less the queries and modes
every attach filters — and never a redraw of the screen in their place, so a filter that matches
contiguous bytes, such as a secret scrubber in front of a shared page, sees what a terminal of its
own would. `new --hold-output` keeps a program's output back
until such a client attaches, so it can receive the output from the first byte, and `new`, `peek`
and `ls` report `held` until then. The built-in multiplexer now closes a terminal's files before it
reports the terminal gone, and on Windows `kill --all --server` no longer reports a lock file
removed that is still there.

### Added

- **`pairmux attach --stream` receives a program's output as a stream, never a redraw in its
  place.** It is for a program that wraps `attach` and processes what it receives, such as a filter
  that masks secrets by matching contiguous bytes before the output reaches a page others can see.
  An ordinary built-in attach is sent a rendering of the screen, drawn row by row, when it attaches,
  on every resize, when it falls more than 4 MiB behind, and when the program switches to or from
  the alternate screen or resets the terminal; in such a rendering a long line that wrapped is no
  longer contiguous, and after a resize rows are cut or padded. A stream client is never redrawn: on
  a resize the program is told (`SIGWINCH`) and repaints if it wants to; alternate screen switches
  (`?47`, `?1047`, `?1049`) and `ESC c` reach the client as the program wrote them; and when more
  than 4 MiB is queued for it the terminal stops reading the program's output until it catches up
  or leaves, so nothing is dropped — the program blocks once the operating system's buffer is full,
  while `peek`, `send`, `kill`, other attaches and `kill --all --server` keep working. The one
  rendering it is ever sent is a synchronisation frame when it attaches to a terminal that has
  already printed something (`ESC[?1049h` first if the program is on the alternate screen); attached
  before any output, its stream begins with the program's first byte. The output still passes the
  attach filter: terminal queries are answered by the server and removed, and the kitty keyboard
  protocol, Win32 input mode and `DECCOLM` are removed. On Windows the program's output is ConPTY's
  rendering of the console before pairmux sees it, so a wrapped line may already be split there.
  The attach sizes the terminal like an ordinary one and counts as attached; it writes nothing to
  the terminal but the program's output (no alternate screen of its own), has no prefix key (every
  key, `Ctrl-b` included, goes to the program), implies `--quiet`, and ends when the program exits
  or `attach` receives `SIGINT`, `SIGTERM` or `SIGHUP`. It cannot be combined with `--ignore-size`.
  Built-in backend only: on tmux it fails with `E_BAD_ARGS`, and a built-in server started by an
  older pairmux refuses it (`E_TMUX`) rather than attaching an ordinary client. Library users get it
  as `mux.StreamAttacher`.
- **`pairmux new --hold-output` holds a program's output until a client attaches.** The program
  starts at once and receives input, but nothing it prints reaches the journal, the screen or any
  client until the first attach that sizes the terminal (`attach` or `attach --stream`, not
  `--ignore-size`), or until the program exits; then everything is processed in order, with the
  attaching client already registered, so `attach --stream` gets the program's output from its first
  byte with no synchronisation frame. The server keeps up to 4 MiB of held output; past that, and
  once the operating system's buffer is full too, the program blocks on its writes. Terminal queries
  are answered only once the hold ends, so a program that waits for an answer waits for the attach;
  on Windows this includes queries ConPTY itself may send as the console starts, which can delay the
  program's startup until a client attaches. `kill` works on a held terminal.
  Program terminals only (`--cmd`, or a program after `--`; it combines with `--size`,
  `--env-stdin`, `--bare` and `--no-log`): an interactive shell's `new` waits for its first prompt in
  its output, so there `--hold-output` fails with `E_BAD_ARGS`. Built-in backend only: on tmux it
  fails with `E_BAD_ARGS` and creates nothing, and an older built-in server refuses it (`E_TMUX`).
  While the output is held, `new`, `peek` and each `ls` row carry `"held": true` (`held` and
  `[held]` in the text forms); the field is omitted otherwise and never returns. Once a reply no
  longer says `held`, the hold has been released, and if a sizing client released it, that client
  was registered first and receives the program's output from its first byte — so a host that starts
  `attach --stream` can poll `peek --json` instead of waiting a fixed time. `held` is also dropped when
  the program exits or the terminal is killed, which leaves it dead or about to be (see `status`). An
  older built-in server never reports `held`; it also refuses `--hold-output`, so the two cannot be
  confused.

### Fixed

- **On Windows, `kill --all --server` could return with the server's lock file still there.** The
  built-in server's stop (also used for nested layers and by `doctor`) deleted the endpoint's
  socket, lock and log files and ignored a failed delete, which on Windows happens whenever another
  process has the file open at that instant — a client checking whether a server runs, a second
  `kill`. The command then reported the server stopped with `no process, socket, lock or log left`
  while the `.lock` (or, less likely, the `.sock` or `.log`) stayed in the runtime directory. The
  server itself was gone, and a leftover file was harmless: the next `new` on the endpoint starts a
  server that takes the lock file over and replaces a stale socket, and no command reads a leftover
  file as a running server. A failed delete is now retried until the stop's deadline (about 10
  seconds); a file that is still held open then is reported in `next` — the command still succeeds,
  since the server is stopped — instead of being claimed removed. macOS and Linux were not affected.
  A server that exits on its own (idle for 30 seconds) can still leave such a file on Windows; the
  next `kill --all --server` on the endpoint removes it.
- **The built-in multiplexer closes a terminal's files before reporting it gone.** When a program
  ended on its own, the server took its terminal off the list, and told attached clients it had
  exited, before closing the terminal's `raw.log` and `raw.timing`. A command or embedding program
  that saw the terminal gone and at once deleted or moved its directory could fail on Windows, which
  refuses to remove a file that is still open; on macOS and Linux the files were only closed a moment
  later. The window was narrow — the server closed the files right after — and `kill` was not
  affected, since it already waited for them to close. The order dates from 1.0.0; it was found
  while investigating a Windows CI failure of a test added for this release. The files are now closed
  first, then the exit message is sent, then the terminal leaves the list.

## [1.9.0] - 2026-12-02

pairmux 1.9.0 is for programs that embed pairmux. `new -- <program> [args...]` starts a program
terminal with an exact argv and no shell in between, and `--size`, `--env-stdin`, `--bare` and
`--no-log` give it a size, an environment and a logging choice of its own; `new`, `peek` and `ls`
report its pid and size while it runs and its exit status once it has ended. `attach --ignore-size`
watches a terminal from a second window without resizing it, and `attach --quiet` leaves the
outcome to the program that wraps `attach`. `send --hex` delivers exact bytes, and
`kill --all --server` stops an endpoint's server and returns once it is gone.

### Added

- **`pairmux new -- <program> [args...]` starts a program terminal with an exact argv.** Everything
  after `--` is the program's argv, started with no shell in between, so arguments arrive byte for
  byte — spaces, quotes, empty strings, non-ASCII, and words such as `--json` that pairmux would
  otherwise take as its own (`--cmd "..."` still runs a command line through `/bin/sh -lc`, or the
  terminal's shell on Windows). It is a program terminal like `--cmd`: `run` refuses it, and an
  approval policy matches the argv as one shell-quoted command line. A program that cannot be found
  in the `PATH` of its own environment, or is not executable, fails `new` with `E_BAD_ARGS` instead of
  leaving a dead terminal behind; a relative path such as `./tool` is resolved against `--cwd`.
- **`new --size COLSxROWS` gives a terminal a size of its own.** The program's first look at its
  terminal sees that size, and the terminal returns to it, instead of 220x50, when the last human
  detaches or a TUI preview's fit ends. Built-in backend only: tmux sizes every window of its session
  from the client that attached last, so on tmux `--size` fails with `E_BAD_ARGS` and creates
  nothing.
- **`new --env-stdin` hands a program its environment on stdin.** The program's base environment is
  read as NUL-separated `KEY=VALUE` records instead of inherited from the command, so a program that
  embeds pairmux can pass secrets without putting them in argv, in a file of its own, or in
  pairmux's environment. A name may begin with `=`, as Windows' hidden per-drive variables
  (`=C:=C:\...`) do, so a host can pass its whole environment; it runs to the next `=`, as in Go's
  own handling. Malformed records and a terminal on stdin are refused, and errors name a record's
  position, never its content; nothing from stdin is logged or written to the terminal's metadata or
  events.
- **`new --bare` keeps pairmux's own variables out of a program's environment.** No `PAIRMUX_*`,
  `PAIRMUX_BUILTIN_PANE`, `TERM`, `TMUX` or `TMUX_PANE` is added, and nothing in the base
  environment is removed: the program is not told it runs in a pairmux terminal, so a pairmux it
  starts behaves as its environment says rather than opening a layer below the terminal. With
  `--env-stdin`, the environment is exactly the records on stdin.
- **`new --no-log` keeps no output history.** Nothing the program prints is written to disk (`raw.log`
  stays empty, no `raw.timing`), for privacy and for long-lived full-screen programs whose redraws
  would otherwise grow the journal without bound. `attach`, `send`, `peek --screen`, `wait --stable`,
  `kill` and `ls` work as before; `peek` and `log` return no output with a `next` that says why, and
  `wait --pattern`/`--idle` and `export` refuse with `E_BAD_ARGS`. `meta.json` records `no_log`.
- **Terminals report their program's pid and size, and how it ended.** `new`, `peek --json` and
  `ls --json` rows carry `pid` (the program started from the argv, which a host can signal) with
  `cols` and `rows` while it runs, and `exit` — `{"code":N}`, or `{"signal":"HUP"}` when a signal
  killed it — once it has ended; the text forms show `pid=… size=…` and `exit=N` or `signal=NAME`.
  The built-in server writes the record into the terminal's state directory (`exit.json`) the moment
  the program ends and before listing it dead, so a client polling `peek` never sees a dead terminal
  without its exit, and the record outlives the server. A terminal ended by `pairmux kill` records
  none. On tmux, `exit` is not reported: tmux removes a pane whose program exits, and its status with
  it (deviation `exit-record`).
- **`pairmux attach --ignore-size` watches a terminal without resizing it.** An attached human's
  terminal decides the pane's size (the most recent attach or resize wins), so watching from a
  second, smaller window shrank the terminal for whoever was working in it, or for the agent. With
  `--ignore-size`, attaching, resizing that window and detaching never resize the terminal; the
  window shows its screen anchored at the top-left, clipped to the corner when the window is smaller
  and padded when it is larger, and typing and `Ctrl-b d` work as before. The terminal keeps the
  size it has with nobody sizing it: when the last sizing client detaches while such a window stays,
  it returns to its own size (`new --size`, 220x50 by default) and the window is redrawn. On the
  built-in backend the server renders the screen for each such window instead of relaying the
  program's output, which is drawn for another size: only the rows that changed, at most about 60
  updates a second, in synchronized-update brackets, with the cursor hidden while it is outside the
  window and the program's key, paste, mouse and focus modes set in it. The bell, OSC 52 clipboard
  writes, hyperlink targets and images are not passed to it. A sizing client's stream is unchanged.
  It is a new protocol operation, so a built-in server started by an older pairmux refuses it
  (`E_TMUX`) instead of attaching with the size. On tmux it is `attach-session -f ignore-size`,
  where tmux still sizes the window from such clients when no other client is attached.
- **`pairmux attach --quiet` prints nothing when the attach ends.** No `[detached from …]` line and
  no exit message, for a program that wraps `attach` and reports the outcome itself; the terminal is
  restored as before. On tmux, tmux's own `[detached …]` line is discarded too (tmux then runs as a
  child process with its standard output discarded, instead of replacing pairmux).
- **`pairmux send --hex` delivers exact bytes.** Every argument after `--hex` up to the next flag is
  an even-length hex string, and the bytes are sent concatenated, with no key names, no newline
  translation (also on Windows) and no UTF-8 requirement: `--hex 02 3a` types the attach prefix key
  and a colon, `--hex ff` a lone `0xff`. It cannot be combined with `--text`, `--key` or `--enter`,
  and an argument that is not hex is an `E_BAD_ARGS` error naming it. Like `--key`, it is not matched
  against the approval policy. The tmux backend uses `send-keys -H` up to 512 bytes and the raw paste
  used for long `--text` above that; the built-in backend has a new protocol operation, which an
  older running server answers with `E_TMUX`. The MCP `pairmux_send` tool takes the bytes as a `hex`
  string.
- **`pairmux kill --all --server` also stops the endpoint's server.** It kills every terminal as
  `kill --all` does (journals kept), then stops the endpoint's multiplexer server and returns once it
  is gone, so a program that gives each session a private `--socket` can tear it down
  deterministically: on the built-in backend the server process has exited and its socket, lock and
  log files are removed when the command returns, instead of about 30 seconds later when an idle
  server exits. The envelope adds `server`: `stopped`, or `not_running` when there was none, which
  is a success, so a second call is harmless. `--server` is valid only with `--all`. On tmux a
  server that holds windows pairmux does not manage (a window a human opened, another session) is
  not stopped: the command fails with `E_BUSY`, naming them, and kills nothing. Nested layers are
  torn down as by `kill --all`. The built-in backend's server stop (also used by `kill` for nested
  layers and by `doctor`) now waits for the server to exit, at most a few seconds, and removes the
  files of a server that died. The MCP `pairmux_kill` tool takes `server` alongside `all`.

### Changed

- **The built-in server answers requests already accepted before it exits.** A server shutting down
  now waits up to a second for requests it has accepted to be answered ("shutting down", which
  clients read as no server) instead of exiting mid-reply, so a client polling across its exit sees
  an answer it understands rather than a broken connection.

### Fixed

- **A busy built-in server is no longer taken for an absent one.** A Unix socket whose accept
  backlog is full refuses new connections. On macOS (default backlog 128) the refusal is
  `ECONNREFUSED`, which a client read as "no server running", so every terminal of a live server
  could be reported dead; on Linux it is `EAGAIN`, and the command failed with a connection error.
  While the endpoint's lock shows a server is alive, a refused connection is now retried for up to
  two seconds; a socket left by a server that died is still reported absent at once.
- **On tmux, a program terminal whose program exits at once is reported dead.** `new --cmd` named
  the pane after releasing the program, so a program that exited at once made `new` fail with "no
  such pane". `new` now names the pane while the start gate still holds the program, and the
  terminal is reported dead instead.

## [1.8.0] - 2026-12-01

pairmux 1.8.0 adds `pairmux setup`, which connects the coding agents on a machine in one step, and
an opt-in approval policy that holds chosen commands until a person approves or denies them.
`wait --notify` now also pushes to off-desk targets (ntfy, Slack, Discord, Telegram, Bark, webhooks
or a command), so a person away from the desk is told. For an agent driving another agent's
terminal UI, `wait --stable` waits for the screen to settle and `peek --diff` returns only the rows
that changed; `pairmux export` turns a terminal's journal into a redacted asciicast or HTML replay,
and a new guide covers resuming a fleet after the coding agent stops mid-task.

### Added

- **The README opens with a recording of the handoff.** An agent's `pairmux run` stops at a
  password prompt (`awaiting-input`), it hands off with `wait --human --notify`, a human runs
  `pairmux attach` on the same terminal and types the password, and the agent's wait returns and it
  carries on. It replaces the static banner at the top of both READMEs (the banner images stay in
  `assets/promo/`). The commands and output are real; only the deploy script is a stand-in, because
  there is no staging host. `assets/demo/record.sh` records it again: pairmux records a two-pane
  tmux screen in a built-in terminal, `pairmux export --cast` writes `assets/demo/handoff.cast`, and
  agg renders `assets/demo/handoff.gif`. It needs Go, tmux and agg, and runs with a throwaway home
  directory, its own pairmux servers and a neutral prompt.
- **`wait --stable MS` waits for a full-screen program's screen to stop changing.** An agent
  driving another agent's terminal UI could not tell when it had settled: the program repaints
  identical frames, moves the cursor and refreshes its status line, so `wait --idle` (byte-stream
  quiet) may never fire, and `--pattern` matches redrawn frames as readily as new ones. `--stable`
  samples the rendered screen (the same capture as `peek --screen`) every `MS/5`, clamped to
  200-500 ms and jittered, and returns `stable` once its text has been identical for `MS`. Any
  character change counts, so a spinner or timer keeps it waiting, which is usually the signal
  wanted; cursor position, cursor visibility and colour never count. Rows that change while the
  program is idle are excluded explicitly with `--ignore-rows` (`-1`, `1..2,-3..-1`) or `--ignore
  RE`; nothing guesses which rows are volatile. It composes with the other conditions, works on
  several terminals at once and on both backends, and a timeout's retry hint keeps it and its
  masks. Before returning `stable` it confirms the pane is still alive, and reports `dead`
  otherwise. It does not sample while a command on the terminal is pending approval, or while a
  `--human` wait follows an approved run, so neither ends the wait as `stable`. One sample is one `capture-pane` process on tmux (about 5 ms on the machine it was
  measured on) and one server request on the built-in backend. The hint for a quiet full-screen
  program now suggests `--stable` instead of `--pattern RE`. MCP: `stable_ms`, `ignore_rows`,
  `ignore` on `pairmux_wait`.
- **`peek --diff` returns only the screen rows that changed since you last looked.** Each caller's
  previous look at a terminal is kept in the terminal's state directory (`peek/`, mode 0600 on Unix, at
  most 16 callers and 256 KiB each, removed by `kill` and `prune`), and the reply is the changed
  rows as numbered `N|text` lines under a one-line summary of how many rows did not change. A
  scroll is detected and reported as one (`scrolled up 3 (rows 2-4 = previous rows 5-7)`) instead
  of as every row changing; only rows whose text is unique on both screens count as evidence, so
  repeated rows such as vi's `~` filler never read as motion. The first look, a resized or cleared screen, a screen more than two
  thirds new, and a previous look that is older than 30 minutes, of an earlier terminal with the
  same name, or unreadable return the full screen and say why. The caller is `--as ID`, else
  `PAIRMUX_PEEK_AS` (which `mcp serve` sets once per server process), else the pairmux terminal the
  caller runs in, else `default`, so one agent's look does not consume another's diff. MCP:
  `diff` and `as` on `pairmux_peek`.

- **An opt-in approval policy holds chosen commands for a person to decide on.** A file of rules
  (`policy` in the pairmux config directory — `~/.config/pairmux/`, `$XDG_CONFIG_HOME/pairmux/`,
  `%AppData%\pairmux\` on Windows — or `$PAIRMUX_POLICY`) is matched against the command given to `run`
  and the text given to `send --text`. An `ask` match types nothing: the reply has status
  `pending-approval` and an additive `approval` object (command, rule, reason, file:line, requester),
  and its `next` tells the agent to block with `wait <name> --human --notify` and not to retry or
  reroute. A person then runs `pairmux approve <name>`, which types the command exactly as `run`
  would have, or `pairmux deny <name> [reason]`, which leaves the reason as a note. The waiting
  agent wakes with `denied`, or follows an approved run to completion and gets `done` with its exit
  code and output. Like `running`, `pending-approval` exits 0 with `ok: true`, so a script tests
  `status`, not the exit code. A `deny` rule refuses with the new error code `E_POLICY`, and an `allow` rule
  must match the whole command. The first matching rule wins. `pairmux policy` shows the file,
  `policy check "<cmd>"` tests a command without running it, and `policy init` writes starter rules
  for force pushes, recursive deletes of roots, home, `$TMPDIR` or absolute paths (not relative targets such
  as `node_modules`, and not a lone `rm` whose every target lies below `/tmp/`, `/private/tmp/`,
  `/var/tmp/` or `$TMPDIR/`, while `/tmp`, `/tmp/*`, `/tmp/../etc` and chained commands stay held), `kubectl apply/delete`, `terraform apply/destroy`, `DROP`/`TRUNCATE`,
  `curl … | sh`, `dd` to disk devices, `mkfs` and `chmod -R 777`. Without a policy file nothing
  changes. A policy file that cannot be read or parsed makes every `run` and `send --text` fail with
  `E_POLICY` until it is fixed.
  - Pending requests show on `ls` rows (`approval`), in `watch` (`??`), in the TUI (⚑, and `y`
    opens a dialog with the exact command and rule: `y` approves, `n` denies with a reason), and in
    `events` (`approval` among `changes`; `--status pending-approval`). While a request is pending,
    other `run` and `send --text` calls on that terminal fail with `E_BUSY`. `kill` drops the request.
    `new --cmd` with a matching command is refused, because it cannot be held. There is no expiry;
    `ls`, `watch` and the TUI show each request's age ("requested 12m ago"), and `approve` on a
    request older than an hour says how old it was.
  - An agent may `deny` its own request to withdraw it. A deny from an agent context is recorded
    and reported as `withdrawn` (in its reply, the journal, and the waiting agent's `wait`), never
    as a human's `denied`.
  - `approve` refuses with the new error code `E_HUMAN_ONLY` inside any pairmux terminal, in an
    agent's tool shell (`CLAUDECODE`, `CODEX_SANDBOX`, `GEMINI_CLI`, `OPENCODE`), and when stdin is
    not an interactive terminal; its hint gives the agent the same wait as `pending-approval`.
    `approve`, `deny` and `policy` are not MCP tools. The MCP tools run the CLI, so the policy
    applies to them the same way.
  - This is a guardrail for agents that cooperate, not a sandbox. An agent runs as the same user and
    can run the command through its own shell, edit the policy, unset the variables `approve`
    checks, or split or rephrase the command. The policy does not see what a person types in an
    attached pane, commands inside scripts, `send --key` input, or what a program terminal runs once
    started.

- **`pairmux setup` connects the coding agents on this machine in one step.** It detects the agents
  in the home directory with the same checks as `skill install -t all`, prints a plan of what it
  will write where, and installs the skill for each through the same code as `skill install`.
  With `--mcp` it also registers `pairmux mcp serve` user-globally with Claude Code, Codex, Cursor
  and OpenCode; MCP is off by default: the skill and the MCP server expose the same operations, and
  the 12 MCP tool schemas (about 10 KB) load into every session while the skill's front matter is
  about 1 KB. Registration goes through the agent's own CLI when it is on PATH (`claude mcp add --scope
  user`, `codex mcp add`, `opencode mcp add --global`). Otherwise Cursor's `mcp.json` gets a JSON
  insertion that leaves every other byte unchanged and Codex's `config.toml` gets an appended
  `[mcp_servers.pairmux]` table, each after a timestamped backup and through an atomic rename. A
  file with comments, a parse error or an unknown shape is not edited, `~/.claude.json` is never
  edited, and in those cases setup prints the snippet and the path instead. The registered command
  is the absolute path of the `pairmux` found on PATH, as found rather than a link's
  version-specific target; without one, the running executable is used, with a warning in the plan
  when its path looks version-specific (Homebrew `Cellar`, uv's tool directory, a version-number
  directory). A temporary executable (a `uvx` run) is never registered. An existing entry is never
  changed, so a second run reports `unchanged`; one whose command no longer exists is reported
  `stale` with the commands that replace it. Cursor's skill is installed at user level: setup
  reports it as covered when the skill is in `~/.claude/skills`, which Cursor also reads, and
  otherwise installs to `~/.cursor/skills`. This follows Cursor's documentation and was not checked
  against a running Cursor; `skill install -t cursor` stays project-relative. The top-level help and the
  README's "Teach your agent" section now lead with `pairmux setup`. At a person's terminal setup asks
  before writing; run by an agent, through a pipe or with `--json`, it never prompts and writes
  only with `--yes` (status `planned` otherwise). `--dry-run` writes nothing, and `--agent`,
  `--no-skill` and `--no-mcp` narrow it. A failed step is reported as the new `E_SETUP` error code
  after the other steps have run. The MCP registration through each agent's CLI was checked
  against Claude Code, Codex and OpenCode in a temporary home directory on macOS; Windows is not
  tested yet.

- **`wait --notify` reaches a human who is away from the desk.** Besides the desktop notification,
  it now pushes to every off-desk target the human configured: ntfy, a Slack or Discord webhook, a
  Telegram bot, Bark, a generic JSON webhook (`pairmux.notify.v1`), or `cmd <command line>`, which
  receives the notification in `PAIRMUX_NOTIFY_*` environment variables and on stdin and never in
  its command line. A URL's kind is detected from its host, or given as `<kind>+<url>`. Targets
  live in `~/.config/pairmux/notify.conf` (`$XDG_CONFIG_HOME/pairmux/`, `%AppData%\pairmux\` on
  Windows), one per line, created owner-only (mode `0600`; on Windows it inherits its directory's
  access list), because `wait --notify` runs in the agent's process
  and an agent started from an IDE or an MCP host does not see the human's shell exports.
  `PAIRMUX_NOTIFY` and `PAIRMUX_NOTIFY_CMD` replace the file when set, and `PAIRMUX_NOTIFY=off`
  disables it. No flag takes a target. The new human command `pairmux notify` shows the targets in
  effect, `notify add` appends one (read from stdin when omitted, so it stays out of shell
  history), and `notify test` sends a test to each; `doctor` lists them. A notification carries
  the terminal as the human attaches to it from the top of the tree (`worker/tests` for a
  sub-agent's terminal), its project (the basename of the directory the terminal was created in,
  which `new` now records as `cwd` in the terminal's metadata), the host name and the attach
  command, never terminal output, the prompt or a full path. A different message is a `cmd`
  target's job. `notify add` is for the human: it fails with the new `E_HUMAN_ONLY` where `PAIRMUX_SCOPE`,
  `PAIRMUX_NAME` or an agent CLI's marker variable is set. That is a guardrail for cooperative
  agents, not a boundary. `notify <terminal> ...` and `note add|test|status ...` point at each
  other. Pushes run in the background while the wait blocks, all at once, bounded
  to 5 seconds each, through the default HTTP transport (`HTTPS_PROXY` applies), and are never
  retried. A push for the same terminal within 60 seconds of the last is skipped. The envelope
  that ends the wait gains an additive `notified` array (`target`, `status`: `sent`, `failed`,
  `skipped` or `cancelled`, optional `detail`). Targets in it, in `doctor` and in errors are
  redacted to kind, scheme and host. A failed push never fails the wait. The MCP `pairmux_wait`
  tool's `notify` parameter does the same.

- **`pairmux export` turns a terminal's journal into a replay.** `--cast` writes asciicast v2 for
  `asciinema play` or asciinema-player; `--html` writes one self-contained page whose player has
  play/pause, a scrubber, speed and a list of commands (exit code, duration), notes and sends. The
  page loads nothing (`default-src 'none'`), and its screen keyframes are rendered by pairmux's own
  terminal emulator. Dead, killed and archived (`--prev`) journals export too, a command or a range
  of commands can be picked (`--cmd`, `--range`), and pauses are capped (`--idle-limit`, default
  2s). Files are created 0600 on macOS and Linux and not overwritten without `--force`; `-o -`
  writes to stdout. It is a human command with no MCP tool. Approval requests and the human's
  approve, deny or withdraw decisions appear as markers, with the held command redacted like any
  command line; event types export does not know are skipped.
  - Redaction is on by default and best effort. Rules run on the text a viewer reads, with escape
    sequences taken out, so a secret split across writes or coloured in the middle is still found,
    and each masked character is replaced by as many cells of `*` (or `#` for identity), so the
    layout is kept. It masks the answer after a password-style prompt, PEM private keys,
    AWS, GitHub, GitLab, OpenAI/Anthropic, Slack, Google, Stripe and npm tokens, JWTs,
    `Authorization`/`Bearer` credentials, URL credentials, `password=`-style values, and the home
    directory, user name and host name (`--keep-identity` keeps them). `--redact RE` adds patterns;
    `--no-redact` must be asked for. Command lines and notes go through the same rules. OSC, DCS and
    similar strings (window titles, hyperlinks, clipboard writes) and device queries are always
    dropped. A prompt's answer (and a `password=`-style value) is masked on the prompt's own row,
    following the cursor with pairmux's terminal emulator: moving to another row, jumping more than
    three columns or clearing the screen ends it, so text a program paints on other rows (another
    tmux pane, a status line) is not masked, while an answer drawn after the cursor comes back to
    the prompt's row still is. Every export reports what each rule masked and reminds that the file
    must be reviewed before it is shared. The guide lists what redaction does not catch.
  - `raw.log` has no timestamps. On tmux, export reconstructs timing from the journal's events
    (`timing: reconstructed`) and says so. The built-in backend now records `raw.timing` beside
    `raw.log`: when each chunk was written (about one record per 10 ms) and pane resizes, so its
    exports report `timing: recorded`. The sidecar is capped at 32 MiB (about 1.7 hours of a
    program writing continuously, months of an ordinary shell); past it the rest is reconstructed.
    Markers are placed at their own time on the replay's clock, between the output before and after
    the point they were recorded at, and notes left after the last output are included. `send` now
    records `raw.log`'s size in its `sent` event (so does the send `approve` replays), one more
    anchor for reconstruction. The
    `pairmux.v1` envelope gains an `export` object.

- **Promo images in English and Traditional Chinese.** `assets/promo/` holds a README banner and
  post images for X and Threads (`*.png` and `*.zh-TW.png`), rendered from `promo.html` by
  `render.sh` (headless Chrome). The copy is plainer: "real terminal" instead of PTY jargon.
- **A guide for resuming a fleet after the coding agent stops mid-task.** [Resume a fleet after a
  client interruption](https://pairmux-docs.treeleaves30760.com/guides/fleet-recovery) covers an
  agent that hit its quota or crashed with several workers in flight: find them with
  `ls --tree`, what each state allows, recovering a missed result with `wait --done` (or reading it
  with `log --cmd N`) and a worker's report with `wait --note`, a command still held for approval,
  and what not to do to a dead worker's journal. Both READMEs link to it.

### Changed

- **The embedded skill matches the new retry hint.** Its references now say that a timed-out
  `wait --human` retries with `--notify` added when it was missing, and that `<command> --help` is
  plain text. The top-level help lists `wait --note` and several terminal names, and mentions
  `<command> --help`.
- **The embedded skill covers the 1.8 commands.** `skills/pairmux/` is synced from pairmux-skills.
  Its most important addition is a rule for `pending-approval`: nothing ran, so the agent must not
  retry, rephrase or reroute the command (its own shell, a script, `send`), and blocks with the
  `wait <name> --human --notify` in `next` until `done`, `denied` or `withdrawn`. It also teaches the
  `send` → `wait --stable` → `peek --diff` loop for another agent's terminal UI, what `notified` means
  for telling the human they may not have been reached, which commands are the human's (`setup`,
  `export`, `notify add`, `approve`/`deny`/`policy`), and the new `wait --done` behaviour; every
  statement that pure `--done` at idle always waits for a future command is corrected. On an older
  CLI it falls back from `--stable` to `--idle`/`--pattern` and from `peek --diff` to `peek --screen`.
  SKILL.md stays within its 220-line limit (219).
- **The README is a short front page, with a Traditional Chinese twin.** `README.md` drops from
  779 to about 130 lines: what pairmux is for, install one-liners (`uv tool install pairmux` first),
  a quickstart, the human-handoff example, when to use it, and links. `README.zh-TW.md` has the same
  structure, and each file links to the other. The reference material it carried (update policy,
  Windows details, platform notes, RPM and APT migration, installing from a clone, backends, the
  envelope, completion modes, state, skills and MCP) lives on the documentation site, which gains
  the few parts it lacked: "Why pairmux" and "When to use it" in Getting Started, a safe
  secret-handoff rehearsal in the human collaboration guide, the sudo locales pairmux recognizes,
  and an `events` one-liner in Integrations.
- **`skill install -t all` says why it skipped Cursor when `~/.cursor` exists.** `-t cursor` is
  project-relative by design, so outside a project `-t all` skips Cursor while `setup` installs
  its user-level skill in `~/.cursor/skills`. The skip line now says that the target is
  project-relative and points at `pairmux setup` (v1.8.0+) or at running it inside a project. What
  is installed is unchanged.

### Fixed

- **Output lines a program ends with `\r\n` itself are no longer lost.** On a cooked tty such a
  line reaches the journal as `line\r\r\n`; carriage-return collapsing treated the extra `\r` as an
  overwrite and kept nothing, so `run` output, `log` (including `--cmd` and `--grep`), `peek`,
  `wait --pattern`, `wait --done` output, the TUI preview and prompt detection all missed those
  lines. A run of `\r` immediately before `\n` is now read as the line ending. Views of the
  rendered screen were not affected.
- **`run` in PowerShell no longer returns a history suggestion as output.** PSReadLine 2.1 and
  later (the one pwsh 7 ships, and the one Windows PowerShell loads when started with pwsh 7's
  `PSModulePath`) draws a dimmed suggestion from the history after each typed character. It
  reached the journal between the typed command and its output, so `run ps "echo iter-2"` could
  return `echo iter-29` followed by `iter-2`; repeated on the GitHub Windows runners, the test
  failed 29 times in 100 on x64 and 17 in 100 on ARM64. pairmux's PowerShell integration now
  turns inline prediction off (`Set-PSReadLineOption -PredictionSource None`) in the terminals it
  starts; the user's profile and other shells are unchanged, and history is still saved.
- **A Windows `cmd` notification target no longer misses its 5 s deadline on its first cmdlet.**
  The first ordinary cmdlet in the command line (`Set-Content`, `Invoke-RestMethod`, ...) made
  Windows PowerShell analyse the modules on `PSModulePath` to find it. On the GitHub Windows
  runners, with the Az, AWS and Graph modules installed and the machine's `PSModulePath`, that
  took 17 to 31 s on x64 while the module analysis cache was cold, and 22 to 29 s on ARM64 on
  every call. The hook now imports the
  two modules that hold those cmdlets from `$PSHOME` before the command line, and the same hook
  took 0.2 to 0.4 s. A cmdlet from another module is still found the slow way; import that module
  explicitly in the command line. The first PowerShell started on a freshly booted machine can
  still take several seconds (2 to 4 s on the x64 runner, 9 to 23 s on ARM64).
- **`wait --done` no longer misses a command that finished before the wait started.** After `run`
  returned `running` or `awaiting-input`, a command that finished before the `wait --done` its `next`
  pointed to (a prompt answered with `send` typically finishes within milliseconds) was treated as an
  old result, and the wait ran out its whole deadline. Such a completion, which no `run` or `wait`
  has reported, now resolves the wait at once with its exit code and output. `wait` now records the
  end of a command whose completion it reports, so a later `--done` still waits for the next command
  instead of being handed the same one again, and the command's `cmd_end` carries the time it was
  observed rather than the time of the next `run`. A finished command followed by a `run` the
  approval policy held back resolves neither `--done` nor `--human`: the agent has moved on, and the
  wait it is told to run is for the decision. On a shell that writes no command-start mark (macOS's
  `/bin/bash`), the completion is held for 250 ms in case the mark is only late; while it is held,
  nothing judged from a quiet terminal (`--idle`, `--stable`, an answered `--human` prompt, a dead
  pane, another terminal of the same wait) answers, so `wait --done --idle` returns `done` there as
  on zsh, and a deadline during the hold returns `done` instead of `timeout`.
- **Hints name a nested terminal by the path the caller used.** A reply about a terminal addressed
  as a path (`lead/reviewer`) put the path back only into a suggested command that opened the hint.
  A command inside a sentence kept the leaf name, which does not exist where the caller is: `wait
  lead/reviewer --done` on a program terminal said `use pairmux wait reviewer --pattern RE or --idle
  800`, and the same happened to the hints of a large journal, a bad `--pattern`, a failed send and
  `note`. The retry of a timed-out wait on several paths kept the path only for the first name; it
  now lists them as one comma list (`pairmux wait lead/a,lead/b ...`), the form the usage line
  shows. The message `attach` prints when a human detaches now names the path too.
- **`send --text` delivers text over 16 KiB on tmux.** tmux carries a command line to its server
  in one message of at most 16 KiB, so a larger `send --text` (or `run` command) failed with
  "command too long" and typed nothing; the built-in backend was not affected. Text over 8 KiB now
  goes through a tmux paste buffer read from standard input (`load-buffer` then `paste-buffer -r
  -S`, never bracketed), which types the bytes exactly as given, in one write that no other send
  to the pane can interleave with. Shorter text is sent as before.
- **`kill` on tmux ends the terminal program's whole process group, as the built-in backend does.**
  tmux's hang-up reaches only the program itself; on macOS a process it had started in its process
  group without the terminal as its stdio (a daemon, a server started with pipes or `/dev/null`)
  survived `kill`, `kill --all` and the teardown of a nested layer, reparented to launchd, and on
  any OS a member that ignores SIGHUP survived. pairmux now looks up each pane's process group
  before tmux kills it and, once the program has exited, sends the rest of the group SIGHUP and
  SIGCONT and, 2 seconds later, SIGKILL to whatever is left; a group is only signalled when its
  leader was the pane's program, and never pairmux's own. Unlike the built-in backend, a program
  still running 2 seconds after the hang-up (a shell finishing its exit trap, or one ignoring
  SIGHUP) is left to finish, with its group, and is not signalled a second time. `kill` can take up
  to those seconds to return. Processes the program moved to another process group (a shell's
  jobs) are left to the program, on both backends.
- **Killing a tmux server no longer leaves its socket file behind.** tmux's `kill-server` stops the
  server but keeps the socket, so `doctor`'s probes and every torn-down nested layer left a stale
  socket in the tmux socket directory. pairmux now removes it once the server process has exited,
  holding tmux's own server-start lock and only if nothing answers on it, so a server another
  client started on the same socket in the meantime keeps its socket.
- **A built-in multiplexer killed right after several commands started it no longer comes back.**
  Every command that found no built-in server spawned one, so several agents starting pairmux at
  the same moment spawned one server process each; all but one yielded, but one still starting
  when `kill --all` (or a layer's teardown) stopped the winner took the endpoint over, and a server
  answered again for 30 seconds. Starting a server is now serialized by a start lock next to the
  endpoint's socket (`<endpoint>.start` in the runtime directory): only the command holding it
  spawns, after checking again that no server answers, and it holds it until its server answers,
  killing the server instead if it has not started within 20 seconds. A burst of concurrent starts
  now spawns exactly one server process. `kill` takes the same lock, so it waits for a start in
  progress and stops the server that start brought up. Commands from older pairmux versions do not
  take the lock; with them, servers stay limited to one at a time as before.
- **On Windows, a built-in server that exits now removes its log file.** Every server left
  `<endpoint>.log` behind in the runtime directory, so throwaway endpoints (doctor probes, nested
  layers) accumulated log files. The server's log is both its standard output and standard error,
  two handles to one file, and only one was closed before the delete, which Windows refuses while
  a file is open. Both are now closed first, with both standard handles pointed at `NUL`, so
  anything written in the last moments of shutdown is discarded, as it is on Unix where the log
  is unlinked while still open.
- **Stopping the built-in server now ends programs that ignore the hang-up.** Killing a terminal
  sends its process group SIGHUP and, 2 seconds later, SIGKILL to whatever is left. When the
  whole server stopped (`kill --all`, a layer's teardown), it exited as soon as each terminal's own
  program had, before that SIGKILL was due, so a process in a terminal that ignores SIGHUP (started
  with `nohup`, or behind `trap '' HUP`) outlived the server. The server now waits until each
  terminal's process group is empty or has been sent SIGKILL, at most 5 seconds in all, including
  terminals killed one by one just before. On Windows a terminal's processes are held in a job
  object that is terminated as a whole, which already ended them.
- **`run` no longer refuses a bash 3.2 terminal that `peek` reports idle.** macOS's bash 3.2 marks a
  command's end but not its start, and at its prompt its line editor holds the terminal in raw mode,
  which after two quiet seconds reads as a program waiting for a key. Before typing a command,
  `run` (and `approve`) records the end of a command an earlier `run` timed out on, and checked for
  a prompt before accepting that end: it answered `E_BUSY` "a command is still running", and kept
  doing so for as long as the terminal stayed quiet; output in the pane (`send --enter`) was the
  only way out. That end is now recorded from its completion mark alone, the evidence `peek` uses,
  and a completion seen during its grace period is never overridden by a prompt.
- **`run` no longer mistakes the shell's own idle prompt for its command asking a question.**
  `run` types the command and starts watching at once. When the shell had not yet picked the
  command up (a busy machine, a slow terminal), the stream still ended at the prompt it was typed
  at, and a line editor (bash, zsh, fish) holds that prompt in raw mode, idle and quiet, which is
  what an inferred raw-mode prompt looks like. `run` then answered `awaiting-input` with no output
  while the command went on to run unobserved. A prompt is now only reported once the terminal
  has shown something after the command was typed.
- **Every command answers `--help`.** `pairmux wait --help`, `peek --help` and most other commands
  failed with `E_BAD_ARGS: unknown flag --help`. Every command now accepts `--help` and `-h` (and a
  bare `help` where the word cannot be a terminal name or note text: `pairmux note help "..."` is
  still a note for terminal `help`) and prints its usage line, a short description and its flags,
  in plain text whatever `--json` says, exit 0, as the top-level help does. `pairmux help <command>`
  prints the same. The help comes from one table whose usage lines are the ones each command
  reports on a usage error, and a test checks that it documents exactly the flags each command's
  parser accepts. A help request needs no terminal backend and is never refused by scope. For
  `run`, only `run --help` and `run <name> --help` ask for help; in `run t make --help` the flag is
  part of the command, as before.
- **A timed-out hand-off's retry summons the human.** The retry hint of a `wait --human` that
  timed out repeated its flags, so a hand-off started without `--notify` was retried without it
  and the human, who had not come, was never told. The retry now adds `--notify` when the first
  wait lacked it, with a `# --notify added: ...` comment saying why. Other waits' retries are
  unchanged.
- **The reference, the man page and the MCP tool descriptions say what `wait` returns after an
  approval.** None of them said that `approved` comes back only for an approved `send` (or a `run`
  whose start the wait cannot find), while an approved `run` is followed to completion and returns
  `done` with its exit code; the man page did not mention either. The `pairmux_run` and
  `pairmux_send` descriptions now give the same wait as the CLI (`notify`, a 600-second timeout).
  A check of every command and flag against the CLI also fixed: `wait --note`, `wait` on several
  terminals and the `note`, `running` and `done` outcomes were missing from the reference and the
  man page; the man page had no `prune` or `events` entry, showed `run` taking several command
  words, and lacked `export --output`; the reference listed 10 of the 12 MCP tools and omitted
  `setup`, `notify` and `policy` from the commands that work with an invalid `PAIRMUX_BACKEND`;
  and the interactive-programs guide's advice for v1.7.0 and older now matches the skill's
  (`--stable` → `--idle` or a later `--pattern`, `peek --diff` → `peek --screen`). A unit test
  checks that every `pairmux ...` hint the CLI can print names only flags its command accepts.

## [1.7.0] - 2026-11-27

### Added

- **The TUI fits a full-screen program to its preview.** Terminals are 220x50 so agents' output
  does not wrap, and a full-screen or self-redrawing program (Claude Code, Codex, vim, htop) drawn
  for that size and cut into the preview box showed only its top-left corner. While such a
  terminal is selected, the TUI now resizes its pane to the preview box's content area and the
  program redraws to fit. Attaching gives it the human's whole terminal as before, and coming back
  fits it again. A terminal counts as a full-screen program when it is on the alternate screen, or
  when it is a program terminal (`new --cmd`), or a shell's running command, that reads raw keys
  and hides the cursor or asks for the mouse. Program names are not used. A shell at its prompt or
  running a build is never resized. Neither is a pane a human is attached to, a dead one, or any
  pane while the preview is smaller than 40x10 or shows the activity view. The resize waits until
  the selection has rested for 300 ms, so holding `j` resizes nothing it passes, and it is
  re-applied when the TUI is resized. Moving on and quitting, including on SIGTERM, SIGHUP or a
  closed window, give each pane back the size it had. Nothing is typed into any terminal.
  - Both backends implement it as new `mux.Mux` operations (`PaneScreen`, `FitPane`, `UnfitPane`).
    On the built-in backend a fit is a lease that the TUI renews. A TUI that dies without cleaning
    up has its fits lapse after 20 seconds. A built-in server started by an older pairmux does not
    know the new requests, and the TUI then shows the preview as before. On tmux,
    `resize-window` would leave a window's size manual, so a later attach would keep the preview
    size. Each fit therefore records the window's previous size on the window and ends by
    unsetting `window-size`. `pairmux attach` releases every fit before it attaches, and a starting
    TUI releases fits left by TUIs that are no longer running.

### Changed

- **The TUI's list is the smaller side and the preview leads with the command.** Side by side, the
  terminals box takes about 38% of the width (42 to 84 columns) instead of 52%. Its state column is
  a 6-cell word (`run`, `input`, `idle`, `dead`) next to the coloured glyph. The header, preview
  title and hints keep the full words. The command column is now only a teaser in the cells left
  over, and is dropped when too few remain. The preview's first line shows the selected terminal's
  running command in full, on one line, cut with `…` (`~` on terminals that draw it double-width),
  above the created/shell/layer line. A name wider than its column ends in `…`; on the selected
  row it scrolls as a marquee after a short pause, so the whole name can be read.

## [1.6.1] - 2026-11-27

### Added

- **`pairmux skill install` supports many more agents.** New targets: `antigravity` (Google
  Antigravity / `agy`, installs to `~/.gemini/config/skills/`; aliases `agy`, `antigravity-cli`),
  `qwen-code`, `goose`, `crush`, `augment`, `continue`, `junie`, `trae`, `trae-cn`, `qoder`,
  `codebuddy`, `iflow`, `lingma`, `openhands`, `mistral-vibe`, `devin`, `rovodev`, `tabnine`,
  `forgecode`, `zencoder`, `command-code`, `grok`, `hermes` and `cortex`, plus `kimi`, `warp`, `zed`
  and `pi`, which read the shared `~/.agents/skills/` directory. Aliases `qwen`, `vibe`, `factory`
  and `kimi-code` are accepted too.

### Fixed

- **`skill install -t all` now detects agents by their own home directory where it differs from the
  skills directory.** Codex is found through `~/.codex` (not only an existing `~/.agents`), and
  Antigravity through `~/.gemini/antigravity-cli` or `~/.gemini/antigravity`, so a fresh install of
  either is no longer skipped.

## [1.6.0] - 2026-11-27

### Added

- **Opt-in sub-agent trees in the embedded skill.** When the user explicitly asks (e.g. "use pairmux
  to build a hierarchy of sub-agents" / 「使用 pairmux 來構建階層式的管理 Subagents」), an agent runs
  its sub-agents as pairmux terminals instead of its host's native sub-agents: an explicit `--model`
  per child, a task that ends in `pairmux report` and may recurse, `wait --note` /
  `events --tree --wait` instead of sleeping, and `kill` when done. Otherwise agents keep their
  native mechanism. The skill also covers inherited `ANTHROPIC_*` proxy variables and how to check
  them without printing secrets. New docs guide: Sub-agent trees (opt-in).

### Fixed

- **tmux terminals now get the creating command's environment, not the tmux server's.** A tmux pane
  inherited the server's global environment, which tmux snapshots from whichever process first
  started the server, and pairmux only added its own `PAIRMUX_*` variables on top. A server first
  started from inside an agent session that pointed `ANTHROPIC_BASE_URL` and `ANTHROPIC_MODEL` at a
  local proxy therefore sent every later `claude` started with `pairmux new`, even from a clean
  shell, to that proxy. In the other direction, a caller's own changes (a virtualenv, an export, a
  new API key) never reached new panes. A new tmux terminal now starts with the calling `pairmux`
  process's environment overlaid with pairmux's variables, the same as on the built-in backend.
  Variables that exist only in the server's environment are gone. The values tmux sets for the pane
  itself (`TMUX`, `TMUX_PANE`, `TERM`, `COLORTERM`, `TERM_PROGRAM`, `TERM_PROGRAM_VERSION`, `PWD`)
  are kept. The environment is passed through an owner-only (`0600`) file in the terminal's state
  directory. The pane reads that file and deletes it before the program starts. Secrets never appear
  on the tmux command line or in `ps`. The program is still the pane's own process, so
  `pane_current_command`, exit status and lifecycle are unchanged. `pairmux doctor`'s live probe
  starts its panes the same way.

## [1.5.1] - 2026-11-22

### Security

- **Stored text can no longer drive a person's terminal.** A note, a command line or an event text
  is written by one party (an agent, a sub-agent using `report`) and read later by another, usually
  the person supervising it. The human-readable replies (`peek`, `ls`, `run`, `wait`, `log`), the
  `watch` dashboard and the TUI wrote that text to the terminal as it was, so an ESC in it was
  executed, not shown: `pairmux note build "$(printf 'ok\033]52;c;...\007\033[1A\033[2K\r...')"`
  loaded the reader's clipboard (OSC 52) and replaced the row above it, and a command line could
  hide itself from the activity view the same way. Every control character other than a line feed
  or tab (C0, DEL, C1, and bytes that are not UTF-8) is now shown as a visible escape such as
  `\x1b`. `--json` output is unchanged: JSON already escaped these characters, and the value an
  agent decodes is still the exact text. Shaped program output never contained C0 controls; a raw
  C1 byte or invalid UTF-8 in it is now shown as `\x9b` in the human block instead of being passed
  through.
- **MCP tools refuse a `terminal` argument that starts with `-`.** The value becomes a positional
  argument of the `pairmux` child, where `--all` or `--notify` was parsed as an option the caller
  had not set (`pairmux_kill` with `terminal: "--all"` killed every terminal). No terminal name or
  path starts with `-`.
- **A journal's event log and lock files are created `0600`, and its directory `0700`.** `new`
  already forced the terminal directory to `0700`, so these files were not readable by other users
  in practice; they no longer depend on that. Existing files keep their modes.

## [1.5.0] - 2026-11-19

### Added

- **`pairmux tui` and `ui` run in a Windows console.** A bare `pairmux ls` or `list` typed at one
  opens the TUI as it does on macOS and Linux. It works in Windows Terminal and in Windows 10 1809+
  conhost, which have VT input; a console without it still gets the table from a bare `ls`, and
  `tui` fails with `E_BAD_ARGS` and points at `ls --tree`, `watch` and `attach`. On Windows,
  pairmux now decides whether it is talking to a terminal with `GetConsoleMode`, so `NUL` and the
  pipes of Git Bash (mintty) are not terminals: the listing is printed there. In a console with
  Quick Edit on, a mouse click selects text and the TUI receives none; the keyboard works, and
  turning Quick Edit off in the console's properties restores clicks.
- **`pairmux update` runs on Windows.** It verifies that the running `pairmux.exe` is the one a
  persistent uv tool installed (the copy in uv's executable directory must match the tool
  environment's `Scripts\pairmux.exe` byte for byte, and uv's own listing must record both), moves
  the executables that uv replaces aside as `pairmux.exe.old-<pid>`, because Windows will not
  overwrite or delete a running program, and runs `uv tool install --upgrade --reinstall`. If uv
  fails, the executables are moved back. The next update deletes leftover `.old-*` files that are
  no longer running. An install made with a custom `UV_TOOL_DIR` is refused when the copy in the
  executable directory is the one running, with a hint to run that tool environment's
  `Scripts\pairmux.exe update`. A path containing ` (`, such as `Program Files (x86)`, is still
  refused because uv's listing cannot be parsed unambiguously there.
- **`PAIRMUX_CONSOLE_PROBE=0`** (also `off`, `false`, `no`) stops pairmux from starting the helper
  described below; Windows prompt detection then uses wording alone, as before.
- CI runs the unit and packaging suites on a native Windows ARM64 runner (`windows-arm64-unit` on
  `windows-11-arm`), so the ARM64 build is now executed in CI. It has still not been accepted on
  real hardware.

### Changed

- **Windows prompt detection reads the console's input mode.** pairmux asks a short-lived hidden
  helper (`pairmux __console-probe`, its answer cached for about a second) for the input mode of
  the terminal's pseudo console. Line input with echo cleared (`ENABLE_LINE_INPUT` set,
  `ENABLE_ECHO_INPUT` clear, the counterparts of `ICANON` and `ECHO`) is classified as a secret
  whatever the wording, as on macOS and Linux. Many Windows programs read key by key instead, so
  line input is off and the mode says nothing about secrecy: Win32-OpenSSH, Go's `x/term`,
  Python's `getpass` and PowerShell's `Read-Host -AsSecureString` do. For those the evidence is
  still the prompt's wording and `PAIRMUX_SECRET_PROMPT_RE`, exactly as before; nothing is
  classified less than it was.
- **Parked and working states are known on Windows.** pairmux reads the thread states of the
  processes attached to the console, so the two inferred detections that need them now exist there
  too: a terminal that goes quiet on an unterminated line is reported as an unrecognized prompt,
  and one whose program reads keys itself, prints nothing and is off the CPU is reported as
  `awaiting-input` with a hint to look at the screen. A terminal with a thread on the CPU is no
  longer reported as waiting.
- On Windows, `meta.json` records the terminal's `tty` as `conpty:<pid>:<creation time>`, which
  the helper uses to find the pseudo console. A terminal created before the upgrade has no such
  value and keeps wording-only detection until it is recreated.
- `E_UPDATE` is no longer returned for the platform being Windows.

### Fixed

- On Windows, a multi-line `send --text` (and any other literal text pairmux types) now submits
  each line: the built-in backend types every LF or CRLF as CR, the Enter key a Windows console
  ends a line at. Before, a console took LF as an ordinary character, so the lines reached the
  program joined into one (a Python REPL saw `left=1right=2…` and raised a `SyntaxError`).

## [1.4.0] - 2026-11-18

### Added

- **`pairmux events --exit-with-parent`** ends the command once the process that started it has
  exited. Without it, a stream whose reader died only noticed on its next write, so with a quiet
  fleet an orphaned `pairmux events` kept polling forever. The stream's last line is then `end` with
  the new reason **`parent-exited`**, and the exit code is 0. The flag is opt-in, so
  `nohup pairmux events > file &` still outlives its shell, and it works with `--wait` too. It has
  no effect when pid 1 started the command (a container's PID 1, a systemd unit, a launchd agent),
  and on macOS and Linux a parent that exits before `pairmux` has started is not detected.
- **The TUI measures how wide your terminal draws its glyphs.** A terminal set to draw East Asian
  Ambiguous characters double-width (common in CJK setups) draws `●` `─` `│` `╭` and similar glyphs
  two cells wide, which pushed borders out of line and put mouse clicks on the wrong column. At
  startup the TUI asks the terminal where the cursor lands after each glyph and replaces any glyph
  that comes back two cells wide with an ASCII one (`+ - |` for borders, `* ! o x` for status
  marks). A terminal that does not answer within about 200 ms keeps the usual glyphs.
  **`PAIRMUX_TUI_AMBIGUOUS_WIDTH=1`** or **`=2`** skips the check and sets the width yourself.

### Fixed

- The v1.3.0 TUI lost its right-hand border column: the boxes that reach the edge of the screen were
  missing their right edge (`╮`, `│`, `╯`), because each row's erase-to-end-of-line wiped the last
  cell. The border is restored.
- An `events --wait` stopped by a signal (Ctrl-C or SIGTERM, for example) before anything changed
  replied `status: "timeout"`, with a next step that doubled a deadline that had never been reached.
  It now replies **`interrupted`**, still with exit code 0, and suggests running the same wait
  again.

## [1.3.0] - 2026-11-17

### Added

- **`pairmux events`**, the subscription half of an integration API for front ends (desktop apps,
  dashboards, editor panels) and supervisor agents. It streams the fleet as JSON lines
  (`pairmux.events.v1`): a `snapshot`, then `added`, `changed` (with the changed fields and the
  previous status) and `removed` for each terminal, and `end` when `--max` or `--timeout` stops it.
  `--tree` follows every layer below. Output activity alone is never an event.
- **`pairmux events --wait`** blocks until the fleet changes, then returns one `pairmux.v1` envelope
  (new `events` field) with next steps, so an agent that supervises others can "tell me when any of
  my workers needs me". `--status awaiting-input,dead` keeps only the changes into those states and
  `--max N` collects several. Also exposed over MCP as **`pairmux_events`**.
- **The TUI is laid out like btop.** Every region is a rounded box with its name and controls set
  into its border, each key highlighted, and every control is a **mouse button**: click a row to
  select it and click it again to attach, click a fold arrow to fold, click a border label to press
  it, and scroll with the wheel. Dialogs have clickable buttons too. `1` and `2` switch the preview
  between `screen` and `activity`, and the list has column headers.
- Documentation: an [Integrations](https://pairmux-docs.treeleaves30760.com/integrations) page (event
  schema, reference client, stability rules), a [TUI guide](https://pairmux-docs.treeleaves30760.com/guides/tui),
  and screenshots and a concept diagram in the README and docs, generated reproducibly by
  `scripts/screenshots/capture.sh`.

### Changed

- Homebrew instructions add `brew trust --tap treeleaves30760/pairmux`: Homebrew 7 refuses casks
  from third-party taps until they are trusted. Release acceptance does the same and now runs its
  macOS jobs on `macos-15`, because GitHub has retired the `macos-14` runners.

### Fixed

- TUI: typing a filter no longer leaves the previous terminal's screen in the preview.
- TUI: on a terminal under 10 rows or 40 columns, the frame is clipped instead of scrolling.
- TUI: esc in the `:` command line, when opened from a reader, returns to that reader.
- TUI: a crash in a `:` command no longer leaves the terminal in raw mode.

## [1.2.0] - 2026-11-17

### Security

- Pin fixed documentation dependencies: body-parser 1.20.9, fast-uri 3.1.9, follow-redirects
  1.16.2, joi 17.13.9 and qs 6.16.1, clearing six new blocking audit advisories, and drop the
  braces exception now that its advisory is no longer reported. No exception was added.

### Added

- **`pairmux tui`**, an interactive session manager for humans: the whole layer tree with live
  status, a preview of the selected terminal's screen, and single keys to attach (returning to the
  manager on detach), create a terminal at the top or under the selected one, kill a live terminal,
  delete a dead one's journal or every dead terminal's journal, leave a note, send a line, fold
  subtrees and filter. Destructive keys ask first; every action runs the same subcommand an agent
  would. Not available on Windows yet.
- **`pairmux ls` opens the session manager for people.** A bare `ls` typed at an interactive
  terminal opens `tui`; any flag (new `--plain`), `--json`, piped or captured output, a caller inside
  a pairmux terminal, or an agent CLI's tool shell (`CLAUDECODE`, `CODEX_SANDBOX`, `GEMINI_CLI`,
  `OPENCODE`) still prints the listing, and `PAIRMUX_NO_TUI=1` turns the switch off. `list` is a new
  alias for `ls`.
- **Readable output inside the TUI:** `tab` switches the preview between the screen and an Activity
  view (commands with exit codes and durations, notes and whether the agent has seen them); `o` opens
  the full output history or activity in a scrollable reader; `x` shows what prune removed; and `:`
  runs any pairmux command in the background (`{}` = the selected path) and shows its output there.
- **Agent hierarchy.** Every terminal now carries `PAIRMUX_SCOPE` (its own child layer) and
  `PAIRMUX_OWNER_SOCKET`. A process with a scope may address that layer and the layers below it;
  any other endpoint fails with the new `E_SCOPE`, so control flows strictly down and nothing below
  can drive its owner, a sibling, or the human's top layer. It is a guardrail for cooperating agents,
  not a security boundary.
- **Terminal paths:** every command that takes a terminal name accepts `worker/tests` — terminal
  `tests` in the layer `worker` drives, at any depth. Replies and their `next` commands use the path.
  `new --name worker/lint` creates directly in that layer.
- `ls --tree` (alias `-r`) lists every live layer below with a `path` per row; plain `ls` points at it
  when a terminal drives a layer.
- `pairmux report <text...>`: from inside a terminal, note that terminal in the layer that owns it —
  the one upward channel. The older `--socket <owner> note <own name>` form remains allowed.
- MCP: `pairmux_ls` takes `tree`, a new `pairmux_report` tool, and terminal arguments accept paths.

### Changed

- Pruning a dead terminal also reclaims the retained journals of the layers it used to drive once
  their servers are gone, which no listing could reach before. Layers still running are untouched.

## [1.1.0] - 2026-10-23

### Security

- Pin fixed documentation dependencies: DOMPurify 3.4.17, follow-redirects 1.16.1,
  and launch-editor 2.14.2, clearing seven new blocking audit advisories without
  adding or broadening security exceptions.

### Changed

- Teach agents to submit work first, estimate when useful output should appear,
  and inspect startup after a short bounded wait (usually about 30 seconds)
  before unrelated work or longer waits. Prefer event-aware waits over blind
  sleeps; keep credential handoff waits and privacy rules unchanged.
- `skill install` and `--dry-run` identify the embedded skill's CLI version and
  deterministic bundle SHA-256. Installation remains offline: it replaces the
  bundle's filenames, preserves unrelated files, and never downloads a remote
  "latest" skill. Update the executable and rerun installation to refresh its
  bundled skill.
- Refresh the bundled skill's shell-versus-program waiting guidance, nested
  endpoint note examples, backend and Windows shell selection, and human-handoff
  privacy boundaries. Remove an unsupported interrupt key from troubleshooting.

### Added

- `skill install -t` as a short alias for `--target`, including `-t all`;
  Cline (`cline`), Roo Code (`roo-code`), Kilo Code (`kilo-code`), and Factory
  Droid (`droid`) skill targets, with verified native skill directories.
- All-target skill refresh regressions covering stale files, repeated installs,
  exact bundle bytes, custom files, dry runs and shared directory symlinks; real
  pip/uv source-install tests verify the packaged executable's skill bundle.

### Removed

- The in-repository `landing/` static site and its `Landing` workflow. The homepage at
  `https://pairmux.treeleaves30760.com` now lives in the separate `treeleaves30760/pairmux-website`
  repository, whose build fetches the root `install.sh` and `install.ps1` from `main`; those
  installers are unchanged and remain canonical.

## [1.0.0] - 2026-10-14

pairmux 1.0.0 is the first stable release: the CLI commands and flags, the `pairmux.v1` JSON
envelope and its error codes, and the MCP tools are now the public interface covered by Semantic
Versioning. [Release run 38514717450](https://github.com/treeleaves30760/pairmux/actions/runs/38514717450)
published nine native assets, six wheels and the Homebrew Cask, and
[published-release acceptance 38515151767](https://github.com/treeleaves30760/pairmux/actions/runs/38515151767)
passed all seven jobs, including a native Windows install and built-in-backend round trip.

### Added

- **pairmux no longer requires tmux.** A built-in multiplexer now owns terminals when tmux is
  absent: real PTYs through `/dev/ptmx` on macOS/Linux and ConPTY on Windows. It is the same
  `pairmux` executable running as a server through a hidden subcommand, started on demand by the
  first command that needs it, detached from the caller's session or console, one per endpoint
  (`--socket` / `PAIRMUX_SOCKET`), and it exits by itself after about 30 seconds with no terminals
  and no connections — so there is still no service to install or supervise. `new`, `run`, `peek`,
  `wait`, `send`, `log`, `ls`, `kill`, `note`, `prune`, `watch` and `mcp` behave the same on both
  backends; `peek --screen` renders a virtual screen with tmux `capture-pane -p` semantics, and the
  default size is 220x50 as with tmux. The built-in backend journals a program from its very first
  byte, so it needs no start gate.

- **`PAIRMUX_BACKEND` selects the backend:** `tmux`, `builtin`, or unset/`auto`. The automatic
  choice is Windows → built-in; else a built-in server already running for this socket → built-in,
  so terminals created without tmux stay reachable after tmux is installed; else tmux if it is on
  PATH, so existing users see no change and their live tmux terminals stay where they are; else
  built-in. Every terminal is created with `PAIRMUX_BACKEND` set to its own backend, so nested
  layers stay on it. `PAIRMUX_BACKEND=tmux` on Windows is an error, and an invalid value is
  `E_BAD_ARGS` for terminal commands while `help`, `version`, `doctor`, `skill` and `update` still
  work.

- **Native Windows, x86-64 and ARM64 (Windows 10 1809+).** A new terminal starts PowerShell 7,
  else Windows PowerShell, else `%COMSPEC%`; `$SHELL` is honored only if it names an existing file,
  because Git Bash exports `/usr/bin/bash`, which Windows cannot start. PowerShell terminals use
  hooks mode through an inline prompt wrapper passed with `-NoExit -EncodedCommand` (so the script
  execution policy does not apply) that emits OSC 133 A/D marks with the exit status after the
  user's profile loads; it has no C mark, so `doctor` reports `hooks-no-C`. `cmd.exe` uses sentinel
  mode (`cmd /v:on /k`, `ERRORLEVEL`), and Git Bash gets the bash hooks shim. `new --cmd` runs
  through the shell (PowerShell `-EncodedCommand`, `cmd /s /c`, or `bash -lc`). Windows has no tty
  line discipline to read, so secret-prompt classification there uses prompt wording only;
  `PAIRMUX_SECRET_PROMPT_RE` can extend it. Killing a terminal kills its whole process tree through
  a job object, and `--notify` shows a best-effort notification through Windows PowerShell. This
  support is new: it is validated by CI on hosted Windows Server 2025 runners and was accepted on
  real Windows 11 x86-64 hardware (Windows PowerShell 5.1, cmd.exe and Git Bash terminals through
  ConPTY, including a human `attach`); the ARM64 build has not been exercised at runtime. WSL
  remains possible; inside it pairmux is a Linux program and picks its backend as on Linux.

- `PAIRMUX_SHELL` overrides the terminal shell on every platform (for example
  `PAIRMUX_SHELL=C:\Program Files\Git\bin\bash.exe`). `PAIRMUX_TMPDIR` selects the built-in
  server's runtime directory: on Unix `$PAIRMUX_TMPDIR`, else `$TMUX_TMPDIR`, else `/tmp`, then
  `pairmux-<uid>/` (created 0700; refused if another uid owns it or group/others can access it); on
  Windows `%PAIRMUX_TMPDIR%`, else `%LOCALAPPDATA%\pairmux`, then `run\`. It holds `<socket>.sock`,
  `<socket>.lock` and the server log `<socket>.log`. Socket paths are limited to about 100 bytes; a
  long socket name gets a digest name, and a too-deep directory fails with a hint to set
  `PAIRMUX_TMPDIR` to a short writable directory. On Windows the server runs from a private copy,
  `pairmux-muxd-<hash>.exe`, so an upgrade can replace the installed `pairmux.exe` while terminals
  are open.

- **Install from a clone without PyPI.** The repository root has a `pyproject.toml` with an in-tree
  build backend that needs no build dependencies, so `python -m pip install .`,
  `uv tool install --offline .`, `uv pip install .` and
  `pip install git+https://github.com/treeleaves30760/pairmux` work offline. The backend builds the
  binary with Go 1.25+, or packages a release binary named by `PAIRMUX_PREBUILT_BINARY` after
  checking its Mach-O/ELF/PE header against the host (a wrong OS/architecture, relative path or
  missing file is refused). These are host-only development wheels versioned
  `X.Y.Z.post<N>.dev0+g<sha>` from `git describe`, which `pairmux update` refuses; there is no sdist
  and no editable install. `make local-wheel` builds such a wheel into `dist/local-wheel`, and
  `make pypi-test` runs the packaging tests, including an install of the checkout into a temporary
  virtual environment when Go and git are available.

- Releases gain `pairmux_<version>_windows_amd64.zip` and `pairmux_<version>_windows_arm64.zip`
  (`pairmux.exe`, LICENSE, README.md, `man/pairmux.1`) and `win_amd64`/`win_arm64` wheels: nine
  native GitHub assets and six wheels per release. A Windows smoke job installs the `win_amd64`
  wheel and runs `pairmux.exe` from both the wheel and the checksummed zip, requiring identical
  bytes, and gates publication.

### Changed

- PyPI metadata declares `Development Status :: 5 - Production/Stable` instead of Alpha.

- **The built-in and tmux backends keep separate state.** Built-in endpoints have their own hashed
  namespace under `<state root>/.sockets/`, so equal terminal names on the two backends never
  collide, and each backend lists only its own terminals, dead ones included. The legacy
  unnamespaced default-socket fallback remains tmux-only.

- **`attach` on the built-in backend attaches this terminal straight to the pane** — no session or
  window list, no status bar. `Ctrl-b d` detaches, as in tmux, and `Ctrl-b Ctrl-b` sends a literal
  `Ctrl-b`; other keys after the prefix are dropped. The pane takes the human's terminal size while
  attached (the most recent attach or resize wins when several humans attach) and returns to 220x50
  when the last one detaches. With no name it opens the only live terminal, and with several it
  fails with `E_BAD_ARGS` listing them. It needs interactive stdin and stdout and works inside
  tmux, but refuses to attach a pane to itself. It uses the alternate screen, so the human's
  scrollback survives; on detach it prints
  `[detached from NAME] tell the agent what you did: pairmux note NAME "..."`. The tmux backend's
  `attach`, including its refusal to nest inside tmux, is unchanged, and `send` still warns the
  agent when a human is attached.

- `doctor` starts with a `backend` check naming the backend, why it was chosen, and the built-in
  socket path or tmux version, and notes "tmux not installed (not required)" when relevant. Its live
  probe runs on an isolated throwaway endpoint of the selected backend.

- `E_TMUX` keeps its name but now means that the terminal backend — tmux or the built-in server —
  failed. Built-in failures carry built-in-specific hints, such as setting `PAIRMUX_TMPDIR`.

- `pairmux update` refuses on Windows with `E_UPDATE`: uv installs Windows tools as copied `.exe`
  files rather than the symlinked layout the updater verifies, and Windows cannot replace a running
  executable. The hint says to close pairmux and run `uv tool install --upgrade pairmux` (or
  `pip install -U pairmux` in that environment).

- The PowerShell installer (`irm https://pairmux.treeleaves30760.com/install.ps1 | iex`) installs
  natively by default, with `install.sh`'s policy: uv installs the PyPI wheel exclusively from
  `https://pypi.org/simple`, wheel-only and uncached, ignoring inherited `UV_*` settings and uv
  configuration. The previous WSL behavior is opt-in with `$env:PAIRMUX_INSTALL_TARGET = 'wsl'`;
  naming a WSL distribution without that target is refused rather than silently ignored. Until a
  release with Windows wheels is on PyPI, the native default fails with a hint to use WSL.

- The RPM recommends `tmux >= 3.2` (a weak dependency) instead of requiring it. The Homebrew cask
  still installs tmux, which therefore remains the automatically selected backend there.

- README, documentation, man page, landing page and the Agent Skill describe both backends, native
  Windows installation, installing from a clone, and per-backend `attach`.

### Fixed

- A cold Windows PowerShell start could take longer than the five seconds `new` waited for its
  first prompt mark, so the terminal fell back to sentinel mode; PowerShell now gets 20 seconds
  (a fast shell still returns at its first mark). Its sentinel also writes through the console
  host's Unicode output: `[Console]::Write` encodes with Windows PowerShell's OEM code page, which
  turned the zero-width completion boundary into `???`, so a `run` could end early with the wrong
  output.

- `cmd.exe` terminals (sentinel mode) on Windows reported `run` output as empty and leaked a stale
  exit status into the next command. ConPTY emits a pass-through OSC sequence at the start of the
  render frame it arrived in, ahead of the text written in that frame, so the completion sentinel
  could land before the very output it reported; the Windows sentinels now print an invisible
  zero-width boundary after the OSC, which keeps its place in the text, and a command ends there.
  The sentinel's `<nul set /p` also left `ERRORLEVEL` at 1, which builtins such as `echo` never
  reset, so `echo` after any command reported exit code 1; `run` now clears `ERRORLEVEL` with
  `(call )` before the command and again once the sentinel has read it, so a status left behind by
  a `send`-typed command or a human no longer leaks into the next `run` either.

- Programs in built-in Windows terminals never received Ctrl-C (`send --key C-c`): the server is
  started with `CREATE_NEW_PROCESS_GROUP`, which makes it ignore Ctrl-C, and every ConPTY child
  inherited that state, so `ping` in a cmd.exe or Windows PowerShell terminal kept running and the
  terminal stayed busy. The server now re-enables Ctrl-C handling for itself before spawning
  terminals (it has no console, so this cannot expose it to console events) and children inherit
  the enabled state.

- A command's output line was lost when the terminal put an escape sequence between its `
`
  and `
` — ConPTY does so with its cursor-show sequence at the moment the screen first scrolls, so
  in a PowerShell terminal about every 25th fast `run` came back with no output. Escape sequences
  occupy no column, so output shaping now removes them before resolving carriage-return overwrites
  instead of treating such a `
` as one.

- A failing PowerShell installer now throws instead of closing the PowerShell window, so the error
  stays readable when it was run as `irm ... | iex`.

## [0.6.0] - 2026-10-09

### Added

- `pairmux update` updates the currently running, verified persistent uv installation from public
  PyPI to the latest compatible stable wheel, replacing old pins and source settings without an
  intentional downgrade. Global `--json` returns one envelope with `updated` or `refreshed`; failures
  use `E_UPDATE`. The command requires installed uv and refuses non-uv, temporary uvx, development,
  and unverified installations rather than overwriting another manager's files.
- Opt-in offline uv self-update integration tests install real local native wheels into isolated
  tool directories and exercise pinned upgrades, same-version reinstalls, source isolation,
  entrypoint ownership refusals, and stable-version resolution. CI and release validation share
  a fail-closed gate that rejects a missing suite instead of passing mock-only or empty tests.
- A manually dispatched published-release acceptance workflow checks real public uv upgrades,
  macOS Homebrew installations, Fedora RPM transactions and Windows-hosted WSL1 installations.
  Each channel must pass doctor and an isolated live terminal round trip using its installed binary.
  Public uv refresh requires a genuine executable replacement, preserved held-old bytes and the
  actual upgraded release's verified native/wheel identity. Published-release acceptance run
  [37950571238](https://github.com/treeleaves30760/pairmux/actions/runs/37950571238) passed all six
  jobs on 2026-10-09: public uv/Bash on Ubuntu 24.04 x86-64 and macOS 14 ARM64, fresh Homebrew with
  tmux dependency installation, Fedora 44 x86-64 userspace DNF installation, and actual Canonical
  Ubuntu 24.04 WSL1/non-root installation on Windows 2025. Nine installed-binary terminal round trips
  passed; this does not claim WSL2, bare-metal Fedora or ARM64 RPM runtime coverage.

### Changed

- `uv tool install pairmux` is the primary installation path in the README, website, docs and PyPI
  description, followed by `pairmux update` from v0.6.0. Older versions first need
  `uv tool install --upgrade pairmux`. The PyPI one-click installer remains a persistent uv
  alternative, and uvx remains available for optional quick runs.
- The canonical Agent Skill covers setup and update authorization; agents must not autonomously
  install or self-update during terminal workflows.
- Installation examples pin the v0.6.0 release. Current APT guidance records completed retirement,
  and documentation HTTPS was completed by the operator on 2026-10-09.
- The release guide records verified GitHub/PyPI/Homebrew publication and actual public installation
  acceptance, preserves the historical v0.5.3 clean-machine/WSL/RPM gaps, and makes the next-tag
  checklist generic so it cannot suggest recreating a published tag.

### Fixed

- Both the updater and Bash installer reject ambiguous uv name/path display delimiters, so a
  malformed receipt entrypoint name cannot make preflight check a different symlink while uv
  removes the actual recorded path. Rare paths containing ` (` fail closed.
- The updater rejects relative uv PATH lookup results before resolving symlinks, including when
  `GODEBUG=execerrdot=0` disables Go's usual current-directory lookup protection.
- The public runtime acceptance helper uses explicit argument-count guards compatible with Linux
  CI's ShellCheck, retaining the same failure status and validation behavior.
- The tmux integration test harness waits for owned shell/job exit writers before deleting its
  temporary HOME/state, retaining process birth identities across pane removal and endpoint shutdown
  instead of racing late history writes. Production terminal behavior is unchanged.

## [0.5.3] - 2026-10-08

### Added

- A project landing page at `https://pairmux.treeleaves30760.com`, with visible PyPI links,
  `uvx` quick runs, persistent `uv tool install` instructions, and inspectable installers.
- Documentation configured for `https://pairmux-docs.treeleaves30760.com`, including migration
  guidance for former APT users; pull requests now validate both sites without deploying them.
  At release time, DNS and deployment have succeeded but GitHub Pages HTTPS certificate provisioning
  is still pending; the migration guide source remains available on GitHub.

### Changed

- The shell installer now installs a platform wheel exclusively from public PyPI using uv,
  rather than a GitHub release archive. It ignores inherited uv source/configuration overrides,
  supports version pins and an offline dry run, and verifies the executable in its actual tool-bin
  directory. Missing uv is bootstrapped from Astral; Python and tmux requirements are explicit.
- The Windows entry point still installs into WSL, but downloads the Bash installer completely
  before executing it and safely passes version and destination arguments.
- Homepage and documentation metadata point to the new domains; repository, issue and source
  links remain on GitHub. RPM, tar archives, Homebrew and all four PyPI wheels remain supported.

### Fixed

- Updated documentation-build dependency pins for 31 actionable security advisories. A reviewed,
  automatically expiring exception covers the sole unpatched `braces` nested-glob DoS advisory;
  its inputs are repository-controlled build/dev patterns, not public request patterns.
- Installer upgrades refuse manual replacements of uv receipt entrypoints, including old paths
  when the executable directory changes. WSL delegation preserves arguments under Windows
  PowerShell's legacy native binder and now has an offline native-argv regression test.

### Removed

- Debian packages and the public signed APT repository are retired. New releases contain seven
  native assets (four archives, two RPMs and a checksum manifest), not nine. Historical `.deb`
  assets are removed while surviving release files, tags and their original checksums remain;
  historical checksum manifests may still list retired Debian files.

## [0.5.2] - 2026-08-28

### Fixed

- **`wait --human` could not be armed on a prompt it had just been handed** ([#7]).
  The documented hand-off loop is `wait --pattern "<the question>"`, notify the human, then
  `wait --human` — and the pattern wait returns the *instant* the question is printed, which is
  inside the settle window the prompt classifier required before it would call a terminal
  `awaiting-input`. The handoff therefore armed no answer-watch at all; on a `--cmd` terminal
  (`ssh`, a login prompt) there is no completion mark to fall back on either, so the wait could
  only run out its full deadline while the human answered in the pane — reporting a finished
  hand-off as still pending, forever. The settle gate exists to stop a busy command's
  prompt-shaped line from being called a question; it was never meant to hide a prompt from a
  caller that had already been shown it. Arming now uses the same evidence without that gate,
  and — because a hand-off may also be armed before the command has got as far as asking — the
  decision is re-taken on every poll until it is made, so a prompt that arrives later is picked
  up too. The two branches that gate on a silence threshold of their own keep them, so nothing
  that was not a prompt before becomes one now.

- **A resolved hand-off on a program terminal pointed at a command that only errors.** It offered
  `wait --done` for following the command that is still running; a `--cmd` terminal emits no
  completion marks and `wait` rejects that flag outright. It now offers `wait --idle`, which is
  the same advice the rejection itself gives.

- **The documentation site had not deployed since 2026-08-01.** The Docs workflow ran
  `npm audit --audit-level=moderate` ahead of the build, a transitive dependency picked up an
  advisory with no published fix, and because the audit gates the build every deploy stopped with
  it — so 0.4.0, 0.5.0 and 0.5.1 never reached the site. Everything with a fixed version is now
  pinned through `overrides`, and the gate is a script that still fails on anything actionable but
  accepts a short list of reviewed exceptions, re-checking on every run that each one is still
  genuinely unfixable and still reported. An exception that cannot expire is what turns one stuck
  advisory into a month of silent non-deployment.

## [0.5.1] - 2026-08-26

### Added

- **A one-line installer at the top of the README**, for both platforms it can serve:

  ```
  curl -fsSL https://raw.githubusercontent.com/treeleaves30760/pairmux/main/install.sh | sh
  irm  https://raw.githubusercontent.com/treeleaves30760/pairmux/main/install.ps1 | iex
  ```

  The POSIX one is the installer that already shipped, promoted out of the last subsection of the
  install chapter into the first thing anyone reads. The PowerShell one is new and does not pretend
  to install a Windows binary: tmux has no Windows build, so it finds WSL, checks it has a
  distribution and something to download with, and runs the POSIX installer inside it — refusing
  with the command that fixes it rather than half-installing. Configure it through
  `PAIRMUX_VERSION` / `PAIRMUX_WSL_DISTRO` / `PAIRMUX_INSTALL_DIR`, since a piped script takes no
  arguments.

  Both are checked in CI now: the PowerShell one is parsed and analysed on every push, because a
  syntax error in a script people run as `irm ... | iex` is a syntax error in their terminal.

### Changed

- **The `pairmux.v1` journal gained an event type in 0.5.0 without the release saying so.**
  `index.jsonl` now also carries `sent`, recorded when `send` delivers input. Anything parsing that
  file against a closed set of `created | cmd_start | cmd_end | note` should accept it. It stores
  only the shape of a send (`text+enter`) and never its content — a human answering a handoff types
  the credential through `send`, and that file outlives the screen. The journal layout in the
  concepts documentation now lists the full vocabulary.

### Fixed

- **Documentation still said a note is marked seen only by a completed `run`.** Since 0.5.0 a `send`
  marks it seen too, which is the whole reason a driving loop over a long-lived program terminates;
  the human-collaboration guide described the old rule and would have led anyone reasoning from it
  to the wrong conclusion about why their wait returned.


## [0.5.0] - 2026-08-26

This release is about one workload: an agent driving other agents, with a human able to step into
any of them. Every change below came out of running that end to end against real Claude Code and
Codex terminals and fixing what broke.

### Added

- **A terminal that holds the keyboard is now recognised as waiting for input.** A pager, an editor,
  an ssh session at a remote prompt, another agent's terminal UI — all of them turn `ICANON` off and
  then say whatever their author chose, which left them invisible to both the line-discipline check
  and the pattern list. `ICANON` off is itself a declaration that the program reads keystrokes, so a
  program that has claimed the keyboard, printed nothing, and is running no code at all has nothing
  left to be doing but waiting on it. Whether it is running is asked of the kernel — `KERN_PROC_TTY`
  plus Mach task info on macOS, `/proc` on Linux — never of the screen. Measured against the
  previous release: a raw-mode prompt in an invented script went from a 15s timeout reported as
  `running` to `awaiting-input` in 2.5s, vim from invisible to 2.3s, and Claude Code's own trust
  prompt and input box to 2.5s and 1.4s.

  It is reported as an inference, not a recognition, because "running nothing" is not "blocked on a
  read": a TUI waiting on the network looks identical. The reply says so and offers `peek --screen`
  first.

- **`wait` accepts several terminals** (`pairmux wait a,b,c` or `pairmux wait a b c`) and ends on the
  first to satisfy a condition, naming it in the reply. Waiting on five sub-agents was five processes
  polling five deadlines, none of which could wake the others.

- **`wait --note`** resolves on a note event and nothing else. A shell terminal completes commands and
  `--done` can wait for the mark; a terminal holding an agent's UI never completes anything, so the
  only honest turn boundary is one the pane itself declares. Have it call
  `pairmux note "$PAIRMUX_NAME" "..."` from a stop hook and the wait ends exactly there, with no
  screen-reading and no heuristics. `--human` keeps its handoff extras; `--note` is the primitive
  underneath, without `--human`'s habit of returning early on a terminal already sitting at a prompt.

- **Nested layers.** Each pane is now handed its own tmux endpoint, so a pairmux run inside a pairmux
  terminal builds its own layer. Everything pairmux scopes is already keyed by socket, so this
  separates the session, the state directory, the name grammar and the write locks in one move:
  three layers can now each have a terminal called `build`. `ls` marks a terminal driving a layer
  with `[layer:SOCKET]` and spells out the command to descend into it.

### Changed

- **`kill` tears down the nested layers a terminal was driving**, deepest first, and reports which
  endpoints went with it. Each layer is its own tmux server, so a grandchild does not die with its
  parent's; left behind, a sub-agent keeps running and keeps spending, unlisted at every layer anyone
  would think to look at.

- **`send` takes a short lock of its own.** Not the write lock — that means "a command is running
  here", which is exactly when an interactive answer most needs to get through — but one that stops
  two senders interleaving keystrokes into a line belonging to neither. No lock reaches a human at a
  keyboard, so when one is attached and watching that window, `send` now says you are sharing its
  input line.

- **A terminal that has been quiet mid-line but is burning CPU is no longer called a question.** The
  weakest inference now asks the kernel before it speaks: `printf 'Building... '` followed by real
  work used to be reported as `awaiting-input` after ten seconds.

- **`awaiting-input` on a terminal held by a full-screen program no longer suggests `--done`.** There
  is no command underneath it to complete, so that hint blocked until the program itself exited —
  for an agent's UI, never. It now points at `--screen` and `--pattern`.

### Fixed

- **`wait --human` replayed the same note forever on a terminal driven by `send`.** A note counted as
  answered only once a command completed, and a terminal holding a long-lived program completes
  none, so every wait after the first returned the first note instantly and an agent looping on
  "instruct the sub-agent, wait for its reply" never blocked at all. Delivering input now counts as
  answering it, which is what it always meant.


## [0.4.0] - 2026-08-10

### Changed

- Prompt detection now reads the pane's terminal, not just the words on it. Echo suppressed while
  the kernel is still assembling a line is exactly what `getpass()` does — and what sudo, ssh, git,
  gpg, pinentry and npm therefore do — so a credential prompt is identified as one whatever
  language it is written in and whichever tool asked, including tools no pattern covers. Of
  eighteen real prompts, the pattern list recognised twelve; the ssh host-key question, terraform's
  `Enter a value:`, `[yes/No]`, `Username:` and a type-the-name confirmation were all invisible,
  which meant the terminal sat at `running` and a handoff over one could only end in a timeout.
  Every one of them is now detected, and every echo-suppressed prompt is refused rather than
  guessed at — the case where guessing wrong is worst is the one case that is now certain rather
  than heuristic.

  Wording remains a second source of evidence, and still promotes a prompt to secret for tools that
  ask in plain sight. A terminal that only goes quiet mid-line is reported as a third, weaker kind:
  it is how an unrecognised question surfaces at all, but it also describes a command that printed
  `Building... ` and went to work, so it needs ten seconds of silence and its reply says to look
  before answering and offers `--done` for carrying on. `run` is unaffected below that threshold,
  and never kills anything either way.

  The reading costs one ioctl on a device recorded at creation — no subprocess and no tmux
  round-trip — because several agents watching one terminal each pay for every poll.

### Fixed

- A program terminal could lose the first thing it printed. tmux starts a pane's command as soon as
  the window exists, which is before `pipe-pane` can be attached, so a program whose opening act is
  a prompt could print into a window nothing was recording and then sit there invisible for its
  whole life. Linux lost that race routinely while macOS won it. The pane now holds on a FIFO until
  the journal is capturing, turning the race into an ordering; the holding shell `exec`s the real
  command, so what runs in the pane, what `pane_current_command` reports, and how the terminal dies
  are all unchanged.

- The release job validated every credential except the one it used last. The
  Homebrew tap token was first exercised after PyPI — which cannot be
  republished for a tag — and after the GitHub release went public, so v0.3.0's
  `403 Resource not accessible by personal access token` could only surface in
  the one position where recovery has to be manual. The preflight now proves
  the tap token can reach the cask for stable tags, before anything publishes,
  and a manual **Tap credential** workflow proves read *and* write after a
  rotation: only Actions can read the secret, so a value mistyped into
  `gh secret set` is otherwise invisible until a release depends on it.

## [0.3.0] - 2026-08-09

### Added

- `pairmux wait <name> --done` blocks until the terminal's running command finishes — or until the
  next one does, if the terminal is idle right now — and reports its `exit_code`. `wait` takes no
  lock and records nothing, so any number of agents can hold a `--done` wait on one terminal and
  every one of them wakes on the same completion mark: a completion broadcast with nothing to
  register with and no daemon involved. It also covers a command a human typed into the pane
  directly. Shell terminals only; a `--cmd` program terminal emits no completion marks and gets
  `E_BAD_ARGS` with a workable alternative.
- `detect.CompletionWatcher`, a pollable form of the C-correlated completion detection `run`
  already used. `wait` has to watch a completion alongside notes, patterns and quiescence, so it
  drives the watcher from its own loop instead of blocking inside one.

### Fixed

- `wait --human` could only end in its own timeout. The handoff the docs teach — hit a secret
  prompt, `wait --human --notify`, let a human type the password in the pane — resolved *only* on a
  `pairmux note`, and a human who answers the prompt writes nothing to the journal: attaching
  records no event, and typing into a pane is not one either. The command would finish and the
  agent would keep blocking for the full 300s. `--human` now also resolves when the *human* is
  finished: the prompt is answered and the terminal is visibly moving again (`status: running`,
  whose `next` offers `--done` for following the command the rest of the way), or the command
  finishes outright (`status: done` with its `exit_code`). Reporting resumption rather than
  completion is the point — a password answered at second two can be followed by a five-minute
  migration, and the agent is released at second two. A rejected answer that re-prompts keeps the
  wait blocked, because the terminal is still awaiting input. A completion that landed before the
  wait started resolves it immediately, the same way an unseen note already does — an agent that
  hands off, does other work, and only then waits is not left blocking for a human who has gone.
- Adding `--idle` to `wait --human` was not a workaround: `awaiting-input` counts as a terminal
  state for an idle wait, so it returned instantly with the very prompt being handed off, and the
  agent's only move was to hand off again. A prompt no longer resolves a `--human` wait at all.
- A timed-out wait's retry hint dropped every condition flag: `wait <name> --human --notify` came
  back suggesting a bare `wait <name> --timeout 2x`, which at the handoff prompt is an idle wait
  that returns `awaiting-input` instantly — so an agent following its own `next` spun instead of
  waiting. The hint now reproduces the wait exactly (`--idle`/`--pattern`/`--done`/`--human`/
  `--notify`) with double the deadline, floored at 300s for a handoff so it cannot undercut the
  skill's own rule, and a `--human` timeout leads with "the human has not answered yet — do NOT
  type the secret".
- A handoff is released by the human's answer, not by their keystrokes. Typed characters echo into
  the journal one at a time, and an echoed answer stops the last line looking like a prompt well
  before the human commits to it — so "output appeared past the prompt" alone reported a human
  who was still deciding as a human who had finished. The line the prompt sat on must now be
  terminated (the newline an Enter produces, echoed by the tty or written by the program) before
  any verdict is reached, and the verdict is then held briefly so a rejected answer's re-prompt
  wins over the echo that preceded it.
- A resolved `--human` handoff returns no `output`. The span it would quote is the span a human was
  summoned to type into, so a program that echoes what it should not — or a secret prompt the
  heuristics never recognized — would have put the credential straight into the agent's context.
  The agent gets the fact and the exit code, and `peek`s if it wants the output.

## [0.2.0] - 2026-08-01

### Added

- `pairmux prune [name] [--older-than 7d] [--dry-run]` reclaims retained journals: dead terminals'
  state directories and `.prev` rotation archives (including orphaned ones), never a live
  terminal's journal, and never a directory whose write lock is held. This is the documented exit
  for `kill`'s retain-the-journal default; `kill` and the large-journal guard now teach it.
- `doctor` reports the bytes retained under the state namespace with the largest terminal
  directories, and suggests `prune` once the total passes the large-journal threshold.
- The large-journal warning is now also appended to `wait` replies. Program terminals (dev servers,
  `tail -f`) are driven by `send`/`wait`/`peek` and previously never saw the guard even though they
  grow journals the fastest.

### Changed

- README, the docs site, and the Agent Skill now lead with what only pairmux provides — a real PTY
  for interactive programs, persistent shell state, live human handoff, and shared observation —
  and include an explicit "when to use it and when not to" table that sends short commands to the
  agent's own shell tool and plain long non-interactive commands to the harness's background mode.
  The install docs now cover the live signed APT repository (pairmux-apt) instead of calling it
  unavailable, and state the tmux ≥ 3.2 requirement up front.
- Secret-prompt recognition covers far more than English password prompts: PIN, OTP/MFA/2FA,
  verification/security/access codes, API/encryption/private keys, tokens and client secrets, plus
  the standard sudo password translations (zh-TW/zh-CN 密碼/密码, de Passwort, fr mot de passe,
  ja パスワード, es contraseña, pt senha, ko 암호, ru пароль) and fullwidth-colon endings.
  Multi-option confirmations (`[y/N/a]`, `(y/N/q)`) are now recognized too. A new
  `PAIRMUX_SECRET_PROMPT_RE` environment variable extends — never replaces — the builtin patterns;
  `doctor` validates it. Documentation now states plainly that recognition is best-effort and that
  a known credential prompt sitting quiet at `running` should be treated as a handoff candidate.

- A Homebrew cask (binary + man page, `depends_on formula: tmux`, quarantine-stripping postflight)
  is staged in the GoReleaser configuration, and the channel is now **active**: the release
  workflow preserves the rendered cask during validation and pushes `Casks/pairmux.rb` to the
  `treeleaves30760/homebrew-pairmux` tap after the release goes public (prereleases skipped,
  content read back and byte-compared). RELEASING.md documents the wiring, and the APT channel is
  recorded as live via the pairmux-apt repository.

### Fixed

- Documentation builds pick up the patched `fast-uri` release and override the vulnerable
  transitive `brace-expansion` versions with 5.0.9; `npm audit` reports zero known
  vulnerabilities again.
- The commit-subject validator pins `LC_ALL=C` so its `[a-z]` pattern brackets match bytes rather
  than locale collation. Under locales such as `zh_TW.UTF-8` the ranges also matched uppercase
  letters, silently accepting invalid subjects (and failing `--self-test`) on contributor machines
  while CI's C locale rejected them.
- `run` now takes the command as exactly one argument, matching the MCP `pairmux_run` contract.
  The previous variadic form re-joined tokens on single spaces and typed the result into the shell,
  silently discarding quoting the caller's shell had already consumed (`pairmux run t git commit -m
  "two words"` committed with the message `two`). Multiple command tokens now return `E_BAD_ARGS`
  with a hint that reconstructs the correctly quoted single-argument command.

## [0.1.1] - 2026-07-20

### Changed

- PyPI wheels now use a dedicated Markdown project description with copyable installation and
  quickstart commands, precise platform requirements, Agent Skill and MCP entry points, and links to
  the documentation, changelog, and issue tracker. Core Metadata also advertises tmux as an external
  requirement and adds discovery keywords; the release workflow rejects wheels whose description
  fails PyPI's strict renderer check.
- The README and documentation now use reproducible JSON examples, distinguish direct `.deb`/`.rpm`
  downloads from the not-yet-implemented APT repository, and document prompt detection, future-only
  pattern waits, program terminals, notes, and human handoff without overstating their guarantees.
  The note command's self-teaching hint now distinguishes `run`/`peek` note fields from
  `wait --human`'s `output` result, and the nested-tmux attach hint no longer recommends an impossible
  cross-server `switch-client`.

## [0.1.0] - 2026-07-20

### Fixed

- Tag releases now build the complete GoReleaser archive/package/checksum set once, verify and preserve
  those exact bytes with the four wheels, then promote them without recompilation. GitHub remains a
  draft until PyPI succeeds, tag commits and workflow syntax are checked, and concurrent runs serialize.
- The wheel builder recognizes GoReleaser's dotted arm64 variant directories such as `v8.0`, validates
  both Mach-O architecture/deployment targets and ELF64 architecture, and rejects a binary whose
  native header does not match its wheel platform tag. Only canonical three-part SemVer tags are
  accepted; supported prerelease tags are normalized to PEP 440 wheel metadata.
- `install.sh` now stages the verified binary beside its destination and atomically renames it, replacing
  a pre-existing symlink instead of following it; it also requires the installed version to match the tag.
- Unsigned and unnotarized Homebrew casks are no longer advertised or published. That channel remains
  deferred until macOS signing and a real Gatekeeper installation test are available.
- Terminal names and tmux socket labels are validated before any filesystem or tmux operation. State
  now lives in an endpoint-specific hash of canonical `TMUX_TMPDIR`, uid, and socket label, preventing
  traversal and cross-server metadata collisions while retaining an in-place, non-migrating fallback
  for the historical conventional default-socket layout.
- Concurrent terminal creation uses a per-name reservation; journal preparation and command dispatch
  now close their failure paths so a partial tmux operation cannot leak a pane or leave a permanent
  `E_BUSY` command record.
- Fish 4+ uses its native OSC 133 integration. Fish installations that emit no ready mark degrade to
  the sentinel path using fish's `$status`, rather than the POSIX-only `$?` expansion.
- `wait --idle` now treats output silence as a prompt to refresh terminal state, not as proof that a
  command completed. Quiet running commands continue waiting; prompts and dead panes surface their
  actual status.
- Managed-pane discovery now uses a printable tmux format separator. Alpine's C locale can sanitize
  control-character tabs into underscores, which previously made a newly created live pane look dead.
- Bounded `peek` and default-`log` responses now report skipped raw prefixes as
  `truncated.omitted_bytes` and provide the executable `pairmux log NAME --range 1:end` recovery.
  Explicit `log --grep`, `--range`, and `--cmd` selections read the complete requested history;
  `--range A:end` selects through the final shaped line.
- Documentation builds override vulnerable transitive `serialize-javascript` and `uuid` releases
  with patched versions; `npm audit` now reports zero known vulnerabilities.

### Added

- `pairmux mcp serve` exposes the existing terminal commands as typed MCP `2025-11-25` stdio tools,
  preserving each `pairmux.v1` envelope as structured and text content without invoking a wrapper shell.
- `pairmux skill install` embeds the canonical Agent Skill and installs it atomically for Claude Code,
  Codex, Gemini CLI, Cursor, OpenCode, GitHub Copilot, Windsurf, Kiro, Amp, or the cross-agent
  `agents` location. Codex and `agents` share the standard `~/.agents/skills` destination, and
  `--target all` updates each existing agent directory only once.
- Terminal lifecycle and core loop: `pairmux new` (optional `--name`, `--cwd`, `--cmd`) opens a
  tmux-backed terminal; `run` blocks for command completion; `peek` returns a bounded recent view;
  `send` delivers interactive input; `log` returns a bounded recent view or complete explicitly
  selected history with `--cmd`, `--grep`, and `--range A:B`/`A:end`; `ls` lists status and activity;
  and `kill` ends terminals while retaining their journals.
- `wait` family: `pairmux wait <name>` blocks until the shell is truly idle (`--idle MS`, the default),
  a regex matches new output (`--pattern RE`), or a human note arrives (`--human`), with `--timeout`
  and a `--notify` desktop ping.
- Notes and human handoff: `pairmux note <name> <text>` records a message that surfaces in the
  driving agent's next `run`/`peek` envelope; `wait --human` instead returns `human-done` with the
  note text in `output`.
- Awaiting-input detection: a quiet command whose last screen line matches an interactive prompt
  (`[y/N]`, `password:`, pager `--More--`/`(END)`, "press any key") makes `run` return
  `awaiting-input` before its overall timeout. Password/passphrase/passcode prompts are classified as
  secrets and answered with a human-handoff hint rather than a guess.
- Human-facing commands: `pairmux attach [name]` takes over the live tmux session; `pairmux watch [--interval 2s]` renders a self-refreshing dashboard; `pairmux doctor` probes tmux version, per-shell completion tier, state-dir writability and the notification backend.
- Completion detection: injected OSC 133 integration for bash/zsh and native fish 4 marks are the
  primary signal; a shell-specific sentinel marker is the fallback. `doctor` distinguishes the
  diagnostic `hooks-no-C` tier from the stored terminal modes (`hooks` or `sentinel`).
- Journal and locking: each terminal streams raw output through `tmux pipe-pane` into a per-terminal
  journal (`raw.log` + `index.jsonl`, mode 0600); reads are lock-free, writes take a per-terminal
  writer `flock` and return an `E_BUSY` envelope naming the holder when contended. Attaching is a
  native tmux operation and records no event; humans leave an explicit `note` when handing back.
- Output shaping and `pairmux.v1` JSON envelopes: every non-interactive command replies through a
  self-describing envelope (`--json`) carrying `status`, ANSI-stripped and carriage-return-collapsed
  `output`, `truncated` recovery metadata when output is elided, `notes`, ordered `next` hints, and
  stable `error.code` values (`E_NO_TERMINAL`, `E_EXISTS`, `E_BUSY`, `E_DEAD`, `E_BAD_ARGS`,
  `E_TMUX`, `E_INTERNAL`).

[#7]: https://github.com/treeleaves30760/pairmux/issues/7
[Unreleased]: https://github.com/treeleaves30760/pairmux/compare/v1.20.0...HEAD
[1.20.0]: https://github.com/treeleaves30760/pairmux/compare/v1.19.0...v1.20.0
[1.19.0]: https://github.com/treeleaves30760/pairmux/compare/v1.18.0...v1.19.0
[1.18.0]: https://github.com/treeleaves30760/pairmux/compare/v1.17.0...v1.18.0
[1.17.0]: https://github.com/treeleaves30760/pairmux/compare/v1.16.0...v1.17.0
[1.16.0]: https://github.com/treeleaves30760/pairmux/compare/v1.15.1...v1.16.0
[1.15.1]: https://github.com/treeleaves30760/pairmux/compare/v1.15.0...v1.15.1
[1.15.0]: https://github.com/treeleaves30760/pairmux/compare/v1.14.0...v1.15.0
[1.14.0]: https://github.com/treeleaves30760/pairmux/compare/v1.13.1...v1.14.0
[1.13.1]: https://github.com/treeleaves30760/pairmux/compare/v1.13.0...v1.13.1
[1.13.0]: https://github.com/treeleaves30760/pairmux/compare/v1.12.0...v1.13.0
[1.12.0]: https://github.com/treeleaves30760/pairmux/compare/v1.11.0...v1.12.0
[1.11.0]: https://github.com/treeleaves30760/pairmux/compare/v1.10.0...v1.11.0
[1.10.0]: https://github.com/treeleaves30760/pairmux/compare/v1.9.0...v1.10.0
[1.9.0]: https://github.com/treeleaves30760/pairmux/compare/v1.8.0...v1.9.0
[1.8.0]: https://github.com/treeleaves30760/pairmux/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/treeleaves30760/pairmux/compare/v1.6.1...v1.7.0
[1.6.1]: https://github.com/treeleaves30760/pairmux/compare/v1.6.0...v1.6.1
[1.6.0]: https://github.com/treeleaves30760/pairmux/compare/v1.5.1...v1.6.0
[1.5.1]: https://github.com/treeleaves30760/pairmux/compare/v1.5.0...v1.5.1
[1.5.0]: https://github.com/treeleaves30760/pairmux/compare/v1.4.0...v1.5.0
[1.4.0]: https://github.com/treeleaves30760/pairmux/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/treeleaves30760/pairmux/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/treeleaves30760/pairmux/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/treeleaves30760/pairmux/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/treeleaves30760/pairmux/compare/v0.6.0...v1.0.0
[0.6.0]: https://github.com/treeleaves30760/pairmux/compare/v0.5.3...v0.6.0
[0.5.3]: https://github.com/treeleaves30760/pairmux/compare/v0.5.2...v0.5.3
[0.5.2]: https://github.com/treeleaves30760/pairmux/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/treeleaves30760/pairmux/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/treeleaves30760/pairmux/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/treeleaves30760/pairmux/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/treeleaves30760/pairmux/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/treeleaves30760/pairmux/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/treeleaves30760/pairmux/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/treeleaves30760/pairmux/releases/tag/v0.1.0
