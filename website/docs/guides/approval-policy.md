---
title: Approval policy
description: "Hold an agent's destructive commands, such as a force push or terraform destroy, until a person approves or denies them, using pairmux's handoff and notes."
---

# Approval policy

*v1.8.0+.* On v1.7.0 and older there is no policy file: `approve`, `deny` and `policy` are unknown
commands, and `run` and `send` never return `pending-approval`.

A handoff starts when a program asks for something, such as a password or a `[y/N]`. Many dangerous
commands never ask: `git push --force`, `rm -rf ~/projects`, `terraform destroy`, `kubectl delete`,
`DROP TABLE`. An approval policy is a short list of rules that pairmux checks before `run` types a
command, or before `send --text` sends text. When an `ask` rule matches, nothing is typed. The
command is held for a person to approve or deny, and the agent blocks on the same `wait --human` it
uses for any handoff.

The policy is off until you create the file. Without it pairmux behaves exactly as before.

## What this is not

This is a guardrail for agents that follow pairmux's instructions. It is not a sandbox, and it does
not protect against an agent that tries to get around it. The agent runs as your user, so it can:

- run the command through its own shell tool instead of pairmux;
- edit or delete the policy file, or point `PAIRMUX_POLICY` at another one;
- unset the environment variables that `approve` checks;
- split the command, put it in a script, or spell it so no rule matches.

Some input is never matched at all:

- anything a person types in an attached pane;
- commands inside a script: `./deploy.sh` is matched as the text `./deploy.sh`, not as what the
  script runs;
- input sent with `send --key`, which is keystrokes, not text;
- whatever a program terminal (`new --cmd`) does once it has started. Its own command line is
  matched when it is created (see below).

What the policy does reliably is catch the ordinary case: an agent that would have typed a force
push into a pairmux terminal is stopped and has to ask.

## Turn it on

```bash
pairmux policy init          # writes starter rules to ~/.config/pairmux/policy (see below)
pairmux policy               # shows the file and its rules
pairmux policy check "git push --force origin main"
```

```text
ask
command: git push --force origin main
rule:    ask \bgit\b.*\bpush\b.*(\s--force(-with-lease)?\b|...)   (/home/me/.config/pairmux/policy:13)
reason:  force push rewrites remote history
next:
  run would hold it until a human runs pairmux approve
```

`policy check` runs nothing. Use it to test a rule before relying on it.

### Where the file lives

| | |
|---|---|
| `PAIRMUX_POLICY` set | that file. It must exist: a missing file is an error, not "no policy". |
| otherwise | `policy` in the pairmux config directory: `$XDG_CONFIG_HOME/pairmux/` when that is an absolute path, else `%AppData%\pairmux\` on Windows, else `~/.config/pairmux/` (macOS included). A missing file, or no home directory to find it in, means no policy. |

There is one file per user. There is no per-project file.

### The format

One rule per line. Blank lines and lines starting with `#` are ignored.

```text
<action> <regexp>  #reason
```

- **`ask`**: hold the command until a person runs `pairmux approve` or `pairmux deny`.
- **`deny`**: refuse the command with `E_POLICY` and the reason. Nothing is held.
- **`allow`**: let the command through. An `allow` rule must match the **whole** command, as if it
  were written `^(?:regexp)$`. This means `allow rm -rf node_modules` cannot also let through
  `rm -rf node_modules; rm -rf ~`.

The regexp is Go [RE2](https://github.com/google/re2/wiki/Syntax) syntax. It runs from the first
non-space character after the action up to the first whitespace followed by `#`. The rest of the
line is the reason, which both the agent and the person see. To match a literal ` #`, write
` \#` or ` [#]`. `(?i)` at the start makes a rule case-insensitive. `ask` and `deny` match anywhere
in the text, so `cd x && terraform destroy` is caught too.

Rules are tried from the top, and the **first match decides**. Put `allow` exceptions above the
broader rule they carve out of.

The format is a line format rather than JSON because the file is mostly regexps, and JSON would
double every backslash. pairmux uses only the Go standard library, which has no TOML or YAML parser.

### A broken policy stops everything

If the file cannot be read, or any line is malformed (an unknown action, a missing or invalid
regexp), every `run` and `send --text` fails with `E_POLICY` and names the file and line. pairmux
never falls back to running unprotected. `pairmux policy` shows the error.

### The starter rules

`pairmux policy init` writes rules that hold:

| rule | held | not held |
|---|---|---|
| force push | `git push --force`, `-f`, `--force-with-lease`, `+branch` | `git push`, `--follow-tags` |
| recursive rm | `rm -r`/`-rf`/`--recursive` of `/`, `~`, `$HOME`, `$TMPDIR`, `*`, `.`, `..`, or any absolute path, including `/tmp`, `/tmp/`, `/tmp/*`, `/tmp/../etc`, `"$TMPDIR"` and `/tmp/x /etc` | relative targets: `rm -rf node_modules`, `rm -rf build/`, `rm -rf ./dist`; and a lone `rm` whose every target is inside a temp directory (below) |
| Kubernetes | `kubectl apply`, `delete`, `replace`, `patch`, `drain` | `get`, `describe`, `logs` |
| Terraform / OpenTofu | `apply`, `destroy` | `plan`, `plan -destroy`, `init` |
| SQL | `DROP TABLE/DATABASE/SCHEMA`, `TRUNCATE`, any case, in any client | `SELECT`, `truncate -s 0 file` |
| piping to a shell | `curl … \| sh`, `wget … \| sudo bash` | `curl … -o file`, `curl … \| jq` |
| disks | `dd … of=/dev/sd*`, `/dev/disk*`, `/dev/nvme*`, …; `mkfs` | `dd … of=/dev/null`, `of=disk.img` |
| permissions | `chmod -R 777` (either order) | `chmod -R 755`, `chmod 777 one-file` |

Deletes inside the temp directories are routine too. An `allow` line placed before the `rm` rule
lets through one plain `rm` command, with nothing chained to it by `;`, `&&`, `|`, `$(…)` or
backticks, when every target is a path below `/tmp/`, `/private/tmp/`, `/var/tmp/`, `$TMPDIR/` or
`${TMPDIR}/`, quoted or not. Examples are `rm -rf /tmp/build-cache`, `rm -rf "$TMPDIR/build"` and
`rm -rf /tmp/a /var/tmp/b /tmp/pmx-*`. Each target must name something below the temp directory,
no path component may be `.` or `..`, and `*` may only follow a name. So `/tmp`, `/tmp/`,
`/tmp/*`, `/tmp/../etc`, `/tmpfoo`, `"$TMPDIR"`, `/tmp/x /etc` and `rm -rf /tmp/x; rm -rf ~` are
still held, and so is `sudo rm -rf /tmp/x`. If `TMPDIR` is unset, `$TMPDIR/x` expands to `/x`, and
this rule cannot detect that.

Recursive deletes of relative paths are not held on purpose. Agents delete `node_modules`, `build`
and `dist` all the time, and a rule that stops them for every routine clean-up teaches people to
approve without reading. The commented-out lines at the end of the file show more rules you may
want, such as `git reset --hard` or `deny \bsudo\b`.

## The loop

**1. The agent runs a held command.** Nothing is typed into the terminal:

```bash
pairmux --json run deploy "git push --force origin main"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"pending-approval","terminal":"deploy","mode":"hooks","approval":{"id":"ce2aa9361fc7","kind":"run","command":"git push --force origin main","action":"ask","rule":"...","reason":"force push rewrites remote history","source":"/home/me/.config/pairmux/policy:13","requested_at":"2026-12-01T09:12:40Z","requester":"pid 4242, agent shell ($CLAUDECODE)"},"next":["a human must approve this first — do NOT retry it, and do NOT run it another way (your own shell, a script, send)","pairmux wait deploy --human --notify --timeout 600s   # wakes when a human decides"]}
```

The reply is `ok: true` and the exit code is 0, as for `running`. The status says the command has
not run. Any unseen notes go out with this reply.

A script must test `status`, not `$?`: pairmux's exit code says whether pairmux itself worked, and
`pending-approval`, like `running` and `awaiting-input`, exits 0 with `ok: true`.

```bash
out=$(pairmux --json run deploy "terraform apply -auto-approve")
echo "$out" | jq -e '.status=="done" and .exit_code==0' >/dev/null || { echo "not run: $out"; exit 1; }
```

**2. The agent blocks**, as the reply tells it to:

```bash
pairmux --json wait deploy --human --notify --timeout 600s
```

With `--notify`, the desktop notification says the terminal has a command waiting for your
approval, and an [off-desk push](./human-collaboration.md#reach-me-when-im-away) says the same and gives the
`pairmux approve deploy` and `pairmux attach deploy` commands. It never includes the command itself.

**3. A person sees it.** `pairmux ls` shows
`[approval: git push --force origin main, requested 2m ago]` on the row.
`pairmux watch` flags it `??`, and the TUI marks it ⚑. `pairmux events --status pending-approval`
reports new requests. In the TUI, select the row and press `y`. The dialog shows the exact command,
the rule, the reason, who asked, and how long ago it was requested. Press `y` to approve, `n` to deny (it asks for a
reason), or `esc` to decide later.

**4a. Approve.** From your own shell:

```bash
pairmux approve deploy --id ce2aa9361fc7
```

The command is typed into the terminal exactly as `run` would have typed it, as command N in its
journal. The agent's wait follows it to completion and returns what `run` would have returned. The
decision is in `notes`:

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"deploy","mode":"hooks","exit_code":0,"duration_ms":1840,"output":"...","notes":["approved by a human: git push --force origin main — running as command 7"],"next":["pairmux peek deploy"]}
```

`log deploy --cmd 7` works as for any command. An approved `send --text` has no command to follow:
the wait returns `status: approved` with the decision in `output`. (`approved` also comes back for a
`run` in the rare case the wait cannot find the command's start in the journal; `log --cmd` then
shows it.) If a command is still running in the terminal,
`approve` fails with `E_BUSY` and the request stays pending.

**4b. Deny.**

```bash
pairmux deny deploy "not on main — open a PR instead"
```

The agent's wait wakes with the reason:

```json
{"schema":"pairmux.v1","ok":true,"status":"denied","terminal":"deploy","mode":"hooks","output":"denied: git push --force origin main — not on main — open a PR instead","next":["do NOT retry it or run it another way; change your approach, or ask the human what to do instead","pairmux peek deploy"]}
```

## Who may approve

`approve` refuses (`E_HUMAN_ONLY`) when the process that runs it:

- is inside any pairmux terminal (`PAIRMUX_SCOPE` or `PAIRMUX_NAME` is set). The
  [scope](./agent-hierarchy.md) already limits such a process to its own layer and the layers below,
  which is where any request it could approve comes from;
- runs in an agent's tool shell (`CLAUDECODE`, `CODEX_SANDBOX`, `GEMINI_CLI`, `OPENCODE`);
- has no interactive terminal on stdin (a pipe or `/dev/null`).

`approve`, `deny` and `policy` are not MCP tools. These checks are about environment variables and
stdin, so they stop an agent approving its own request in the normal course of things. They are not
proof that a person is present.

A coordinating agent cannot approve its sub-agents' requests either. Only a person approves.

`deny` has no such check. It runs nothing, and it lets an agent withdraw a request it no longer wants.
A deny from an agent context (the same environment checks as above, without the stdin one) is never
recorded as a human's decision. It is recorded as `withdrawn`, its reply says `withdrawn`, and the
waiting agent's `wait --human` returns status `withdrawn`, with a `next` saying the human did not
refuse it:

```json
{"schema":"pairmux.v1","ok":true,"status":"withdrawn","terminal":"deploy","mode":"hooks","output":"withdrawn by an agent ($CLAUDECODE): git push --force origin main — not needed any more","next":["an agent withdrew the request before a human decided; nothing ran, and it was not refused by the human","do NOT run it another way; if it is still needed, run it again to ask the human","pairmux peek deploy"]}
```

## Details

- **One request per terminal.** While one is pending, every `run` and `send --text` on that terminal
  fails with `E_BUSY`. Otherwise a later `cd` or `export` could change what the approved command
  does. `send --key` still works, so an agent can still press `Ctrl-C`.
- **No expiry.** A request stays pending until someone decides on it, even after the agent's wait
  times out. An approval after that still runs the command. The agent sees the decision in the
  `notes` of its next `run` or `peek`, or from its next `wait --human`. Every place a person decides
  shows the request's age ("requested 12m ago"): `ls`, `watch`, the TUI hint line and dialog. JSON
  keeps the absolute `requested_at`. `approve` on a request older than an hour still runs it, and
  its reply starts with `NOTE: this request was made 3h ago`.
- **The TUI is gated too.** A line you send with `i`, or a `run`/`send` from the `:` command line,
  goes through the same policy, and a matching one is held; press `y` on the row to approve it.
- **`--id`** pins the request you read. If it was decided and replaced in the meantime, `approve`
  and `deny` refuse instead of acting on the new one. The TUI always passes it.
- **`kill`** drops a pending request. **Reusing the name** archives it with the old journal, and a
  request is never run in a different pane from the one it was made for. `prune` deletes it.
- **`send --text`** is held the same way. On approval the text, keys and Enter are sent in the
  original order.
- **`new --cmd`** cannot be held, because there is no terminal yet to hold it in. A matching `ask`
  or `deny` rule refuses it with `E_POLICY`. The hint says to open a shell terminal and `run` the
  command there.
- **`run --timeout`** does not apply to a held command. The approved command runs with no deadline,
  and the agent's wait has its own.
- **Multi-line text** (`send --text` with newlines) is matched as one string. In RE2, `.` does not
  match a newline unless the rule uses `(?s)`, and `^`/`$` match only at the ends unless it uses
  `(?m)`. `run` refuses newlines anyway.
- **Concurrent decisions** are serialised by a lock file in the terminal's state directory. The
  second of two decisions finds nothing pending.
- **Crashes.** The request is stored in the terminal's state directory and written atomically.
  `approve` removes it before typing the command, so a crash at the wrong moment leaves the command
  not run rather than runnable twice. If typing fails, the request is put back.
- **Both backends** (tmux and built-in, so Windows too) behave the same. The gate is in the CLI, and
  MCP tools run the CLI.
