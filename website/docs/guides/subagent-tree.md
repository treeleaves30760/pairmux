---
title: Sub-agent trees (opt-in)
description: "On request, let a coding agent run its sub-agents as pairmux terminals instead of its native sub-agents: a tree of any depth, every node a real CLI you can attach to."
---

# Sub-agent trees (opt-in)

Coding agents such as Claude Code have their own sub-agent mechanism (the Task/Agent tool). It is
usually one level deep: a sub-agent cannot start sub-agents of its own. With pairmux, each sub-agent
is a full agent CLI (`claude`, `codex`, …) in its own terminal, so any node can open the next layer,
and the tree can be as deep as the work needs.

**This is not the default.** The pairmux skill tells agents to keep using their host's native
sub-agents. An agent switches to a pairmux tree only when you ask for it explicitly, for example:

> use pairmux to build a hierarchy of sub-agents

> 使用 pairmux 來構建階層式的管理 Subagents

## What you get

- **Depth.** A child can start its own children the same way; `pairmux ls --tree` shows them all
  (`api`, `api/tests`, `web`, …).
- **Real terminals you can enter.** Attach to any node with `pairmux attach` or the
  [TUI](./tui.md), watch it, take over, and hand back.
- **Control flows down.** The parent can ask for a task and read the child's answer. A child
  can push an update with `pairmux report`. It cannot drive its parent or siblings (`E_SCOPE`).
  See [Agent hierarchy](./agent-hierarchy.md).

## The parent's loop

In v1.12.0+, check `agent.hooks` in each `new` reply. With `active`, [`ask`](../cli-reference.md#ask)
returns the child's final message. Give siblings separate directories or files to edit.
Replace `<model-id>` with the model you want for each child.

```bash
# One tall terminal per child (v1.11.0+ on tmux), model stated explicitly
pairmux new --name api --cwd ./services/api --size 160x200 -- claude --model "<model-id>"
pairmux new --name web --cwd ./web --size 160x200 -- codex --model "<model-id>"
pairmux peek api --screen   # at its prompt, intended model in the banner, no dialog left
pairmux peek web --screen

# Give api permission to delegate the tests and ask for evidence.
pairmux ask api "Implement GET /users. You may ask a pairmux child to test it. Check the results and name the files you changed." --timeout 30m
```

Read the answer in `output`. The first message asks the worker to start its reply with `DONE`,
`BLOCKED` or `QUESTION`. A `turn-end` means the agent finished speaking. Check the diff and
test results before closing the child. `pairmux kill api` also ends every helper below `api`.

The Claude Code worker needs 2.1.76 or newer for turn hooks. It loads a plugin from the
terminal's state directory through `--plugin-dir`. Its existing `--settings` and plugin
flags stay in place, so the worker can reread its host's settings after a restart.

Inside `api` the child can give the testing task to a grandchild. Its own `pairmux new` opens the
next layer. The parent sees `api/tests` and can inspect it with `pairmux peek api/tests --screen`.

```bash
# Inside api, once the endpoint is ready
pairmux new --name tests --size 160x200 -- codex --model "<model-id>"
pairmux peek tests --screen
pairmux ask tests "Test GET /users with an empty database. Return the command and result."
```

## Talking to a worker

One coordinator and two workers can work concurrently. Once `a` and `b` are ready, the
coordinator starts both tasks with [`tell`](../cli-reference.md#tell) before waiting.

```bash
pairmux tell a "Review GET /users for missing permission checks. Do not edit files."
pairmux tell b "Review the empty-list tests and list missing cases. Do not edit files."
pairmux wait a,b --turn --timeout 30m
```

Check each delivery. On `pasted`, inspect the input box with `peek NAME --screen` because
pairmux withheld Enter. The wait names the first worker to answer or need a decision.
If `a` answers first, collect `b` with `pairmux wait b --turn`. Waiting on `a` again repeats
its answer until the next input. On `blocked`, inspect the prompt and involve the human for
decisions outside the parent's authority. On `timeout`, check the screen and resume the wait
without sending the task again.

To wait for both answers, use `pairmux wait a,b --turn --all --timeout 30m`. For a
shared task use `pairmux tell a,b --file brief.md`, or `pairmux ask a,b "Find missing tests"`
to send and gather in one call. Read each entry in `results` even on a delivery error.
A prompt, failed turn or dead pane stops the gather early. As on timeout, the suggested
wait covers only `waiting` rows. See the [two implementers and a reviewer example](./agent-hierarchy.md#a-coordinator-recipe).

On Unix, a directly launched Codex 0.177.3+ with [native hooks](../cli-reference.md#agent-hooks)
confirms delivery and reports permission prompts. Approval resumes the turn. Refusal or Esc
ends it with `turn-failed` and an interruption notice. Older versions and Windows get only
turn ends through `notify`, so a permission prompt can look like a timeout. If Codex shows
**Hooks need review**, choose **Continue without trusting**. Turn ends still arrive. Set
`PAIRMUX_CODEX_HOOKS=notify` to skip native hooks on subsequent launches.

For updates a worker sends on its own, use `pairmux report "…"` inside the worker and
`pairmux wait a,b --note` in the parent. To watch the entire fleet, use
`pairmux events --tree --wait --timeout 30m`. Add `--status awaiting-input,dead` to focus
on terminal prompts and exits.

### Workers without hooks

When `agent.hooks` is `none` or the CLI is unrecognised, `wait --turn` uses two seconds of
screen stability. `ask` returns that screen. A tool can pause mid-turn, so check what the
screen says. For a different interval or to read just the changes, use the v1.8.0+ commands below.

```bash
pairmux wait api --stable 1500 --timeout 600s   # its screen text has not changed for 1.5s
pairmux peek api --diff                          # first look: full screen; later: changed rows only
```

A child that is still working usually shows a spinner or timer, which keeps `--stable` from firing;
that is intended. If its UI has a row that changes while idle, exclude it (`--ignore-rows -1`,
`--ignore '[0-9]+'`). See [Full-screen programs](./interactive-programs.md#full-screen-programs-wait---stable-and-peek---diff).

## Environment hygiene

A child inherits its creator's environment. Wrappers and proxies (for example `alc`) export
`ANTHROPIC_BASE_URL`, `ANTHROPIC_MODEL` and similar variables, so a child can silently run a
different model or endpoint. Pass the model explicitly, clear what you do not intend
(`--cmd "env -u ANTHROPIC_BASE_URL -u ANTHROPIC_MODEL claude --model '<model-id>'"`), and verify by
asking the child for its model or by listing variable names (not values) in a shell terminal:

```bash
pairmux new --name envcheck
pairmux run envcheck "env | cut -d= -f1 | grep '^ANTHROPIC_'; printenv ANTHROPIC_BASE_URL" --timeout 10s
pairmux kill envcheck
```

:::note pairmux 1.5.1 and older on tmux

New terminals received the tmux server's global environment, captured from whichever process first
started the server (for example a stale `alc --codex claude` session), rather than the caller's.
This is fixed in pairmux 1.6.0. On older versions, inspect and clear the stale variables, or restart the
server when no work is running in it (`kill-server` ends every terminal on that socket):

```bash
tmux -L pairmux show-environment -g | cut -d= -f1 | grep '^ANTHROPIC_'
tmux -L pairmux set-environment -g -u ANTHROPIC_BASE_URL
```

:::
