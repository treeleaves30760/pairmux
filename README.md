# pairmux

**English** · [繁體中文](README.zh-TW.md)

**When your AI agent gets stuck at an `ssh` password, a `sudo` prompt, a REPL or a full-screen
program, you attach to the same terminal, type, and hand it back. The agent carries on.**

<p align="center">
  <img src="https://raw.githubusercontent.com/treeleaves30760/pairmux/main/assets/demo/handoff.gif" alt="A recorded terminal split in two. Left, the agent: pairmux run deploy stops at a password prompt with status awaiting-input and the advice not to type secrets, so the agent runs pairmux wait deploy --human --notify and blocks. Right, you: pairmux attach deploy shows the same terminal at its password prompt; you type the password, nothing is echoed, and the deploy finishes. The agent's wait returns done, and it runs its next command in the same terminal." width="100%">
</p>

pairmux gives coding agents real terminals that keep their state between commands, and commands
that wait until something actually happened: the command finished, a prompt appeared, or time ran
out. Humans can watch any of those terminals and take over at any moment. Agents can also run other
agents in pairmux terminals, and you watch the whole tree from one screen.

[Home](https://pairmux.treeleaves30760.com) ·
[Documentation](https://pairmux-docs.treeleaves30760.com/) ·
[CLI reference](https://pairmux-docs.treeleaves30760.com/cli-reference) ·
[Changelog](https://github.com/treeleaves30760/pairmux/blob/main/ChangeLog.md) ·
[PyPI](https://pypi.org/project/pairmux/)

## Install

```bash
uv tool install pairmux
```

```bash
brew tap treeleaves30760/pairmux
brew trust --tap treeleaves30760/pairmux   # Homebrew 7+ loads third-party casks only from trusted taps
brew install --cask treeleaves30760/pairmux/pairmux
```

```bash
curl -fsSL https://pairmux.treeleaves30760.com/install.sh | bash   # macOS / Linux
```

```powershell
irm https://pairmux.treeleaves30760.com/install.ps1 | iex           # Windows
```

The first line needs [uv](https://docs.astral.sh/uv/getting-started/installation/), which fetches a
Python for itself if needed; the two scripts install uv for you. Then check your setup with
`pairmux doctor`. Later, `pairmux update` updates any of the uv-based installs (the first and the
last two); other installs update through the tool that installed them.

If `pairmux` is not found after a uv install, run `uv tool dir --bin` to locate the executable.
Run `uv tool update-shell` if that directory is missing from PATH, then open a new terminal
and run `pairmux doctor` again.

pairmux runs on macOS 12+, Linux and Windows 10 1809+ (x86-64 and ARM64). tmux is optional: pairmux
uses tmux 3.2+ when it is installed and its own built-in terminal server otherwise (always on
Windows). [All install options](https://pairmux-docs.treeleaves30760.com/#install): pipx/pip, release
archives, RPM, WSL, installing from a clone, and the update policy.

## Quickstart

```bash
pairmux --json new --name demo                                 # open a terminal
pairmux --json run demo "echo hello from pairmux"              # run it, wait, get exit code + output
pairmux --json run demo "sleep 2; echo finished" --timeout 1s  # returns status=running; nothing is killed
pairmux --json wait demo --idle 800 --timeout 10s              # block until it settles, no sleep-and-guess
pairmux --json peek demo                                       # recent output and status
pairmux --json log demo --cmd 2                                # the full output of command 2
pairmux --json kill demo                                       # stop it; its history is kept
```

Every reply is a `pairmux.v1` JSON envelope with a status (`done`, `running`, `awaiting-input`, …)
and a `next` list of what to do next. Drop `--json` for human-readable text.

A `run` that times out leaves the command running and the terminal busy. Its reply has a `cmd_id`;
keep it. Another `run` fails with `E_BUSY` naming that command, and
`pairmux wait demo --done --cmd <id>` returns that command's exit code and output later, even if
other commands have run since. Output is never matched to a command by its text. Ids are per
terminal and start again at 1 if a terminal is killed and created again under the same name.

## Hand a prompt to a human

The agent reaches a password prompt it must not answer. pairmux recognizes it, never suggests typing
into it, and the agent hands off instead:

```bash
pairmux --json new --name deploy
pairmux --json run deploy "ssh deploy@staging.internal"        # -> awaiting-input: a secret prompt
pairmux --json wait deploy --human --notify --timeout 5m       # notify you, and block
```

You, from any other terminal:

```bash
pairmux attach deploy                                          # type the password, detach with Ctrl-b d
pairmux --json note deploy "entered the staging password"      # optional: tell the agent what you did
```

The agent's `wait` returns as soon as the prompt is answered (with your note, if you left one), and
it continues in the same terminal. At your own terminal, `pairmux ls` opens a session manager that
shows which terminals need you; press Enter to attach.

<p align="center">
  <img src="https://raw.githubusercontent.com/treeleaves30760/pairmux/main/website/static/img/tui-handoff.svg" alt="The TUI with deploy selected: it needs input, and the preview shows a sudo password prompt; the footer says to attach and answer it" width="100%">
</p>

Try it safely with a fake prompt:
[Human collaboration](https://pairmux-docs.treeleaves30760.com/guides/human-collaboration).

## When to use it, and when not to

- **Use pairmux** for interactive programs (REPLs, TUIs, pagers, `[y/N]`, `ssh`, `sudo`), shell
  state that must persist (venv, exports), credential prompts and live human takeover, and dev
  servers or `tail -f` logs that a human may also watch.
- **Don't** for short one-shot commands (`ls`, `git status`): your agent's own shell tool is fine.
  Long non-interactive jobs that no human needs to see are better left to your agent harness's
  background execution.

## Teach your agent

```bash
pairmux setup
```

It finds the coding agents on this machine, shows what it will write, and installs the skill for
each; `--mcp` also registers the MCP server. It needs pairmux 1.8.0 or later. On older versions, or
to install only the skill:

```bash
pairmux skill install --target all   # every supported agent whose config directory exists
```

The skill teaches Claude Code, Codex, Gemini CLI, Cursor, OpenCode and many other agents when and how
to use pairmux ([targets](https://pairmux-docs.treeleaves30760.com/skills)). MCP clients can launch
`pairmux mcp serve` instead (command `pairmux`, args `["mcp", "serve"]`). Front ends and supervisor
agents follow the whole fleet with `pairmux events`
([Integrations](https://pairmux-docs.treeleaves30760.com/integrations)).

## Documentation

- [Getting started and all install options](https://pairmux-docs.treeleaves30760.com/)
- [CLI reference and the `pairmux.v1` envelope](https://pairmux-docs.treeleaves30760.com/cli-reference)
- [Concepts: terminal backends, completion detection, state and history](https://pairmux-docs.treeleaves30760.com/concepts)
- [Security overview](https://pairmux-docs.treeleaves30760.com/security)
- [Reporting a vulnerability](./SECURITY.md)
- [Deploying pairmux in an organisation](https://pairmux-docs.treeleaves30760.com/guides/administration)
- [Compatibility](https://pairmux-docs.treeleaves30760.com/compatibility)
- [Human collaboration](https://pairmux-docs.treeleaves30760.com/guides/human-collaboration)
- [Agent hierarchy](https://pairmux-docs.treeleaves30760.com/guides/agent-hierarchy) and [the TUI](https://pairmux-docs.treeleaves30760.com/guides/tui)
- [Resume a fleet after a client interruption](https://pairmux-docs.treeleaves30760.com/guides/fleet-recovery)
- [Agent Skills](https://pairmux-docs.treeleaves30760.com/skills)
- [Integrations: events, `--json` and MCP](https://pairmux-docs.treeleaves30760.com/integrations)
- [Migrating from APT](https://pairmux-docs.treeleaves30760.com/migrating-from-apt)
- [Documentation source](./website/docs)
- [Release channels and remaining work](./RELEASING.md)

## License

pairmux is released under the [MIT License](./LICENSE).
