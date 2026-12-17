---
title: Security overview
description: "What a pairmux agent can do, where terminal data is kept, what leaves the machine and which protections you can rely on."
---

# Security overview

**One user's pairmux is one trust domain.** A driving agent and a person can read and type into
the same live terminal. If you would not give a program access to that account's shell and files,
run it under a separate account or in an isolated environment.

To report a vulnerability, follow the [security policy](https://github.com/treeleaves30760/pairmux/blob/main/SECURITY.md).

## Who can do what

pairmux is a local CLI. A multiplexer, either tmux or pairmux's built-in server, keeps the
terminal alive between calls. Detaching or timing out on a wait leaves the program running.

| Actor | Access |
| --- | --- |
| You | Inspect the journal or live screen, attach, type, approve or deny held input, stop terminals and delete history. Attaching shares the input line with the agent. |
| Driving agent | Through the CLI or MCP tools, start programs, run commands, read output, send input and stop terminals. After you sign in, it can continue using the authenticated session. |
| Program in the terminal | Runs with the launching account's permissions, gets the pane environment, reads what you type and controls what it prints. It can present a misleading prompt or print a secret. |
| Other local users | Access depends on filesystem permissions and ACLs. Someone who can connect to the server socket can control its terminals. Someone who can read the state directory can read retained history. |

By default, a program that runs pairmux from inside a terminal gets a child socket and
`PAIRMUX_SCOPE`. The CLI limits it to its own layer and descendants. `pairmux report` sends a
note up to the program's own terminal. This [hierarchy](./guides/agent-hierarchy.md) helps
cooperating agents avoid driving the wrong terminal. A process running as you can change its
environment or use the socket directly.

## What is stored and where

### Terminal state

The state root is `PAIRMUX_STATE_DIR` if set, otherwise `$XDG_STATE_HOME/pairmux`, otherwise
`~/.local/state/pairmux`, including on macOS and Windows. Without a home directory the last
fallback is relative to the current directory. Use an absolute path on a private local disk.

Each terminal normally has a directory at `<root>/.sockets/<hash>/<name>/`. The SHA-256 hash
identifies the backend's endpoint, including its socket location. It separates names without
concealing the data. The endpoint directory also holds name reservations in `.locks/` and
can contain `shim-bash.rc` or `shim-zsh/` for shell integration. Old journals directly under
the root remain readable for the conventional default tmux endpoint.

| In the terminal directory | Contents |
| --- | --- |
| `raw.log` | Raw output bytes, including escape sequences and anything the terminal or program echoes. The built-in server can also record output timing in `raw.timing`. |
| `index.jsonl` | Events including `run` command text, offsets, exit codes, notes, approval requests and decisions, turn previews and permission prompts. An ordinary `sent` event records the form of input, such as `text+enter`. |
| `meta.json` | Name, pane, terminal device, shell, working directory, socket, creation time, mode, logging and agent hook settings. `exit.json` holds an exit record when available. |
| `turns/` | Final agent messages as Markdown. Writing a message trims old files beyond 200. Previews can remain in the index. |
| `approval.json` | One pending request, including the held text or original hex bytes, associated keys and Enter flag, rule, requester, time, pane and request ID. The decision clears this file. |
| `peek/` | `peek --diff` saves screen rows per caller. It keeps up to 16 baselines and treats one older than 30 minutes as stale. That time limit does not erase the file. |
| Other files | Write, send and approval locks, hook files and markers, and `push.stamp` for notification rate limiting. On tmux, `.pane-env` briefly holds the launch environment. |

On Unix, pairmux creates state directories with mode `0700` and journal, lock, turn, hook and
approval files with `0600`. `new` also sets the terminal directory to `0700`. Check existing
directories and files yourself. Opening a journal does not reset all existing permissions.
On Windows, check the inherited ACLs on the state and config trees. The special runtime DACL
below applies only to the built-in runtime directory.

There is **no automatic journal retention period or size limit**. `kill` keeps the journal and
tries to remove saved screens and pending requests. Reusing a dead name moves its directory to
`<name>.prev`, replacing the previous archive. Use [`prune`](./guides/administration.md#log-growth-and-clean-up)
to delete retained state. It does not erase separate exports, backups or an agent's own history.

### Sockets and configuration

The default socket name is `pairmux`. `--socket` overrides `PAIRMUX_SOCKET`.

| Location | How it is chosen and protected |
| --- | --- |
| tmux on Unix | pairmux calls `tmux -L <name>`. tmux manages the socket under `$TMUX_TMPDIR/tmux-<uid>/` or `/tmp/tmux-<uid>/`. |
| Built-in on Unix | `$PAIRMUX_TMPDIR`, else `$TMUX_TMPDIR`, else `/tmp`, followed by `pairmux-<uid>/`. Created `0700`. Both client and server check for a directory owned by the user with no group or other access. The socket is private from creation. Startup fails if the server cannot set mode `0600`. |
| Built-in on Windows | `%LOCALAPPDATA%\pairmux\run` or `%PAIRMUX_TMPDIR%\run`. Creation uses a protected DACL granting full access to the current user and SYSTEM. For an existing directory pairmux checks the owner against the user or token's default owner From 1.13.1 it also refuses a null DACL, and any allow entry for a principal other than the current user, the token's default owner, SYSTEM or `BUILTIN\Administrators`. |
| User config | `$XDG_CONFIG_HOME/pairmux` if the variable is an absolute path, otherwise `%APPDATA%\pairmux` on Windows when available, otherwise `~/.config/pairmux`. |

The built-in directory holds a `.sock` socket, `.lock` and `.start` locks and a diagnostic `.log`
per endpoint. Lock and log files are created `0600` on Unix. The server exits after about
30 seconds without terminals or clients and normally removes its socket, lock and current log.
After a crash the next server saves the last 1 MiB as `.log.1`. Clean exits leave that archive
in place. If archiving fails, the server warns and keeps the current log, retaining its newest
2 MiB if it exceeds 4 MiB. `pairmux doctor` lists both paths when present.
The Windows console probe also caches readings under
`pairmux-console` in the system temporary directory.

`pairmux policy init` creates `policy`. `pairmux notify add` writes `notify.conf`, which can
contain credentials and shell commands. Both create missing directories with `0700` and files
with `0600` on Unix. `notify add` also sets an existing file to `0600`. Keep that file private.

## Secrets

- **Avoid recording program output.** Use `pairmux new --name login --no-log -- ssh staging`
  for a program terminal (`--cmd` or `-- program`). `raw.log` stays empty. Agent hooks still
  record events but omit reply and permission text and skip turn files. You can still attach
  or use `pairmux peek login --screen`. With no log, `peek` skips prompt detection.
  Metadata, notes, held input and the program's own logs can still contain sensitive data.
  On a `--no-log` terminal, `peek --diff` returns the live screen as `--screen` does and writes no baseline (1.13.1 and later; earlier releases saved one).
  **Avoid `peek --diff` on other sensitive screens**, where it does save a baseline.
- **Pass a limited environment.** `new --env-stdin` reads NUL-separated `KEY=VALUE` records
  from a pipe as the base environment. This keeps the values out of pairmux's command line.
  The built-in backend sends them over the local socket. tmux uses a `0600` `.pane-env` file
  that the pane helper reads and unlinks on startup. An interrupted launch can leave it behind.
  The program and any agent version probe can read the values. `--bare` skips the usual pane
  additions and leaves inherited variables in place. Empty input with `--bare --env-stdin`
  starts the program with an empty environment (Windows still supplies `SYSTEMROOT` if absent). Before 1.13.1 the built-in backend on macOS and Linux let the program inherit the server's environment instead; the fix takes effect once a server started by an older release has exited.
- **Hand credentials to a person.** On a quiet running terminal, pairmux looks for line input
  with echo disabled and for wording such as `Password:` or `OTP:`. On Windows it can probe
  console input mode. Extend the wording with `PAIRMUX_SECRET_PROMPT_RE`. A recognised secret
  prompt produces `awaiting-input` with advice to wait. The agent can run
  `pairmux wait deploy --human --notify`. Check the program and destination yourself, then
  `pairmux attach deploy` and answer in the pane. Detection can miss prompts and does not
  disable `send`. See [Human collaboration](./guides/human-collaboration.md).
- **Review every export.** Both cast and HTML [exports](./guides/export-replay.md) mask
  recognised credentials, answers to password-style prompts and the exporting machine's home,
  user and host by default. Add patterns with `--redact RE`. `--keep-identity` skips identity
  masking and `--no-redact` disables masking. A bare password, customer data or a partially
  redrawn token can survive. `PAIRMUX_SECRET_PROMPT_RE` masks the answer after the matched
  prompt even when the pattern contains capture groups (1.13.1 and later; before that, write the pattern with noncapturing groups).
  Redaction only affects the export. It leaves the journal intact.

## Network behaviour

pairmux sends no telemetry and opens no TCP or UDP listener. Its terminal servers use local
Unix-domain sockets, including AF_UNIX on Windows. `pairmux mcp serve` reads JSON-RPC on stdin
and writes replies on stdout. Give access to that process only to clients you trust to drive
your terminals.

| When | What can leave the machine |
| --- | --- |
| `wait --notify` or `notify test` | Desktop notification by a local helper. If configured, HTTP(S) POSTs to ntfy, Slack, Discord, Telegram, Bark or generic webhook targets, or a local shell command. |
| `pairmux update` | Runs uv against `https://pypi.org/simple` for a wheel from public PyPI. Downloads can use `files.pythonhosted.org`. No periodic update check runs in pairmux. |
| Website installers | Scripts from `pairmux.treeleaves30760.com` use the same PyPI source. If uv is missing they fetch `https://astral.sh/uv/install.sh` or `install.ps1`. uv can also download Python. |

A push can identify the host, terminal path, project directory basename and how to attach or
approve. It omits pane output, prompt text and the held command. HTTP delivery uses Go's
default transport with `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` or their lowercase forms.
Plain HTTP targets are accepted. Use HTTPS. `PAIRMUX_NOTIFY=off` disables off-desk delivery,
including command targets, and leaves desktop alerts available.

**Notification limits.** `notify add` is for humans. It checks the same agent environment
markers as `approve` and accepts piped input. Agents can run `notify test` and `wait --notify`.
A nonempty `PAIRMUX_NOTIFY` or `PAIRMUX_NOTIFY_CMD` replaces `notify.conf` for that invocation.
An agent that controls its environment can therefore trigger an HTTP POST to a destination
it chooses or run a `cmd` target without changing the file.

The agent, shell, notification command, package manager and programs you start have their own
network access. See [Proxies and internal mirrors](./guides/administration.md#proxies-and-internal-mirrors)
for installer restrictions.

## Agent hooks

For a recognised agent, `new` can run the CLI with `--version` and add arguments for this
launch. Each hook calls `pairmux hook <tool> <event> --dir <terminal-dir>`. pairmux writes its
hook files and turn records only inside that terminal's state directory. It does not edit your
agent settings. Installing a skill or registering MCP with `pairmux setup` is a separate,
persistent change.

| Agent | What `new` adds |
| --- | --- |
| Claude Code | `--plugin-dir <terminal-dir>/claude-plugin` with `.claude-plugin/plugin.json` and `hooks/hooks.json`. It leaves existing `--settings` and `--plugin-dir` flags in place. Events are `UserPromptSubmit`, `Stop`, `StopFailure`, `PermissionRequest` and `Notification`. `PostToolUse` and `PostToolUseFailure` check for resumption after a prompt. |
| Codex | `-c check_for_update_on_startup=false` and `-c notify=[…]` to run `pairmux hook codex notify --dir <terminal-dir>` on completed turns. The top-level `notify` program, if any, from `$CODEX_HOME/config.toml` or `~/.codex/config.toml` receives the same payload through `--then`. An explicit command-line `notify` or an unreadable configuration prevents these additions. |
| Codex with native hooks | Also `-c hooks.<event>=[…]` for `UserPromptSubmit`, `PermissionRequest`, `PostToolUse`, `Stop` and `Interrupt`. `-c hooks.state={…}` marks just those five session-flag definitions as reviewed by SHA-256 hash for this run only. No review is written to `config.toml`. Setting `hooks` or `hooks.*` on the command line leaves only the `notify` integration. |
| Antigravity CLI (`agy`) | `--settings` with inline JSON adds a `statusLine` command running `pairmux hook agy statusline --dir <terminal-dir>` with `stack_with_default: true`. pairmux checks both supplied settings and `~/.gemini/antigravity-cli/settings.json`. An existing status line or unreadable settings prevent the addition. The hook reads agy's transcript to recover the final reply. |

Even with `--no-log`, the Codex notification payload travels in process arguments. If you
pass agy a settings file, merging the hook puts a snapshot of those settings on the command
line too. Other processes with access to the arguments can read them.

Use `new --no-agent-hooks` for one launch or set `PAIRMUX_AGENT_HOOKS=0` in the environment
that runs `pairmux new`. `--bare` also skips hooks unless you add `--agent-hooks`, which
leaves host arguments in place. A bare agy launch with its own `--settings` therefore gets
no hooks.

To keep only Codex turn ends, set `PAIRMUX_CODEX_HOOKS=notify` in the launched program's
environment. With `--env-stdin`, include that record in the pipe. For a recognised Unix
`--cmd` line, pairmux also applies leading assignments and `env -u` removals before checking
the setting. See [Compatibility](./compatibility.md) for the platform and version rules.

## Approvals and policy

The per-user `policy` file is optional. Each line contains `ask`, `deny` or `allow`, a Go
regular expression and an optional `# reason`. The first match wins for each text checked.
`deny` refuses input with `E_POLICY`. `ask` holds it for a decision. Only `allow` requires a
whole-text match. Unmatched text passes. For hex input, a `deny` on any checked line refuses
the whole call. Otherwise any `ask` holds it. An `allow` covers only its own line. A malformed
file, a read error or a missing explicit `PAIRMUX_POLICY` file stops the operations that check it.

<!-- policy-coverage -->

pairmux checks `run`, nonempty `send --text`, printable lines in one `send --hex` call and the
message in `tell` or `ask` before adding the brief. It also checks `new --cmd` and the shell-quoted
arguments after `new --`. Both `ask` and `deny` refuse a matching launch without reclaiming a dead
terminal or replacing its archive. The rules do not match
named keys, inspect typing while attached or assemble a command split across calls.

A pending request blocks further input from `run`, `send --text`, `send --hex`, `tell` and `ask` on
that terminal. It also blocks `--enter` and key lists containing `Enter`, `KPEnter`, `C-m` or `C-j`.
Other keys such as `C-c` still work. For a held `send`, `ls` and the TUI show quoted text or bytes,
the keys in order, any final Enter and whether the input submits.

`pending-approval` identifies a held request. In a batch, `E_BUSY` on that row means the
request was already there and the new delivery was refused. The agent waits with
`pairmux wait deploy --human`. From your own interactive shell, inspect `pairmux --json ls`
and use `pairmux approve deploy --id REQUEST_ID` or `pairmux deny deploy --id REQUEST_ID`.
In the TUI, press `y` on the row to review, then `y` or `n` to decide. Approval sends the
stored input to the original pane. From 1.13.1 a held `tell` or `ask` is delivered as `tell` would have
delivered it: `approve` checks again that the agent is free, adds the first-message brief, pastes the
message as one paste and presses Enter only if the paste appeared in an input box. Denial drops it. An agent can also withdraw the request
with `deny`. Requests have no expiry. Check the live context before approving.
See [Approval policy](./guides/approval-policy.md).

## Checks for known vulnerabilities

pairmux uses only the Go standard library. On pull requests, pushes to `main` and once a
week, [govulncheck](https://github.com/treeleaves30760/pairmux/blob/main/.github/workflows/govulncheck.yml)
checks the source against the Go vulnerability database. It uses the Go version selected
from `go.mod` and scans macOS, Linux and Windows on both amd64 and arm64, including tests
with the `integration` build tag.

A call path to a known vulnerable symbol fails the scan. The log also lists affected
imports with no call path. This checks the standard library the code uses. It does
not audit the compiler, cover vulnerabilities missing from the database or certify
binaries built with a different Go version.

## How to verify a release

The [release workflow](https://github.com/treeleaves30760/pairmux/blob/main/.github/workflows/release.yml)
pins GitHub Actions to commit hashes. For a version tag it runs checks and builds once with
[GoReleaser](https://github.com/treeleaves30760/pairmux/blob/main/.goreleaser.yaml) and
`CGO_ENABLED=0`. Validation checks archive contents against the built binaries, the RPM file
listing and SHA-256 sums. It builds six wheels from the same binaries and checks their `RECORD`
entries. The workflow runs the Linux x86-64 wheel and tests the preserved Windows x86-64 wheel
and zip before publication. The publish job uses the saved artifacts without rebuilding.
From 1.13.0 it generates a signed GitHub build provenance attestation for
the archives, RPMs, `checksums.txt` and wheels before staging a GitHub draft. It then
uploads the wheels to PyPI, publishes the release and updates the Homebrew cask for stable tags.

### Verifying a download

Download the archive or RPM and `checksums.txt` from the **same**
[GitHub release](https://github.com/treeleaves30760/pairmux/releases). Before extracting or
installing, compute the digest and compare all 64 hex digits with the row for that exact
filename. Stop if the row is missing or the digest differs. Replace `FILE` with your download.

| Platform | SHA-256 command |
| --- | --- |
| macOS | `shasum -a 256 FILE` |
| Linux | `sha256sum FILE` |
| Windows PowerShell | `Get-FileHash -Algorithm SHA256 -LiteralPath .\FILE` |

The manifest covers four tarballs, two zips and two RPMs. For a wheel use the SHA-256
published by PyPI for that file, or a digest your organisation recorded when it approved it.
Someone who replaces both the file and its checksum can make the hashes match.

For **1.13.0 and later releases**, use [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify)
to verify the original archive, RPM or wheel before extraction. You can also verify
`checksums.txt` itself.

```sh
gh attestation verify FILE --repo treeleaves30760/pairmux
```

`--repo` checks the repository. To require the release workflow, tag and commit too,
replace `vX.Y.Z` and `COMMIT_SHA` with the tag and full commit hash you approved.

```sh
gh attestation verify FILE --repo treeleaves30760/pairmux \
  --signer-workflow treeleaves30760/pairmux/.github/workflows/release.yml \
  --source-ref refs/tags/vX.Y.Z --source-digest COMMIT_SHA
```

Stop if verification fails. A successful check with these flags confirms that the
repository's release workflow at that commit attested to producing a file with this
digest. It cannot establish that the source is bug-free or that a package manager
delivered the same bytes.

- **PyPI** — Verify the downloaded wheel directly. Check that the SHA-256 of the wheel
  you install or distribute matches the digest of that attested wheel.
- **Homebrew** — Start with the SHA-256 of the verified release tarball. Both the
  cask's `sha256` for your platform and the hash of the tarball Homebrew fetched must match.

## Limits

- Scope and approvals are guardrails for cooperating agents. pairmux does not sandbox
  processes. `approve` checks interactive stdin and environment markers for pairmux and
  known agent shells. Those checks cannot prove who is present. A same-account process can
  change the markers, edit the policy, use another shell or run a script whose contents
  pairmux never sees.
- Journals are plaintext and editable by the account. They are unsuitable as tamper-proof
  audit logs. A handoff does not hide echoed input, stop observation or revoke access after login.
- The [release process](https://github.com/treeleaves30760/pairmux/blob/main/RELEASING.md)
  provides no separate file signatures or software bill of materials (SBOM).
  The macOS binary is not notarised. The cask removes its quarantine attribute.

## Team hardening checklist

- Separate people and untrusted workloads by OS account or isolated environment.
- Pin an approved build and keep its digest separately. Restrict write access to binaries and config.
- Check state, runtime and backup permissions. Set a review and pruning schedule.
- Limit inherited credentials. Use human handoff and review exports before sharing.
- Review agent hooks and notification destinations. Test policy rules with `pairmux policy check`.
