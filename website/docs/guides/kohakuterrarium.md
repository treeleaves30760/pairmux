---
title: KohakuTerrarium
description: "Give each KohakuTerrarium creature its own pairmux terminals, let it start jobs that run for hours and be woken when one finishes, and put any coding agent into a team."
---

# KohakuTerrarium

[KohakuTerrarium](https://github.com/Kohaku-Lab/KohakuTerrarium) (KT) runs teams of agents, called
creatures. Its own shell tool starts a fresh shell for every command. With pairmux a creature gets
terminals that keep their state, that it can type into, and that you can open and take over.

This page was checked with KT 3.0.7 on macOS. `--layer` needs pairmux v1.19.0 or newer.

## Connect a creature

Add pairmux to the creature's `config.yaml`, with a layer name for this creature:

```yaml
mcp_servers:
  - name: pairmux
    command: pairmux
    args: ["mcp", "serve", "--layer", "trainer"]
```

Each creature starts its own server, and its [layer](./agent-hierarchy.md#an-agent-outside-pairmux)
keeps it away from your terminals and from other creatures'. Creatures that should work in the same
terminals use the same layer name. You see them all from your own terminal:

```bash
pairmux ls --tree
pairmux attach trainer/train
```

## Jobs that run for hours

The package `pairmux-terrarium` lets a creature start a job, end its turn and be woken when something
happens. It costs no tokens while the job runs. It needs pairmux v1.20.0 or newer:

```bash
git clone --depth 1 https://github.com/treeleaves30760/pairmux
kt install ./pairmux/integrations/kohakuterrarium
```

Try the creature that comes with it, and tell it what to run:

```bash
kt ui @pairmux-terrarium/creatures/long-jobs
```

For a creature of your own, add both parts to its `config.yaml`, next to the MCP server above:

```yaml
tools:
  - name: pairmux_watch
    type: package
plugins:
  - name: pairmux_keep
    type: package
```

**`pairmux_watch` wakes the creature once.** After `pairmux_run` has answered `running`, the creature
calls it with the terminal and the `cmd_id` of that reply:

```json
{"terminal": "train", "command_id": 1, "pattern": "Traceback|out of memory|loss=nan", "still_minutes": 10}
```

A message comes when the command ends, a line matches the pattern, the screen has not changed for
`still_minutes`, or the terminal is gone. `pattern` and `still_minutes` are optional. The watch is
kept in the KT session. When KT was closed, updated or killed, resume the session: the creature is told
what happened meanwhile, and a job that still runs is watched on.

**`pairmux_keep` lets jobs go on when KT ends.** KT ends every program that an MCP server of it
started, and that includes the first terminal of a layer with all the jobs in it. The plugin opens that
first terminal, `home`, from outside of the server. The jobs are then yours to end:
`pairmux kill trainer`. They do not survive a reboot.

Without the plugin, open the layer yourself before the creature uses it, and again after a reboot:
`pairmux new --name trainer/home`. In v1.19.0 this was not enough: KT still ended most jobs, among
them a Python that does not come with macOS.

If KT reports that the layer "was opened with tmux, which is not on this program's PATH", as can
happen when KT was started from the Dock, give the server tmux's folder: add
`env: {PATH: "/opt/homebrew/bin:/usr/bin:/bin"}` to its entry, with the folder that `which tmux` names.

## Any coding agent in a team

With the same package, a coding agent that runs in a terminal works as a creature: OpenCode, Qwen Code,
Claude Code, Codex, agy, or one that [all-code](https://github.com/treeleaves30760/all-code) starts. KT hands
it the messages and takes its answer. The agent keeps its own model, sign-in, tools and rules, and you can
open its terminal at any time. It needs pairmux v1.21.0 or newer, in the agent's `PATH` too.

```yaml
# creatures/checker/config.yaml
name: checker
system_prompt: You check the work of the others and say what is wrong with it.
controller:
  llm: pairmux-agent/opencode     # or claude, codex, agy
```

`pairmux-agent/any` takes every other program, as you would start it yourself:

```yaml
controller:
  llm: pairmux-agent/any
  extra_body:
    program: [alc, opencode]
```

In a team, `output_wiring` hands the answer of one creature to the next. The chat names the terminal of
each agent:

```bash
pairmux ls --tree
pairmux attach kt/checker-3f2a91
```

**The agent's own questions stay yours.** When it asks for permission, KT shows a card that says what it asks
and how to open its terminal. Answer it there, and the turn goes on. Nothing is answered for you. A new agent
may first ask whether to trust the folder; the card then offers to send the message again.

**How the answer comes back.** pairmux hears from Claude Code, Codex and agy when a turn ends, and takes
their last message. Every other agent is asked to hand in its answer with `pairmux report --file -`. Allow it
that command, or it will ask you each time. When such an agent stands still without an answer, a card asks
whether to wait, to take what is on its screen, or to stop.

**The terminal stays.** It goes on when KT ends, and a resumed session finds the same agent in the same
conversation. An agent you no longer need is ended with `pairmux kill kt/checker-3f2a91`, all of them with
`pairmux kill kt`. With `keep: false` it ends with the session.

| `extra_body` | What it sets |
| --- | --- |
| `program` | How the agent is started, as a list or one line. |
| `keep` | `false` ends the terminal when the session is closed. Default `true`. |
| `still_seconds` | How long an agent that hands in its answer may stand still before you are asked. Default 60. |
| `interrupt_keys` | The keys that stop it. Default `[Escape]`; OpenCode needs two. |
| `pass_env` | Names of variables with a key or token. KT keeps those from every program unless they are named here. |
| `layer` | The pairmux [layer](./agent-hierarchy.md#an-agent-outside-pairmux) of its terminal. Default `kt`. |

A message that comes while the agent works waits for its next turn. To change its course at once, stop the
turn, or write in its terminal.

KT's tools, channels and model switch do not reach such an agent: others can write to it, and its answer goes
where the wiring says. KT's own rules, such as the `sandbox` plugin, do not apply to it either. For Claude
Code and agy, KT's packages `kt-claude-code` and `kt-agy` offer those.

## What to know about safety

- **Commands in a pairmux terminal are not restricted.** Give pairmux only to creatures you would also
  let use an unrestricted shell. An [approval policy](./approval-policy.md) can hold chosen commands
  until you decide.
- **KT's `sandbox` plugin and pairmux do not work together.** The plugin also holds MCP servers, so
  pairmux can reach neither its state folder nor tmux, and the creature gets no pairmux tools. Leave
  the plugin off for a creature that needs pairmux.
- **On macOS that sandbox does not block pairmux's [built-in multiplexer](../compatibility.md).** It
  blocks tmux's socket, but while a built-in server is running, a sandboxed command can reach it and
  run something outside the sandbox. Use the tmux backend next to sandboxed creatures. It is the
  default on macOS and Linux when tmux is installed.
