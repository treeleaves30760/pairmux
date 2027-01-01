---
title: KohakuTerrarium
description: "Give each KohakuTerrarium creature its own pairmux terminals, let it start jobs that run for hours, and have it woken when one finishes, fails or stalls."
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
