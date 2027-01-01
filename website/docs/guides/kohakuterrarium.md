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

**Open the layer yourself before the creature uses it**, from your own terminal:

```bash
pairmux new --name trainer/home
```

When a creature's MCP server stops, KT ends every program that server started. If the creature opened
the first terminal of the layer, that includes the terminals and the job in them. If you opened it,
the layer is yours, and its jobs go on when KT stops, restarts or closes the session. Keep `home`
open, and do this again after a reboot.

If KT then reports that the layer "was opened with tmux, which is not on this program's PATH", as can
happen when KT was started from the Dock, give the server tmux's folder: add
`env: {PATH: "/opt/homebrew/bin:/usr/bin:/bin"}` to its entry, with the folder that `which tmux` names.

A pairmux tool call lasts as long as the command it waits for, and the creature cannot do anything
else meanwhile. So start the job with a short `timeout`, then wait in KT's background.

1. Open a terminal with the `pairmux_new` tool, `{"name": "train"}`, then start the job with
   `pairmux_run`: `{"terminal": "train", "command": "python train.py", "timeout": "30s"}`.
   The reply `running` means the job goes on.
2. Wait with KT's `bash` tool and `run_in_background: true`:

```bash
pairmux --json wait trainer/train --done \
  --pattern 'Traceback|out of memory|loss=nan' --stable 600000 --timeout 12h
```

`trainer` is the layer name. The creature can end its turn. KT wakes it with the
reply when the job finishes, prints one of those texts, or leaves the screen unchanged for 10
minutes. [Long-running commands](./long-running-commands.md) explains each outcome. Put these two
steps in the creature's system prompt so that it uses them.

The background wait does belong to KT: after a restart, tell the creature to check the job and wait
again.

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
