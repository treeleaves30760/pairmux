---
title: Compatibility
description: "Choose a pairmux build for your operating system and CPU, check the tmux minimum and see which agent CLIs report turns and permission prompts."
---

# Compatibility

## Operating systems and architectures

Each supported platform below has **x86-64** and **ARM64** builds. GitHub asset names use
`amd64` and `arm64` respectively. Choose a wheel for the architecture of the Python interpreter
that installs it.

| Channel | macOS 12+ | Linux | Windows 10 version 1809+ |
| --- | --- | --- | --- |
| PyPI wheel, including the uv installers | `macosx_12_0_x86_64`, `macosx_12_0_arm64` | `manylinux_2_17_x86_64`, `manylinux_2_17_aarch64` (glibc 2.17+) | `win_amd64`, `win_arm64` |
| GitHub release archive | `darwin_amd64.tar.gz`, `darwin_arm64.tar.gz` | `linux_amd64.tar.gz`, `linux_arm64.tar.gz` | `windows_amd64.zip`, `windows_arm64.zip` |
| Homebrew cask | Both tarballs | Both tarballs | — |
| RPM | — | `linux_amd64.rpm`, `linux_arm64.rpm` | — |
| Build from a checkout | Both architectures | Both architectures | Both architectures |

Archive and RPM names start with `pairmux_<version>_`. Python 3.9+ installs the wheel. The
executable itself is a Go binary. There is no musllinux wheel on PyPI. For a Linux system
without glibc, consider the native archive or a local build. See
[Deploying pairmux in an organisation](./guides/administration.md) for pinning and offline builds.

Native Windows support starts with pairmux v1.0.0 and uses ConPTY. `install.ps1` defaults to
native Windows. With `-Target wsl` it runs the Linux installer inside the selected distribution.
Use the Linux column for that installation.

## Terminal backends

On macOS and Linux the tmux backend needs **tmux 3.2 or newer**. In `auto` mode a fresh endpoint
uses the built-in server if tmux is absent or its reported version is too old. An unrecognised
version still gets a try with tmux. Run `pairmux doctor` to check the choice.

An existing built-in server keeps its terminals reachable after you install tmux. If both
servers are running for the same socket name, tmux takes precedence. Use
`PAIRMUX_BACKEND=builtin` to reach the other terminals. Native Windows always uses the built-in
server and rejects `PAIRMUX_BACKEND=tmux`. The Homebrew cask depends on tmux. The RPM recommends
it. The wheels and installer scripts leave tmux installation to you.

## Agent CLIs

With pairmux v1.12.0+ you can start a program with, for example,
`pairmux new --name worker -- claude`. These versions concern
[agent hooks](./security.md#agent-hooks) for `ask` and `wait --turn`. The CLI can still run in
a terminal without them.

| CLI and launch | Turn reporting | Permission prompts | Below the minimum or unknown version |
| --- | --- | --- | --- |
| Claude Code (`claude`), Unix | 2.1.76+ for starts, stops and failures | 2.1.76+ via `PermissionRequest` and `Notification` | A known older release gets no hooks. An unknown version, including through `alc`, still gets `--plugin-dir`. |
| Codex (`codex`), direct on Unix | 0.177.3+ for starts, resumption, stops and interrupts | 0.177.3+ via `PermissionRequest` | Older, unrecognised and prerelease versions get `notify` only, for completed turns. |
| Codex on Windows or through `alc` | Completed turns via `notify` only, no version check | None | Same fallback when `notify` is available. |
| Antigravity CLI (`agy`), direct on Unix | State changes and transcript, observed on 1.5.32 | Confirmation pending, observed on 1.5.32. Inspect the screen for the question. | No minimum is checked. The CLI needs to support the `statusLine` settings and report those states. |

These minimums describe when pairmux adds the flags. Claude Code 2.1.76 is where
`--plugin-dir` takes just one path. The project observed the hooks on 2.1.349 and 2.1.351.
The Codex hook identity used for per-run review was also checked against the Codex 0.178.0
source on 2026-12-17.
The version check accepts a complete `codex-cli X.Y.Z` release string. Set
`PAIRMUX_CODEX_HOOKS=notify` if a newer Codex asks you to review unexpected hooks.

On Windows use `-- codex` for turn ends. Windows `--cmd` lines, Claude Code and agy on Windows,
and `agy` through `alc` get no pairmux hooks. On Unix a simple literal `--cmd` line can also
work, including leading assignments, `exec` or `env`. Pipelines and shell expansions are left
alone. With `-- env …` the program pairmux sees is `env`.

## Limits

`agent.hooks: active` in the reply to `new` means pairmux supplied the flags. It includes
Codex in `notify`-only mode. A CLI can still skip a hook or display a dialog it never reports.
If a wait times out, look with `pairmux peek worker --screen` before sending more input.

With no active hooks, `wait --turn` falls back to two seconds of unchanged screen text by
default. `ask` returns the settled screen. A motionless screen can also mean the agent is
waiting for you. This fallback applies separately to each worker in a
[multi-terminal wait](./cli-reference.md#wait). A `gathered` reply can contain both
`turn-end` and `stable` entries. Check the latter on screen.
