---
title: Long-running commands & timeouts
description: "Run builds, tests and other slow commands without sleep loops: the run, wait and peek loop, choosing timeouts, waiting for a pattern and searching large logs."
---

# Long-running commands & timeouts

The golden rule: **never use `sleep` outside the managed terminal to guess how long a command
takes.** `pairmux run` returns when the command finishes, reaches a recognized quiet prompt, or hits
its timeout. When no completion is observed by that deadline, `run` does not kill the command; it
returns `status: running` and a structured way to continue. If your agent stopped while several
workers were busy, see [Resume a fleet after a client interruption](./fleet-recovery.md) before
retrying anything.

## The pattern: run → wait → peek

```bash
# 1. Create the terminal once, then run commands in it.
pairmux --json new --name build
pairmux --json run build "echo hello world"
```

If it finished in time, you get the result directly:

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"duration_ms":101,"output":"hello world"}
```

Now start a deterministic slow demo. The `sleep` calls are part of the managed program; the agent is
not sleeping to poll it. `run` blocks for only one second:

```bash
pairmux --json run build 'for step in 1 2 3; do echo "step $step"; sleep 1; done' --timeout 1s
```

If its deadline arrives without completion or a recognized prompt, `run` returns `status: running`
(an outcome, not an error) with the current tail and next steps. Timing can change which step is in
the tail; this is a representative hooks-mode result:

```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"build","mode":"hooks","output":"step 1","next":["pairmux peek build","pairmux log build --cmd 2"]}
```

```bash
# 2. Wait for the next actionable terminal state.
pairmux --json wait build --idle 800
```

```json
{"schema":"pairmux.v1","ok":true,"status":"idle","terminal":"build","mode":"hooks","next":["pairmux peek build","pairmux run build \"...\""]}
```

```bash
# 3. Look whenever you want — peek is read-only and never blocks.
pairmux --json peek build
```

The example reaches `idle`, but `wait --idle` can also return `awaiting-input`, `dead`, or `timeout`.
Read the returned `status` and follow its `next` field.

To get the command's exit code and output instead, use `wait build --done`. It returns `status: done`
when the command finishes, and also when the command already finished before the wait started (as a
prompt answered with `send` usually has) and no `run` or `wait` has reported it yet; that late report
has no `duration_ms`. The wait records the command's end, so only the first `wait --done` to start
after the command finished gets it, and later ones wait for the next command. Every wait already
blocked when it finishes gets it.

If `run` left both `build` and `test` running, `pairmux wait build,test --done --all`
collects both completions in `results`. Check each `exit_code` even when the outer
status is `gathered`. Leave out commands whose `done` replies you already have.
On timeout or a dead terminal the suggested wait covers only outstanding commands.

## Choosing a timeout

`--timeout` is a Go duration (`30s`, `2m`, `1h`). Pick a value that bounds how long you're willing to
*block*, not how long the command may run. A `run` timeout returns `status: running`; a `wait` timeout
returns `status: timeout`. Neither one kills the managed command. A reasonable loop is a short first
`run`, followed by `wait` calls with deliberate deadlines.

## Waiting for a specific signal

Output silence alone does not count as idle: a sleeping or I/O-blocked command remains `running`, and
the wait continues to its timeout. For a command whose *completion* is not the interesting event — a
dev server that never exits, say — a future pattern can be the useful outcome.

`wait --pattern` deliberately starts at the journal offset where that wait begins; it does **not**
search earlier output. This demo delays its readiness line long enough to arm the waiter:

```bash
pairmux --json new --name web
pairmux --json run web 'sleep 5; printf "listening on %s\n" "127.0.0.1:3000"; while :; do sleep 60; done' --timeout 1s
pairmux --json wait web --pattern "listening on 127" --timeout 10s
```

```json
{"schema":"pairmux.v1","ok":true,"status":"pattern-found","terminal":"web","mode":"hooks","output":"listening on 127.0.0.1:3000","next":["pairmux peek web"]}
```

For a real service, first inspect the `run` response and search existing history:

```bash
pairmux --json log web --grep "listening on 127"
```

The command text intentionally keeps the full readiness phrase out of the shell's echoed command
line. Otherwise a journal search can match the command itself before the service emits its real
readiness output.

If history has no match, arm `wait --pattern` for a future occurrence. A line can arrive between a
history read and a later wait. To leave no gap, add `--done --cmd ID` with the `cmd_id` of the `run`
reply (v1.20.0+): the wait then searches everything that command has printed, before the wait too.

`--pattern` is an RE2 regex matched against shaped output (ANSI stripped), so
`error|panic|listening` all work. Clean up the persistent demo when finished:

```bash
pairmux --json kill web
```

## Jobs that run for hours

A training run or a data job needs one question answered: has anything happened that I should act
on? Arm every condition in a single `wait`. The first one to come true ends it:

```bash
pairmux --json new --name train
pairmux --json run train "python train.py" --timeout 30s
pairmux --json wait train --done --cmd 1 --pattern 'Traceback|out of memory|loss=nan' --stable 600000 --timeout 12h
```

`1` is the `cmd_id` in the reply of `run`. `--cmd` together with `--pattern` or `--stable` needs
v1.20.0.

| `status` | What happened | What to do |
| --- | --- | --- |
| `done` | The command finished. | Check `exit_code`; `output` holds the last 20 lines. |
| `pattern-found` | A line matched. The command may still be running. | Read `output`, then decide whether to stop it. |
| `stable` | The screen has not changed for 10 minutes (`600000` ms). | The job may be stuck: `pairmux peek train`. |
| `dead` | The terminal is gone. | `pairmux log train --grep 'Traceback'` still reads its history. |
| `timeout` | Nothing happened in 12 hours. | Wait again with the command in `next`. |

Choose a `--stable` window longer than the job's quietest healthy stretch, such as an evaluation that
prints nothing. A progress bar or a clock that keeps moving counts as a change.

With `--cmd`, `--pattern` also sees what the job printed before the wait began, so nothing is missed
while nobody was waiting. After a match you decided to accept, go on with the wait in `next`: its
`--after` skips what you have read.

The job belongs to the terminal, not to the agent that started it. It goes on when the agent
restarts, and any later session can take up the same wait. It does not survive a reboot, so let the
program save checkpoints.

Progress bars that redraw one line do not slow pairmux down: memory use does not grow with the log.
The log itself does grow on disk, by the bytes the program prints, for as long as the terminal is kept.

## Finding one line in a huge log

When output is truncated, the reply tells you how to get the rest — you never have to re-run the command:

```json
"truncated":{"omitted_lines":1187,"get_full":"pairmux log build --cmd 17"}
```

Then query the complete selected history instead of re-running:

```bash
pairmux --json log build --cmd 17            # the whole command's output
pairmux --json log build --grep "error|FAIL" # every match, with journal line numbers
pairmux --json log build --range 400:460     # a specific line range
pairmux --json log build --range 1:end       # every shaped journal line
```

Routine observation remains bounded so a huge journal cannot flood an agent: `peek` reads at most the
final 64 KiB, and default `log` reads at most the final 4 MiB before keeping 500 lines. Those responses
report a skipped raw prefix as `truncated.omitted_bytes` and point to the executable
`pairmux log NAME --range 1:end` recovery. Explicit `--cmd`, `--grep`, and `--range` selections read
the complete requested history and may therefore return large replies.

## Tips

- **Prefer reading the log over re-running.** The journal already has the command's captured output;
  re-running wastes time and can change state.
- **Tune `--head`/`--tail`** on `run` if you want more or less inline output (defaults 50 / 200).
- **One command per terminal.** Starting a second command while one is running returns `E_BUSY`. Open another terminal with `pairmux new` for parallel work.
