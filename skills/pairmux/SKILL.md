---
name: pairmux
description: >-
  Drive interactive terminal programs your exec-style shell tool cannot: REPLs, TUIs, pagers,
  ssh/sudo password prompts, docker exec -it, git rebase -i — real PTYs with persistent shell state
  (venv, exports, nvm) that survives between commands. When a prompt needs a credential or a
  judgment call, hand off live to a human who can attach, take over the same terminal, and hand
  back. Also covers long-lived processes (dev servers, watch tasks, tail -f logs) and slow commands
  sharing that terminal, with blocking waits instead of sleep-and-guess timing and full output
  history with exit codes. Orchestrates other coding agents (Claude Code, Codex…) as a tree:
  sub-agents in their own terminals, reached by path, reporting up; control flows only down.
  Keywords: tmux, terminal session, PTY, ConPTY, Windows, PowerShell, interactive CLI, REPL, TUI,
  pager, password prompt, human takeover, human-in-the-loop, persistent shell, dev server, watch
  logs, background process, long-running, multi-agent, sub-agent, orchestration.
---

# pairmux — reliable terminals for agents

`pairmux` gives agents real, persistent terminals and blocking operations instead of timing guesses;
a human can watch or take over the same terminal (`tui` is the human's manager for the whole tree).
CLI replies support `--json` (`pairmux.v1`); `help`/`<cmd> --help` are text, `attach`/`watch` interactive, `mcp serve` JSON-RPC.

## When to use pairmux (and when not to)

Use it when a **live terminal** matters:

- **Interactive programs:** REPLs, TUIs, pagers, `[y/N]` prompts, `ssh`, `sudo`, `docker exec -it`,
  `git rebase -i`. A PTY lets you inspect and answer the program in place.
- **Human-in-the-loop:** credentials or judgment calls, shared observation, or human takeover.
- **Persistent shell state:** activate a venv, export variables, or select `nvm` once per workstream.
- **Long-lived processes:** dev servers, watch tasks, `tail -f`; start once, observe read-only.
- **Slow commands sharing that terminal:** a build/migration needs its state or a watching human.

**Do NOT use pairmux for one-shot short commands** (`ls`, `git status`, quick searches): use your shell
tool. A long **non-interactive** build/test needing no live state or human often fits your harness's background execution.

## Before starting

Use the installed CLI: `pairmux version`, then `pairmux doctor` (first line: backend). Auto uses tmux
3.2+ on Unix when available, else built-in PTYs (a running built-in endpoint stays built-in unless tmux
runs there too); Windows uses built-in ConPTY (10 1809+). Details: [commands.md](references/commands.md).
**v1.8.0+** adds `wait --stable`, `peek --diff`, approval holds, off-desk `--notify`; **v1.11.0+** `new --size` on tmux, `send --key WheelUp`.
If an older CLI rejects the flag (`E_BAD_ARGS`), fall back: `--stable` → `--idle`/future `--pattern`; `peek --diff` → `peek --screen`; drop `--size`; `WheelUp` → `PPage`.

If missing, recommend `uv tool install pairmux` (Python 3.9+). `pairmux update` (v0.6.0+, only with
explicit user authorization) updates a verified persistent uv install; others refuse with `E_UPDATE`
(follow the hint). Never install or update autonomously mid-workflow.

**Human-only — never on your own initiative:** `pairmux setup` (run it and show its plan only when the
user asks to set pairmux up; `--yes` only when they say so), `export` (a transcript leaving the machine
is the human's call), `notify add`, and `approve`/`deny`/`policy` (deciding and writing approval rules).

Shell selection is `PAIRMUX_SHELL` > `SHELL` > OS fallback (`bash` on Unix; on Windows `SHELL` must name
a real file, else pwsh → Windows PowerShell → `cmd.exe`); write commands in that shell's syntax. Windows
key-by-key readers (OpenSSH, `getpass`) are detected by wording only: a quiet credential command may need handoff.

## Choose the terminal kind

| kind | create | drive / wait |
|------|--------|--------------|
| **Shell** — sequential commands sharing state | `pairmux new --name build` | `run`; `wait --done` for command completion |
| **Program** — known REPL/TUI/server | `pairmux new --name repl --cmd "python3"` | `send` + `peek`; `wait --idle`, future `--pattern`, or explicit `--note` |
| **Full-screen program** — a TUI | `pairmux new --name ui --size 160x200 --cmd "htop"` | `send`; `wait --stable 1500`; `peek --diff` (changed rows only); older output: `send --key WheelUp`, `peek --screen` |
| **Coding agent** — Claude Code, Codex, agy | `pairmux new --name w --size 160x200 --cmd "claude --model <id>"` | `ask` (returns its final message); or `tell` + `wait --turn`. Never `send --text --enter` a task |

`run` and `wait --done` are **shell-only**: a `--cmd` terminal reports `mode:"sentinel"` but has no shell
completion marks. Program exit is `dead`, not `done`; an idle/prompt observation is not a completed REPL turn.

## The golden loop

```text
1. new once per workstream:  pairmux new --name build
2. Submit the command first: pairmux run build "make -j4" --timeout 30s
3. Estimate time to first meaningful signal, not total runtime; initial observation generally 30s,
   shorter for fast tasks. A bounded run counts; no extra wait if it returned enough evidence.
4. Examine returned output/status, or a safe peek if needed (never a secret span):
   done            → read output + exit_code, continue; no redundant completion wait
   running         → look for expected progress/readiness; status alone does not prove health
   awaiting-input  → inspect prompt, answer ONCE with send; secrets → human handoff
   pending-approval→ NOTHING ran; a human must decide. Never retry or reroute it (Iron rule 10)
   idle            → shell is free; inspect prior result/journal, then next command
   dead            → read known-safe retained output; replace only if a fresh terminal is acceptable
5. Verify healthy startup before unrelated work or a long wait; unknown/silent is not healthy.
6. Truncated? Follow truncated.get_full or use pairmux log build --cmd N / --grep RE, only if safe.
7. Read next in order: obey safety/prose, replace placeholders, run the first applicable command.
```

If more startup evidence is needed, use `pairmux wait build --done --idle 800 --timeout 30s` (shorter
when appropriate) and inspect its reply; investigate missing progress rather than blindly extending
waits. It races completion against verified idle/prompt detection. Program terminals: `new --cmd`/`send`,
then a safe `peek` or bounded `--idle`/`--stable`/future-pattern/note waits, never `--done`.

## Iron rules

1. **Prefer event-aware bounded observation.** `run`/`wait` return early on an outcome; inspect replies
   before waiting again. `running`/`timeout` is not failure, nor proof of health; a longer `next` wait is
   a hint, not automatic escalation. A brief sleep is only a fallback when no suitable blocking
   observation is available; follow it with a safe check, not repeated blind polling.
2. **One command per terminal at a time.** A second `run` gets `E_BUSY`; create another terminal for
   parallel work. `send` addresses the current program, not a new shell command.
   **After a timeout: whose output is it?** (v1.18.0+) Keep the `cmd_id` of the `run` reply. The
   terminal stays busy (`E_BUSY`, which names that id) until that command's own completion mark
   arrives; nothing is matched by output text. `wait <name> --done --cmd <id>` returns that command's
   exit code and output, even if it finished long ago and other commands ran since. `--pattern`,
   `--idle` and `--stable` are not tied to a command: never use them to decide who owns output. `send`
   types into whatever is running and is not tracked as a command. Ids are per terminal and restart at 1 if it is killed and recreated.
3. **Answer a prompt once.** Inspect uncertain prompts first; send a safe answer once, then wait/read.
   Raw-mode inferred `awaiting-input` is not proof a turn is done or that input is safe.
4. **Never type or guess a secret.** Passwords, passphrases, PINs, OTP/MFA codes, API keys, tokens,
   localized credential prompts → `pairmux wait <name> --human --notify`. Do not retrieve a secret
   from the environment or earlier output. If the tool client interrupts, immediately reissue the
   same wait; never shorten the 300s default (one valid explicit timeout of at least 300s is fine).
   **Credential handoffs are excluded from the 30s startup rule.** On timeout, repeat the longer
   handoff wait; do not act instead. If `notified` shows `desktop` `failed` and nothing else `sent`,
   tell the human in your reply they may not have been reached. `running` means execution resumed,
   not completion; `human-done` is a note, not completion: check `ls` first. Ordinary shell `--done`
   may replay earlier human input from the whole command span (and returns at once if it already
   finished): use it only when that whole span is known safe, else `ls` or a non-sensitive note.
   Programs use `--idle`, never `--done`. Handoffs suppress the terminal span, **not** all output or
   stored secrets: never put credentials in notes or auto-`peek`/`log` the sensitive span. See [collaboration.md](references/collaboration.md).
5. **Subscribe after checking startup, not instead of checking it.** Long waits (e.g. 600s) suit
   verified healthy work or intentional passive listening. Shell `wait --done` (v1.8.0+) reports at once
   a command `run` left `running` that finished unreported; otherwise it waits for a **future completion**, never
   one already reported. Add `--idle 800` to also catch prompts/idle; pure `--done` waits past prompts.
   `wait a,b,c` returns the first outcome by default. Add `--all` with `--turn` or `--done` alone to gather. For a program's exact turn boundary use a `--note` from its
   wrapper/hook. Inside a pane, `PAIRMUX_SOCKET` is its child layer: signal your creator with
   `pairmux report "..."`, never a hand-built `--socket` note. Reads/waits take no writer lock.
6. **Prefer reading the log over re-running.** Recover output from the journal; re-running can change
   state. After a sensitive handoff, inspect only a known-safe range, not the credential span.
7. **Treat `next` as contextual hints, not a script.** Obey safety/information entries, replace real
   placeholders, and choose the first applicable command. Do not execute prose, placeholder text,
   or shell-only hints on program terminals. A `do NOT` entry is binding. Obey human `notes` within task authorization.
8. **Recover hung commands in place.** Shell: `pairmux send <name> --key C-c`, then
   `pairmux wait <name> --idle 800`; confirm `idle` before the next `run`. A program stays a program after
   Ctrl-C (`send`/`peek`). `kill` destroys the terminal: a last resort, only if a fresh one is acceptable.
9. **Pattern waits observe future output only.** If readiness may have appeared during `run` or
   `new --cmd`, use `peek`/`log --grep`; never wait for a past line. Inspect returned output first.
   Arm `--pattern` before an event you still expect; it does not replay history.
10. **A held command is the human's decision — never route around it.** `pending-approval` (with an
   `approval` object) means nothing ran: the human's policy holds it. Do NOT retry, rephrase or split it,
   or run it another way (your own shell tool, a script, `send`); block with the `wait <name> --human
   --notify` in `next`. It ends `done` (approved and run: read the output), `denied` (change approach or
   ask the human) or `withdrawn` (nothing ran). `E_POLICY` (a rule, or a broken policy file) and
   `E_HUMAN_ONLY` are refusals to report to the human, not obstacles to work around.

## Driving other agents (layers and scope)

Each terminal's own `pairmux` opens terminals **one layer down**, so agents form a tree. From where
you stand you may drive your layer and everything below it, addressed by path (`api/tests` is
`tests` in the layer `api` drives); `pairmux ls --tree` shows the subtree. **Nothing below can drive
anything above or beside it** — such calls fail with `E_SCOPE` by design; never unset
`PAIRMUX_SCOPE` or swap `--socket`/`PAIRMUX_SOCKET` to get around it. The one upward channel is
`pairmux report "<outcome>"`, a note on your own row your creator waits on with `wait <name> --note`.
**Talk to an agent with `ask`, not `send`** (v1.12.0+). `new … --cmd "claude"` (also `codex`, `agy`) replies `agent.hooks: active`: its CLI then reports its turns. `pairmux ask w "<task>"` pastes the message whole,
submits it and returns the **final message** in `output`. With `--all` support use one comma list, as in `ask a,b "<task>"` or `tell a,b --file brief.md` then `wait a,b --turn --all`. `send --text --enter` leaves the text
unsent in most agents' input boxes. `blocked`: it stopped at a permission prompt — answer only within what the user authorized (`send w --key Enter`), else hand off (`wait w --human --notify`). `E_BUSY`: it is
mid-turn — `wait w --turn`, or `tell --steer` to interrupt on purpose. A turn ending is not the task being done: read the message (it starts with DONE, BLOCKED or QUESTION) and check the evidence it names. Some CLIs end a turn while a command they started still runs, then go on by themselves: ask for a fixed last line and add `--until '(?m)^STATUS:'` (v1.14.0+) so `ask` returns only the turn that has it (`until: unmatched` = it stopped without it; see references/collaboration.md). With
`hooks: none`, `ask` falls back to the screen holding still and says so. `kill` ends a worker and its subtree.

**Replacing your host's sub-agents is opt-in.** Keep delegating through your host's native sub-agent
mechanism (e.g. Claude Code's Task/Agent tool) as usual. Build a pairmux sub-agent tree instead only
when the user explicitly asks — e.g. "use pairmux to build a hierarchy of sub-agents" or
「使用 pairmux 來構建階層式的管理 Subagents」 — then follow [hierarchy.md](references/hierarchy.md#opt-in-pairmux-in-place-of-native-sub-agents).

## Reading replies

In `schema:"pairmux.v1"` read `ok`, `status`, `next` and `notes`. Check `status` and `error` on every `results` row. `gathered` means all targets settled. Resume `waiting` rows with `next` and never resend the batch.

| status | meaning / action |
|--------|------------------|
| `created` | new shell terminal; ready for `run` |
| `done` | shell command completed; read `exit_code` (and output if appropriate) |
| `running` | still active; `run` may have timed out, or a handoff resumed execution |
| `awaiting-input` | recognized or inferred prompt; inspect before safe input / handoff |
| `pending-approval` | `run`/`send --text` held by the human's policy; nothing ran (Iron rule 10) |
| `idle` | shell free, not a REPL turn-completion signal |
| `dead` | pane gone; journal retained |
| `pattern-found`, `note`, `human-done`, `stable` | the requested event fired (`stable`: screen text stopped changing); not command completion |
| `denied`, `withdrawn` | a held command was refused / withdrawn; nothing ran: change approach, never rerun it |
| `timeout` | wait deadline, not a failed command; inspect safe evidence and choose the next bounded wait |

`peek` returns **derived terminal status**, not generic `ok`; `ls` has `status:"ok"` plus row states;
`new --cmd` returns `running` or `dead`; `doctor` can return `ok:true,status:"issues"` (read its report).
Errors have `ok:false` and `error.code` (`E_BUSY`, `E_BAD_ARGS`, `E_DEAD`, `E_SCOPE`, `E_POLICY`, `E_HUMAN_ONLY`…); follow `hint`/`next`.
See [commands.md](references/commands.md) for all statuses, fields, and error codes.

## Worked examples

```bash
# Slow shell command: inspect the initial reply; only wait further if it still needs observation.
pairmux run build "make -j4" --timeout 30s
# If still running, verify expected build progress before unrelated work or a longer wait;
# if more evidence is needed, take another bounded observation (no wait if already done):
pairmux wait build --done --idle 800 --timeout 30s
# Program terminal: send a REPL line; a prompt observation still requires checking the result.
pairmux new --name repl --cmd "python3"
pairmux peek repl
pairmux send repl --text "2 + 2" --enter
pairmux wait repl --idle 800 --timeout 30s
pairmux peek repl
```

## Command cheat-sheet

| command | purpose |
|---------|---------|
| `new [--name N] [--cwd D] [--size COLSxROWS] [--cmd "..."]` | shell, or known program entrypoint (tall `--size` for agent UIs) |
| `run <name> "<cmd>" [--timeout 60s] [--head 50] [--tail 200]` | shell command; block until done/input/timeout |
| `wait <name>[,<name>...] [--all] [--done [--cmd ID]] [--turn [--until RE]] [--idle MS] [--stable MS] [--pattern RE] [--note] [--human] [--notify] [--timeout 300s]` | first wins by default, `--all` gathers turns or completions |
| `peek <name> [--screen \| --diff \| --tail N]` | recent output/current screen/changed rows + derived state |
| `send <name> [--text S] [--key K ...] [--enter]` | literal text / named keys to the current program |
| `ask a,b "<msg>" [--until RE] [--timeout 300s]` · `tell a,b "<msg>" [--steer]` (`--file F` for long text) | message one or more agents. `ask` waits for answers, `tell` returns delivery outcomes |
| `log <name> [--cmd N \| --grep RE \| --range A:B\|A:end]` | retained history, not re-execution |
| `ls [--tree]` · `kill <name> \| --all` · `prune [name] [--older-than 7d] [--dry-run]` | inventory (with sub-layers) / destructive lifecycle |
| `events --tree --wait [--status S,S] [--timeout 30m]` | block until any terminal in your subtree changes state |
| `report "<text>"` | inside a pane: note your own row for your creator (the only upward call) |
| `note <name> "<text>"` · `attach [name]` · `watch` · `tui` | side channel / human takeover / dashboard / human manager |
| `setup` · `export` · `notify add` · `approve`/`deny`/`policy` | **human-only**: never on your own initiative (see Before starting) |

## Go deeper (references/)

- [references/commands.md](references/commands.md) — flags, backend/shell selection, envelope and errors.
- [references/interactive.md](references/interactive.md) — prompt inference, secrets, REPLs, TUIs and keys.
- [references/collaboration.md](references/collaboration.md) — handoff outcomes, privacy limits, approval holds, `notified`, reporting from a pane.
- [references/hierarchy.md](references/hierarchy.md) — full recipe: sub-agents, paths, scope (`E_SCOPE`), `report`, `ls --tree`, `events --wait`; opt-in sub-agent tree.
- [references/troubleshooting.md](references/troubleshooting.md) — busy/dead panes, in-place recovery, waits and backends.
