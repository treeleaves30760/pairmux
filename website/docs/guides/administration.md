---
title: Deploying pairmux in an organisation
description: "Pin and distribute pairmux, install behind a proxy or offline, manage per-user settings and journals, and upgrade or remove each installation."
---

# Deploying pairmux in an organisation

Choose one install channel per machine and use it for upgrades too. If your team requires
approved versions or an internal mirror, distribute a verified wheel, RPM or archive and
**skip `pairmux update`**. It replaces a uv tool's existing pin and index settings.

Check [Compatibility](../compatibility.md) for platforms and [Security overview](../security.md)
for the data a terminal retains. Give each person their own OS account. All agents running
as one user share that user's access.

## Choose and pin a version

Replace `X.Y.Z` below with your approved release number. GitHub tags use a leading `v`.
Stable wheel versions and release filenames omit it. [Verify the download](../security.md#how-to-verify-a-release)
before making it available to other machines.

| Channel | Install the approved build |
| --- | --- |
| uv tool | `uv tool install "pairmux==X.Y.Z"`. Python 3.9+ is needed to install the wheel. uv can fetch Python if needed. |
| pip or pipx | In a dedicated environment use `python -m pip install "pairmux==X.Y.Z"`, or use `pipx install "pairmux==X.Y.Z"`. |
| Website installers | Download and review [install.sh](https://pairmux.treeleaves30760.com/install.sh) or [install.ps1](https://pairmux.treeleaves30760.com/install.ps1). Run `bash install.sh --version vX.Y.Z --dry-run` or `.\install.ps1 -Version vX.Y.Z -DryRun`. Remove the dry-run option to install a persistent uv tool. |
| Homebrew | The [tap](https://github.com/treeleaves30760/homebrew-pairmux) publishes one cask and updates it for stable tags. For an exact version keep a reviewed copy of that cask and its hashes in a managed tap, or use the matching archive. |
| Linux RPM | `sudo dnf install ./pairmux_X.Y.Z_linux_amd64.rpm` for x86-64. Substitute `arm64` for ARM64. The package recommends tmux 3.2+. There is no project Yum repository or current APT package. |
| GitHub archive | Choose `pairmux_X.Y.Z_linux_amd64.tar.gz`, for example. Substitute `darwin` on macOS and `arm64` on ARM64. On Windows use `pairmux_X.Y.Z_windows_amd64.zip` or its `arm64` equivalent. Extract and place `pairmux` or `pairmux.exe` in a directory on PATH. |
| Source | Distribute a complete checkout of a reviewed tag or commit. Record that revision with the binary. See [Build offline](#build-offline). |

For the public Homebrew cask, review the tap before trusting it. Homebrew 7+ requires the
trust step. The cask installs tmux and removes the macOS quarantine attribute from the binary.

```bash
brew tap treeleaves30760/pairmux
brew trust --tap treeleaves30760/pairmux
brew install --cask treeleaves30760/pairmux/pairmux
```

Check `pairmux version` and `pairmux doctor` as the user who will run the agent. If a different
version appears, check `command -v pairmux` on Unix or `Get-Command pairmux` in PowerShell.
For a former Debian installation, see [Migrating from APT](../migrating-from-apt.md).

## Proxies and internal mirrors

A forward proxy can provide access to public PyPI. An internal package index needs a different
installation command.

Before importing a wheel, RPM or archive into a mirror, [verify the download](../security.md#verifying-a-download).
Check the SHA-256 and, for 1.13.0 and later releases, the GitHub attestation against the approved
tag and commit. Record the digest and check that the mirror serves the same bytes.

| Operation | What to configure |
| --- | --- |
| Terminal operations and MCP | Local sockets and stdio. Configure the proxy separately for any agent or program that needs the network. |
| HTTP notifications | Go's default HTTP transport uses `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`, including lowercase forms. For an internal webhook, check the exclusions and the system trust store. |
| `install.sh`, `install.ps1` and `pairmux update` | The scripts and updater preserve `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY` and their lowercase forms, plus `SSL_CERT_FILE`, `SSL_CERT_DIR` and `CURL_CA_BUNDLE`. Each download tool decides which of these it uses. In WSL set them in the Linux environment. |
| Mirror-only machines | Invoke uv or pip yourself against the approved source, or transfer an approved local artifact. Repeat that procedure for upgrades. |

The scripts and updater run uv with `--no-config`, so it ignores `uv.toml`. They remove
inherited `UV_*`, `CARGO_DIST_*`, `INSTALLER_*` and `CARGO_HOME` settings before invoking uv.
That includes `UV_NATIVE_TLS` and `UV_INDEX_URL`. They use
`--default-index https://pypi.org/simple` and `--no-sources --no-build --no-cache`.
On WSL1, `install.sh` and `pairmux update` replace `--no-cache` with `--cache-dir` and an empty
temporary directory of their own, removed afterwards, and try the install once more if it fails;
uv 0.14 needs that there.
Public wheel downloads can also need `files.pythonhosted.org`.

The website scripts come from `pairmux.treeleaves30760.com` and can bootstrap uv from
`astral.sh`. When `install.sh` fetches the uv installer or the WSL launcher fetches
`install.sh`, they use `curl -q` or `WGETRC=/dev/null wget` to ignore `.curlrc` and `.wgetrc`.
Native Windows uses `Invoke-WebRequest`. uv may fetch a managed Python from upstream.
The updater needs uv already installed. Preinstall an approved uv and Python if bootstrap
downloads are blocked.

For an internal Python index, run uv directly. Substitute your mirror's URL and clear any
`UV_*` settings that point to other indexes. With no public access, use an installed Python 3.9+.

```bash
uv tool install --no-config --no-python-downloads --no-build \
  --default-index https://packages.example.org/simple "pairmux==X.Y.Z"
```

For a machine with no index access, copy the **matching wheel** to the machine. Use its actual
filename in place of `./FILE.whl` and select an installed interpreter. The first example creates
a persistent uv tool. The second installs into an active Python environment.

```bash
uv tool install --offline --no-index --no-build --no-python-downloads \
  --python python3 ./FILE.whl
```

```bash
python -m pip install --no-index --no-deps ./FILE.whl
```

On Windows use the installed Python's path if it is not called `python3`. Without Python,
distribute the verified tarball or zip. You can also serve the RPM from an internal repository
or copy it from an artifact store. Account for any dependencies dnf resolves from configured
repositories.

## Build offline

Stage the full source tree, including `skills/` and other embedded files, and a local Go
toolchain no older than the `go` line in `go.mod` (1.26.12 today). The command below does
not download one, so an older patch release stops with an error naming the version it
needs. `go.mod` has no third-party modules. On macOS or Linux check that `~/.local/bin`
is on PATH and that the destination is free. From the repository root, run the following.

```bash
GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 go build -o pairmux ./cmd/pairmux &&
  mkdir -p "$HOME/.local/bin" &&
  install -m 0755 pairmux "$HOME/.local/bin/pairmux"
```

In a Windows PowerShell build session use the following command sequence, then copy
`pairmux.exe` to your chosen directory.

```powershell
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
$env:CGO_ENABLED = '0'
go build -o pairmux.exe ./cmd/pairmux
```

A plain `go build` reports `0.1.0-dev`. On Unix, `make build VERSION=X.Y.Z` stamps the version
you supply into `bin/pairmux`. Keep your build records even when the stamp matches a release.

For a Python installation from that checkout, the in-tree build backend needs no packages
from an index. With the local toolchain and interpreter in place use
`python -m pip install --no-index --no-deps .` or `uv tool install --offline --no-python-downloads .`.
This builds a host-only development wheel. With no Go toolchain, set `PAIRMUX_PREBUILT_BINARY`
to the absolute path of a verified binary for the interpreter's platform. The backend checks
its platform and packages it unchanged. The binary keeps its own version stamp.

## Per-user configuration

An absolute `XDG_CONFIG_HOME` selects `$XDG_CONFIG_HOME/pairmux` on any platform. Otherwise
use `~/.config/pairmux` on macOS and Linux or `%APPDATA%\pairmux` on Windows, falling back
to the home-relative location if AppData is unavailable.

| File | What to do |
| --- | --- |
| `policy` | Run `pairmux policy init` for starter rules or place your own file there. Test it without running a command with `pairmux policy check "git push --force origin main"`. An absent default file means no policy. An explicit `PAIRMUX_POLICY` must exist. See [Approval policy](./approval-policy.md). |
| `notify.conf` | Keep credentials per user. From a person's own shell run `pairmux notify add` and supply the target on stdin. Use one URL or `cmd …` per line. `pairmux notify` shows the effective targets. `pairmux notify test` sends a real test. See [Off-desk notifications](./human-collaboration.md#reach-me-when-im-away). |

Use `0700` for the config directory and `0600` for the files on Unix. Check inherited ACLs on
Windows. Review command targets as executable code. To connect an agent, preview the separate
user-level skill and MCP changes with `pairmux setup --mcp --dry-run`.
[Per-run agent hooks](../security.md#agent-hooks) need no such installation.

## State and runtime directories

| Data | Default and override |
| --- | --- |
| Terminal journals | `PAIRMUX_STATE_DIR` is the root itself. Otherwise pairmux uses `$XDG_STATE_HOME/pairmux`, then `~/.local/state/pairmux` (on Windows, `%USERPROFILE%\.local\state\pairmux`). |
| Built-in runtime on Unix | `$PAIRMUX_TMPDIR`, else `$TMUX_TMPDIR`, else `/tmp`, followed by `pairmux-<uid>/`. |
| Built-in runtime on Windows | `%LOCALAPPDATA%\pairmux\run` or `%PAIRMUX_TMPDIR%\run`. |
| tmux on Unix | `$TMUX_TMPDIR/tmux-<uid>/`, normally `/tmp/tmux-<uid>/`. `PAIRMUX_TMPDIR` changes only the built-in backend. |

For a new installation set an absolute local path in the environment that launches the
user's shell, agent and MCP client. For example, if home directories are on a network share,
provide a private directory on each workstation.

```bash
export PAIRMUX_STATE_DIR="/local/state/$USER/pairmux"
```

```powershell
$env:PAIRMUX_STATE_DIR = Join-Path $env:LOCALAPPDATA 'pairmux\state'
```

Keep the same state root for every client using an endpoint. To move existing history, first
finish the work and stop its terminals, copy the whole root including `.sockets/` with private
permissions intact, then change the setting for all clients. Check `pairmux doctor` and
`pairmux ls --plain` before retiring the old copy. Changing the variable does not move files or
change a running server's journal paths.

Each endpoint has its own `.sockets/<hash>/` directory. Changing backend, socket name or runtime
root can make a different set of terminals appear. Use the original settings to find the old
ones. The built-in socket path has a 100-byte limit. Choose a short writable runtime root if
the path is too long. On Unix the built-in socket is private from creation. The server
cannot start if it cannot set mode `0600`.

**Network filesystems are untested.** Journal and approval locks use `flock` on Unix and
`LockFileEx` on Windows. Keep the state and sockets local to one host and one user. See
[What is stored and where](../security.md#what-is-stored-and-where) before backing up journals.

## Log growth and clean-up

A long-running build or a full-screen program can grow `raw.log` indefinitely. Once it exceeds
**256 MB** (256 MiB), `run`, `peek` and `wait` can warn in `next`. The warning does not stop
logging. `pairmux doctor` shows usage for the selected endpoint. There is no scheduled cleanup.

Preview a sweep and review the paths before deleting anything. The second command removes
the matching history permanently. Seven days is an example.

```bash
pairmux prune --older-than 7d --dry-run
pairmux prune --older-than 7d
```

- `kill` keeps history. To rotate a live journal, finish the work, stop that terminal with
  `pairmux kill build` and recreate it with `pairmux new --name build` and its original options.
  Reusing a name replaces the one `build.prev` archive. Save any older archive you need first.
- `pairmux prune build --dry-run` lists what that name would lose. On a live terminal only its
  `.prev` is eligible. For dead terminals, pruning can also remove orphaned child layers.
  Without a name it sweeps the selected endpoint. Repeat for other endpoints as needed.
- The age filter uses the modification time of `raw.log`, falling back to the directory's time.
  A new note alone does not refresh the log. A held journal write lock can cause a skip.
  For an orphaned child layer, pairmux checks the layer directory as a unit. It can remove
  newer or locked journals inside. Check those paths in the dry run and review any `issues`.
- For a program whose output you do not want to retain, consider `new --no-log`. Read the
  [limits on secret handling](../security.md#secrets) first.

## Upgrade and uninstall

Finish work in live terminals before replacing the executable, especially on Windows. An
already running built-in server can keep the old version until it exits. Verify the selected
executable and run `pairmux doctor` after an upgrade.

| Installed with | Upgrade | Remove |
| --- | --- | --- |
| uv tool, Bash or PowerShell installer | Repeat the chosen uv install with `--reinstall` and the new pin or wheel, or rerun the script with the new pin. Use `pairmux update` only if the public stable release is wanted. | `uv tool uninstall pairmux` in the environment that owns the tool. For WSL run it inside that distribution. |
| pip | `python -m pip install --upgrade "pairmux==X.Y.Z"` in the same environment, or repeat the local wheel install with the new file. | `python -m pip uninstall pairmux` |
| pipx | Remove and reinstall the pinned package with `pipx install "pairmux==X.Y.Z"`. | `pipx uninstall pairmux` |
| Homebrew | `brew upgrade --cask treeleaves30760/pairmux/pairmux` or update your managed tap first. | `brew uninstall --cask pairmux` |
| RPM | `sudo dnf upgrade ./pairmux_X.Y.Z_linux_amd64.rpm` or deploy the approved version from your RPM repository. | `sudo dnf remove pairmux` |
| Archive or native build | Verify or rebuild the next revision, then replace the executable you installed. | Remove the copied binary and any man page you installed by hand. |
| Checkout installed as a Python package | Rebuild the new revision with `uv tool install --offline --reinstall .` or `python -m pip install --no-index --force-reinstall .`. | Use the same uv or pip uninstall command as above. |

`pairmux update` checks for a persistent uv tool installation and a canonical release version.
It checks the receipt and entrypoint, asks uv for a stable wheel at or above the running
numeric version, then checks the replacement. A same-version reinstall reports `refreshed`.
It offers no pin or mirror flag and no guaranteed rollback.

Uninstalling the executable leaves user data behind. Before removal, use `prune --dry-run`
and delete only history you no longer need. Review remaining state, config, exported recordings,
skills and MCP registrations separately. Revoke unused notification credentials.

## Troubleshooting

Start with [`pairmux doctor`](../cli-reference.md#doctor) from the same environment as the agent.
It checks the backend, state path, shell on a temporary endpoint, notification setup and any
custom prompt expression. In scripts check `status` in `pairmux --json doctor`. Individual
problems can produce `issues` even when the command exits successfully. For a missing terminal,
compare the backend, socket name and directory settings in the two environments.

For a built-in server problem, check `server_logs.current` and `server_logs.previous` in
`pairmux --json doctor`. Each path appears only if the file exists. After a crash the next
start saves the last 1 MiB as `<socket>.log.1`. If archiving fails, check `<socket>.log` for
the warning. At that startup the server keeps the newest 2 MiB of logs larger than 4 MiB.

## Environment variables

### Settings for the CLI

| Variable | Effect |
| --- | --- |
| `PAIRMUX_BACKEND` | `auto` (default), `tmux` or `builtin`. `native` and `internal` also select the built-in server. New panes normally inherit the chosen backend. |
| `PAIRMUX_SOCKET` | Endpoint name, default `pairmux`. `--socket` wins. A new pane normally gets its own child endpoint. |
| `PAIRMUX_STATE_DIR` | Root for endpoint state. A new pane normally receives the root used to create it. |
| `PAIRMUX_TMPDIR` | Short root for built-in sockets, locks and diagnostic logs. |
| `PAIRMUX_SHELL` | Overrides `SHELL` and the platform default for new interactive shells. |
| `PAIRMUX_POLICY` | Explicit path to the required policy file. |
| `PAIRMUX_SECRET_PROMPT_RE` | Extra Go regular expression for secret prompts. Invalid patterns are ignored and reported by `doctor`. |
| `PAIRMUX_CONSOLE_PROBE` | On Windows, `0`, `off`, `false` or `no` disables the console helper for prompt detection. |
| `PAIRMUX_AGENT_HOOKS` | Set to `0` in the environment that runs `pairmux new` to disable automatic agent hooks, even with `--env-stdin`. |
| `PAIRMUX_CODEX_HOOKS` | `notify` keeps only Codex turn-end notifications. pairmux reads it from the launched program's environment. With `--env-stdin`, include it in the piped records. |
| `PAIRMUX_NOTIFY` | Whitespace-separated push targets. `off` disables all off-desk delivery, including command hooks. |
| `PAIRMUX_NOTIFY_CMD` | A shell command for off-desk delivery. Either nonempty notification setting replaces `notify.conf`. |
| `PAIRMUX_PEEK_AS` | Identity for `peek --diff` unless `--as` is given. MCP assigns one per server if unset. |
| `PAIRMUX_NO_TUI` | Any nonempty value keeps a plain `ls` from opening the TUI. |
| `PAIRMUX_TUI_AMBIGUOUS_WIDTH` | Override the TUI's width probe for ambiguous characters with `1` or `2` cells. |
| `PAIRMUX_ATTACH_HINT` | `0` hides the initial hint and tmux menu. `1` requests guidance even with `--quiet`. Streaming attach has no hint. |

### Set by pairmux

Leave these out of workstation profiles. `new --bare` skips the usual pane additions.
Notification command hooks receive their own variables and the title and message on stdin.

| Variable | Purpose |
| --- | --- |
| `PAIRMUX` | `1` marks a pairmux terminal. |
| `PAIRMUX_NAME` | Terminal name in the owner's layer. |
| `PAIRMUX_OWNER_SOCKET` | Endpoint that owns the terminal and receives its reports. |
| `PAIRMUX_SCOPE` | Highest layer a nested pairmux command may drive. |
| `PAIRMUX_STATE_NAMESPACE` | State directory of the endpoint that owns the terminal. |
| `PAIRMUX_TERMINAL_DIR` | This terminal's own state directory. |
| `PAIRMUX_BUILTIN_PANE` | Built-in socket and pane ID used to detect an attach to the same pane. |
| `PAIRMUX_ATTACH_PARENT` | `tui` tells attach it was launched from the session manager. |
| `PAIRMUX_ESC` | Escape character for the cmd.exe completion marker. |
| `PAIRMUX_BEL` | Bell character that terminates the cmd.exe escape sequence. |
| `PAIRMUX_EOC` | Boundary text following the cmd.exe completion marker. |
| `PAIRMUX_NOTIFY_TITLE` | Notification title. |
| `PAIRMUX_NOTIFY_MESSAGE` | Notification body. |
| `PAIRMUX_NOTIFY_TERMINALS` | Terminal paths separated by spaces. |
| `PAIRMUX_NOTIFY_ATTACH` | One attach command per line. |
| `PAIRMUX_NOTIFY_PROJECTS` | One project directory basename per line. |
| `PAIRMUX_NOTIFY_HOST` | Host name used in the notification. |
| `PAIRMUX_NOTIFY_TEST` | `1` for a test delivery, otherwise omitted. |

### Installers and source packaging

| Variable | Effect |
| --- | --- |
| `PAIRMUX_INSTALL_DIR` | Both scripts use this executable directory, default `.local/bin` under the user's home. |
| `PAIRMUX_VERSION` | PowerShell installer release pin or source wheel version override. Bash uses `--version`. Clear it after use. |
| `PAIRMUX_INSTALL_TARGET` | PowerShell target, `native` by default or `wsl`. |
| `PAIRMUX_WSL_DISTRO` | Distribution for the PowerShell installer's explicit WSL target. |
| `PAIRMUX_DRY_RUN` | PowerShell dry run for nonempty values except `0`, `false`, `no` and `off`. Bash uses `--dry-run`. |
| `PAIRMUX_PREBUILT_BINARY` | Absolute path of the binary to package from a checkout instead of compiling with Go. |

<details>
<summary>Repository scripts, tests and example names</summary>

These names appear in the repository but do not configure an installed pairmux CLI.

| Variable | Used by |
| --- | --- |
| `PAIRMUX_REPO` | Tap credential script, repository holding the release secret. |
| `PAIRMUX_TAP_REPO` | Tap credential script, destination Homebrew repository. |
| `PAIRMUX_IT_BACKEND` | Integration tests, select `tmux` or `builtin`. |
| `PAIRMUX_TEST_SOURCE_INSTALL` | Packaging tests, `0` skips source installs and `1` requires their tools. |
| `PAIRMUX_TEST_UV` | uv executable for source packaging and offline update tests. |
| `PAIRMUX_TEST_PYTHON` | Python executable for offline update tests. |
| `PAIRMUX_TEST_UV_DECOY_MARKER` | Records unexpected use of a decoy executable in updater tests. |
| `PAIRMUX_TEST_REFRESH_MODE` | Selects the simulated replacement behaviour in release acceptance tests. |
| `PAIRMUX_TEST_EVENTS_HELPER` | Selects the events test child process. |
| `PAIRMUX_TEST_EVENTS_ARGS` | Arguments for that events child. |
| `PAIRMUX_TEST_EVENTS_OUT` | Output and readiness file prefix for that child. |
| `PAIRMUX_TEST_RELEASELOG_CHILD` | Log path for the Windows log cleanup test child. |
| `PAIRMUX_UPDATE_TEST_CHILD` | Selects a subprocess mode in updater tests. |
| `PAIRMUX_UPDATE_TEST_MARKER` | File written by the updater's output-drain test. |
| `PAIRMUX_UPDATE_UV_INTEGRATION_HELPER` | Configuration path for the uv integration test child. |
| `PAIRMUX_UPDATE_WINDOWS_CHILD` | Starts a waiting executable for Windows replacement tests. |
| `PAIRMUX_FAKE_VERSION` | Version reported by the Windows installer's fake binary. |
| `PAIRMUX_UV_TEST_LOG` | Argument log for the Windows installer's uv stub. |
| `PAIRMUX_UV_TEST_MODE` | Failure mode for that uv stub. |
| `PAIRMUX_UV_TEST_PAIRMUX` | Fake executable copied by that uv stub. |
| `PAIRMUX_UV_TEST_TOOLS` | Tool directory for that uv stub. |
| `PAIRMUX_WSL_TEST_LOG` | Argument log for the PowerShell installer's WSL stub. |
| `PAIRMUX_WSL_TEST_MODE` | Failure mode for that WSL stub. |
| `PAIRMUX_ARCH` | Shell variable in download examples for the release architecture. |
| `PAIRMUX_OS` | Shell variable in download examples for the release OS. |
| `PAIRMUX_ARCHIVE` | Archive filename in download examples. |
| `PAIRMUX_PACKAGE` | RPM filename in download examples. |

</details>
