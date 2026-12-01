---
title: Resume a fleet after a client interruption
description: "Find surviving workers, recover a specific command or report, and decide what can safely run next."
---

# Resume a fleet after a client interruption

Your coding agent hit its quota, crashed or lost its connection with three tasks in flight.
**A lost reply is not a failed task.** The terminals live in the pairmux backend, not in your agent,
so they keep running and their journals keep recording. A backend that was itself restarted has
lost its panes; the journals remain, but nothing is restarted from them.

pairmux shows terminal state. It cannot tell you about the provider's quota or whether a deployment
went through. Pause dispatch and agree on one operator before anyone retries anything.

## 1. Find the original workers

Run **`pairmux --json ls --tree`** in a private console (rows can show command arguments), with the
same user, backend (`PAIRMUX_BACKEND`), socket (`PAIRMUX_SOCKET`), runtime directory
(`PAIRMUX_TMPDIR` or `TMUX_TMPDIR`) and state root (`PAIRMUX_STATE_DIR`) as the original agent.
Address each worker by its row's `path` (`lead/checks`), not by its leaf name.

The outer `ok` means the listing worked. It covers your layer and the live layers below it, not
every endpoint: a worker whose layer is gone is not listed, but its journal can still be read by
its path. If a worker is missing, or its row says `unknown`, check the environment and the saved
path, and look again (`unknown` is usually transient). Don't widen the scope or create a
replacement.

| Row | What to do |
|---|---|
| `running` | Don't start a second command. `running` is not proof of progress. A `run` deadline returns `status: running` and a `wait` deadline returns `timeout`; neither cancels the work. |
| `awaiting-input` | Don't resend the task or press Enter. Find out what the prompt asks and whether someone already answered it. For a credential, [hand off to a human](./human-collaboration.md) with `wait PATH --human --notify`; don't read the sensitive span. |
| `idle` | The shell may be free. `idle` is not the last command's exit code: recover that below. v1.8.0+: if the row carries `approval` (`[approval: ...]` in the text listing), a command is held for a person's decision. It has not run and does not expire. Don't run it again; block on the wait its reply named, `wait PATH --human --notify --timeout 600s`. If a person already decided, it returns at once: `done` with the exit code for an approved `run`, or `denied`. See [Approval policy](./approval-policy.md). |
| `dead` | There is no live pane to resume. Keep the journal: don't `prune`, don't reuse the name (`new` moves the old journal to `<name>.prev` and deletes any older archive), and don't `kill` its parent (that tears down every layer below it). A person can keep a copy with [`pairmux export`](./export-replay.md). |

## 2. Match evidence to the task

### A shell command (`run`)

The original `run` reply names its command number in `next` or `truncated.get_full`
(`pairmux log lead/checks --cmd 2`). If that reply is lost, a person can find the number in the
[TUI activity view](./tui.md#what-a-terminal-has-been-doing): it lists each command's text and start
time with its `#N`, and its exit code once a `run` or `wait` has recorded the end.

**To get the exit code**, wait for completion:

```bash
pairmux --json wait lead/checks --done --timeout 5s
```

- v1.8.0+: if the command finished while nobody was listening and no `run` or `wait` has reported
  it yet (the client died while `run` was blocking, or after `run` returned `running`), this returns
  `done` at once, with `exit_code` and the output but no `duration_ms`.
- If the command is still running, it returns `done` when it finishes. Give a `running` row a longer
  `--timeout`; a `timeout` reply's `next` repeats the wait.
- On an `idle` row, a `timeout` means the result was already delivered (for example, `run`
  returned `done` but the reply never reached you), and the wait was holding out for the *next*
  command. Read the output with `log`; the activity view shows the recorded exit code. On v1.7.0 and
  older, `--done` on an idle shell always waits for the next command.
- Plain `--done` is enough here. Adding `--idle` can hide the result on bash 3.2 (macOS's
  `/bin/bash`): that shell writes no command-start mark, so `wait` holds the finish mark for
  250 ms before accepting it, and a shell that has already been quiet for the `--idle` interval
  returns `idle` first.

**To read the output**, use `log PATH --cmd N`. It works on a dead terminal too. `ok` means the read
succeeded, not that the command did, and the reply has no exit code. The selector is uncapped: it
applies no line or byte limit, and for a command with neither a recorded end nor a completion marker
it reads to the current end of the journal, which can include later output. Use it only for a span
you know is safe and small enough to read. A start record alone doesn't prove the command ran. If
the span may hold a secret, skip `log`, `peek` and the activity view as well.

### An agent or program terminal (`new --cmd`)

A provider turn has no pairmux command number, and `--done` works only on shells (a program terminal
returns `E_BAD_ARGS`). A worker's `report` is a note on its row (a `notes` count, `[notes:1]` in the text listing), not an exit status.

For a **live**, non-sensitive worker, `wait PATH --note` returns the latest unseen note at once, or
the next one to arrive. Use the path your listing shows (`reviewer` from inside `lead`,
`lead/reviewer` from above). Treat `output` as the report only when `status` is `note` and the text
matches the task. `wait --note` and `peek` leave the note unseen; your next `run` or `send` on that
terminal marks it seen. For an older report or a dead worker, use the activity view, which lists
every note. Don't resend the task.

### Example: reconnect without dispatching anything

Abbreviated output. `lead/checks` had returned `running` before the client stopped, and the command
finished while nobody was listening:

```text
$ pairmux ls --tree
ok
  NAME           STATUS   MODE      CMD
  lead           idle     hooks     -  [layer:pairmux-lead]  (…)
  lead/checks    idle     hooks     -  (…)
  lead/probe     dead     sentinel  -  (…)
  lead/reviewer  running  sentinel  -  [notes:1]  (…)
$ pairmux --json wait lead/checks --done --timeout 5s
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"lead/checks","mode":"hooks","exit_code":0,"output":"…\nchecks passed",…}
$ pairmux --json wait lead/reviewer --note --timeout 5s
{"schema":"pairmux.v1","ok":true,"status":"note","terminal":"lead/reviewer","mode":"sentinel","output":"checks-42 ready for review",…}
```

## 3. Decide once per worker

Record **path → last intended action → evidence → next owner and action**. For a deployment or
migration, check the destination's receipt, revision or job ID read-only: even a nonzero exit can
follow a partial write. Follow a pending job instead of resubmitting it. Skip a completed step only
after confirming its intended result. If the outcome is ambiguous, hold and ask the owner.

`E_BUSY` (another writer holds the lock, a command is still running, or an approval request is
pending) is a reason to observe. Don't go around the writer with `send`, and don't start a duplicate
elsewhere.
