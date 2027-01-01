# pairmux-terrarium

English | [繁體中文](README.zh-TW.md)

A [KohakuTerrarium](https://github.com/Kohaku-Lab/KohakuTerrarium) package for jobs that run for
hours, such as training a model or making a dataset, and for teams with coding agents that KT does not know.

**Long jobs.** The creature starts the job in a
[pairmux](https://github.com/treeleaves30760/pairmux) terminal and ends its turn. It costs no tokens
while the job runs. One message wakes it when the command ends, prints a text you named, or leaves the
screen still.

**Any coding agent as a creature.** OpenCode, Qwen Code, Codex, Claude Code or one that `alc` starts works in
a pairmux terminal, with its own model and sign-in. KT hands it the messages of the team and takes its
answer, and you can open its terminal at any time.

Needs KohakuTerrarium 3.0.7 and pairmux 1.20.0, or newer. Agents as creatures need pairmux 1.21.0.

```bash
git clone --depth 1 https://github.com/treeleaves30760/pairmux
kt install ./pairmux/integrations/kohakuterrarium
kt ui @pairmux-terrarium/creatures/long-jobs
```

| Part | What it does |
| --- | --- |
| `pairmux_watch` (tool) | Wakes the creature once. The watch is kept in the session: after KT was closed, killed or updated, it tells what happened meanwhile. |
| `pairmux_keep` (plugin) | Jobs go on when KT ends. Without it, KT ends them with its MCP server. |
| `long-jobs` (creature) | A small creature that uses both. |
| `pairmux-agent` (models) | `pairmux-agent/opencode`, `claude`, `codex`, `agy` and `any`: the creature is that agent. |
| `terminal-agent` (creature) | A small creature that is OpenCode. |

[The guide](https://pairmux-docs.treeleaves30760.com/guides/kohakuterrarium) has the setup for a
creature of your own.

## Tests

```bash
uv venv && uv pip install kohakuterrarium pytest
PAIRMUX_BIN=/path/to/pairmux .venv/bin/python -m pytest tests
```

They run a real KohakuTerrarium and a real pairmux, on an endpoint and in folders of their own. Only the
model is a script. The agents are imitations, which need Go to build.
