# Releasing pairmux

This repository owns the pairmux CLI, native binaries, Python wheel wrappers,
RPM packages, the canonical root installers, and the documentation site. The
homepage lives in the separate `treeleaves30760/pairmux-website` repository (see
[Websites and installer delivery](#websites-and-installer-delivery)). The
companion `pairmux-skills` repository owns the canonical Agent Skill.

**v0.5.3 migration.** This release retires pairmux APT / `.deb` distribution
and makes the website installer use PyPI. Existing tags, published PyPI versions,
and historical checksums are not rewritten. The seven-asset rule below applies
to new builds, not historical release manifests.

**v0.5.3 published on 2026-10-08** from commit `0d14566`.
[Release run 37760804396](https://github.com/treeleaves30760/pairmux/actions/runs/37760804396)
completed validation, GitHub publication, the four-wheel PyPI upload and Homebrew
update. Public downloads match the preserved validated bytes. Isolated public
PyPI `uvx`, persistent uv installation and the website installer passed version
and `doctor` checks; the unpinned installer resolved 0.5.3. The official Homebrew
tap fetch/checksum and macOS ARM64 binary also passed. Clean-machine Homebrew
installation, actual WSL installation and Linux RPM installation were not
performed locally; CI verified the Linux wheel runtime and RPM file listing.

**2026-10-08 deployment status:** the Cloudflare landing and both installers are
live and verified. The public APT repository/Pages and 16 historical `.deb`
assets have been removed; all 56 surviving assets and historical tags are
unchanged. Documentation DNS and deployment succeeded at that checkpoint,
but its GitHub Pages HTTPS certificate was then pending. The operator explicitly
approved proceeding with v0.5.3 without waiting for it. This historical status
is superseded by the 2026-10-09 HTTPS confirmation below; the
[APT migration guide source](./website/docs/migrating-from-apt.md) remains available.
*2026-10-15: `landing/` removed; the site moved to `treeleaves30760/pairmux-website`.
Dated check lists below that mention landing tests predate that removal.*

**v0.6.0 preparation.** Persistent `uv tool install pairmux` is the primary install
path. The new `pairmux update` command is limited to the verified running uv tool
installation and reinstalls the latest compatible stable wheel from public PyPI,
resetting old pins and source policy. Keep public guidance gated to v0.6.0+ until
publication; v0.5.3 and earlier need `uv tool install --upgrade pairmux` first.
Do not move v0.5.3, revisit APT deletion, or unblock this release by silently
marking deferred documentation HTTPS complete.

**Local preparation checks (2026-10-08):** Go vet/race and tmux integration,
25 packaging tests, offline installer mocks/ShellCheck, 24 landing tests and
browser checks, docs audit/typecheck/build, manpage lint, and GoReleaser config
validation passed. The fresh unpublished snapshot contains seven native assets,
four wheels, and zero Debian packages. Its version is 0.6.0 but metadata still
names the existing v0.5.3 tag and commit `6327d42`; it is build-test evidence,
**not publication input**. The local `actionlint@v1.7.7` execution was blocked by
permissions at that preparation stage. On 2026-10-09 the operator explicitly
authorized the fixed `github.com/rhysd/actionlint/cmd/actionlint@v1.7.7` source for
local and CI execution, along with public PyPI/GitHub/Homebrew publication and
official Canonical Ubuntu/Fedora platform acceptance. The local fixed-source
workflow lint passed after that authorization; this is not a permission bypass.
No v0.6.0 tag or publication had occurred at that stage.

**Updater completion checks (2026-10-09):** the real offline `uvintegration`
suite and shared fail-closed gate passed all six cases on macOS ARM64 with uv
0.11.7, Python 3.14.3 and Go 1.25.2: pinned upgrade, same-version native binary
replacement, regular-file and foreign-symlink refusals, hostile configuration
isolation, and rejection of a wheelhouse containing only a lower stable version
and a higher prerelease. The gate also failed as intended when the suite was
absent or required tools were unspecified. Ordinary/tagged Go vet and race tests,
tmux integration, 25 packaging tests, installer mocks/ShellCheck, 24 landing tests,
release configuration validation and docs typecheck/build passed; skill copies
remain byte-identical. The user's installed v0.5.2 binary and receipt hashes are
unchanged. [CI run 37827182087](https://github.com/treeleaves30760/pairmux/actions/runs/37827182087)
verified all six real cases with uv 0.11.16 on Ubuntu x86-64/Python 3.12.3 and
macOS ARM64/Python 3.14.7 at commit `18be0f9`; the full PR checks, including
fixed-version actionlint, were green. The earlier local completion checks made
no commit, push, tag or publication. Documentation
HTTPS remains deferred; the newer fixed-source actionlint authorization above
superseded its historical execution restriction for those checks. A later
permission check again blocked a local actionlint run, even after the original
source-specific consent was located. At that checkpoint the new block remained
unresolved; no agent or CI/publication was used to bypass it. Previously green
checks remain historical evidence, not validation of later workflow edits.

**Renewed authorization (2026-10-09):** the operator explicitly reauthorized
fixed-source `github.com/rhysd/actionlint/cmd/actionlint@v1.7.7` execution locally
and in CI, and instructed completion of the v0.6.0 release. The local exact-source
version and workflow lint checks passed after this new authorization. Final-head
CI and publication must still succeed before they are recorded as complete.
The operator also completed documentation HTTPS; a public read of the Getting
Started page succeeded. Documentation HTTPS is no longer a deferred prerequisite.
Companion skills PR #2 was merged after its final-head CI and independent reviews
passed, with explicit authorization to proceed without another human reviewer.

**v0.6.0 published and accepted (2026-10-09).** Core PR #8 merged at commit
`8717fa1e6399e188e16d8f51febcedb7bc550973` after final-head
[CI 37938342527](https://github.com/treeleaves30760/pairmux/actions/runs/37938342527)
and independent reviews; merged-main
[CI 37945556049](https://github.com/treeleaves30760/pairmux/actions/runs/37945556049)
also passed. The annotated tag remains fixed to that commit.
[Release run 37949714403](https://github.com/treeleaves30760/pairmux/actions/runs/37949714403)
built once and completed validation, GitHub publication, four-wheel PyPI upload
and Homebrew update. All seven public native assets, four wheels and the rendered
Cask match the original preserved validated bytes, including wheel RECORD,
metadata and native-binary identity. The nine historical releases/tags/PyPI
versions and 63 historical native assets remained unchanged. Public installers
match the reviewed source bytes; documentation HTTPS and main deployment passed.

[Published-release acceptance 37950571238](https://github.com/treeleaves30760/pairmux/actions/runs/37950571238)
passed all six jobs. Ubuntu 24.04 x86-64 and macOS 14 ARM64 installed from public
PyPI, bootstrapped 0.5.3 to 0.6.0, performed real same-version self-refresh with a
new executable inode and preserved held-old bytes, and ran the public Bash
installer. Fresh macOS Homebrew installed the public Cask and its previously
absent tmux dependency. Official Fedora 44 x86-64 userspace performed actual DNF
installation and dependency resolution. Windows 2025 imported checksum-verified
official Canonical Ubuntu 24.04 as actual WSL1, used a non-root default user and
executed the production PowerShell installer. Nine installed-binary `doctor` and
live `new` → `run` → `done` round trips passed; Homebrew/RPM refused non-uv update.
This is not WSL2, bare-metal Fedora or ARM64 RPM runtime coverage. The user's
installed v0.5.2 binary and receipt remain unchanged. No tag or artifact was
rebuilt or overwritten after PyPI publication.

**v1.0.0 published and accepted (2026-10-14).** The annotated tag is fixed to
merged-main commit `88106b4f3f80b3ed461b5a5fab01b4274999d9b9`, whose
[CI 38514466320](https://github.com/treeleaves30760/pairmux/actions/runs/38514466320)
passed all fifteen jobs. The previous main head (`33dbb88`) had failed the
Windows PowerShell scroll test; that was fixed in PR #11 (20 s PowerShell
readiness wait, Unicode-safe sentinel write) and its Windows integration job
passed four consecutive runs before merging.
[Release run 38514717450](https://github.com/treeleaves30760/pairmux/actions/runs/38514717450)
built once and passed validation, the new `windows-smoke` job, and publishing:
nine public native assets (including both Windows zips), six PyPI wheels
(including `win_amd64` and `win_arm64`) and the Homebrew Cask at 1.0.0.

[Published-release acceptance 38515151767](https://github.com/treeleaves30760/pairmux/actions/runs/38515151767)
passed all seven jobs on its second attempt. In the first attempt, which started
about a minute after the PyPI upload, `public-uv (ubuntu-24.04)` installed and
ran 1.0.0 but its v0.5.3 bootstrap-and-upgrade step still resolved 0.6.0 from
PyPI's cached index ("public stable changed during acceptance"); rerunning only
that job once the index listed 1.0.0 passed. The jobs cover public uv on Ubuntu
24.04 x86-64 and macOS 14 ARM64, fresh Homebrew, Fedora 44 RPM, Windows 2025
WSL1 through the opt-in WSL installer target, and the new native Windows job:
the public `win_amd64` wheel installed with uv, its `pairmux.exe` identical to
the checksummed zip, `doctor`, and a built-in-backend `new`/`run`/`kill` round
trip. A local smoke test of the public wheel on macOS ARM64 also confirmed tmux
selection with tmux on PATH and the built-in backend (doctor, `new`/`run`/`kill`)
without it. Windows ARM64 runtime, older Windows 10 builds, WSL2, bare-metal
Fedora and ARM64 RPM runtime remain unverified.

**v1.2.0 published and accepted (2026-11-17).** The annotated tag is fixed to
merged-main commit `721fd2ba1ee72df8ae8c999e4397b2ec913808b4` (PR #13), whose
[CI 44071051270](https://github.com/treeleaves30760/pairmux/actions/runs/44071051270)
and Docs deployment passed. Before merging, the Docs audit failed on six new npm
advisories; they were fixed by pinning patched `body-parser`, `fast-uri`,
`follow-redirects`, `joi` and `qs` overrides, and the stale `braces` exception was
removed, leaving no accepted advisories.
[Release run 44071511049](https://github.com/treeleaves30760/pairmux/actions/runs/44071511049)
passed on its second attempt: the first failed with a GitHub 502 while staging the
draft release, before anything reached PyPI, so only the failed job was rerun
against the same validated artifacts. It published nine native assets, six PyPI
wheels and the Homebrew Cask at 1.2.0.

[Published-release acceptance 44073428115](https://github.com/treeleaves30760/pairmux/actions/runs/44073428115)
passed all seven jobs from the fix branch later merged as PR #14. The earlier
run 44072464940 did not pass, for two reasons: GitHub had retired the `macos-14`
runner (acceptance now uses `macos-15`), and Homebrew 7 refuses casks from
untrusted third-party taps, so the old one-line `brew install --cask` no longer
works. Install instructions and the acceptance job now run
`brew trust --tap treeleaves30760/pairmux` after `brew tap`. A local isolated uv
install of the public 1.2.0 wheel also passed `version`, `new`, `run` and
`list --plain`. No tag or artifact was rebuilt or overwritten after PyPI
publication.

**v1.3.0 published and accepted (2026-11-17).** The annotated tag is fixed to
merged-main commit `95c110416e0915503fe0c29094473843b5691c1d` (PR #16), whose
[CI 44118179519](https://github.com/treeleaves30760/pairmux/actions/runs/44118179519)
and [Docs deployment 44118179589](https://github.com/treeleaves30760/pairmux/actions/runs/44118179589)
passed. The [tap credential check 44117682084](https://github.com/treeleaves30760/pairmux/actions/runs/44117682084)
passed before tagging. The companion skill was released first as
`pairmux-skills` v0.4.0 (PR #6), byte-identical to `skills/pairmux/`.
[Release run 44118738177](https://github.com/treeleaves30760/pairmux/actions/runs/44118738177)
passed `validate`, `windows-smoke` and `publish` on its first attempt: nine
native assets, six PyPI wheels and the Homebrew Cask at 1.3.0. Independently,
all eight downloaded assets match `checksums.txt`, the PyPI simple index lists
the six 1.3.0 wheels, and the tap's Cask has `version "1.3.0"` with four sha256
values equal to `checksums.txt`. A local isolated uv install of the public wheel
on macOS ARM64 ran `version` (1.3.0), `doctor` (tmux backend) and
`events --wait --timeout 1s`; its binary is identical to the `darwin_arm64`
archive's. The live docs serve `robots.txt`, a 13-URL sitemap (including
`/integrations` and `/guides/tui`), canonical, `og:image` and JSON-LD on the home
page, and `http://` redirects (301) to `https://`.

[Published-release acceptance 44119828820](https://github.com/treeleaves30760/pairmux/actions/runs/44119828820)
passed all seven jobs on its second attempt. In the first, which started about a
minute after the PyPI upload, `public-uv (ubuntu-24.04)` and `wsl` could not
resolve `pairmux==1.3.0` from PyPI's cached index although the same jobs'
inventory check already found the six 1.3.0 wheels (the WSL job's PyPI JSON
still named 1.2.0 as latest); rerunning only those two jobs passed. No tag
or artifact was rebuilt or overwritten after PyPI publication.

**v1.6.0 published and accepted (2026-11-27).** tmux-backend terminals start
with the creating command's environment instead of the tmux server's stale global
environment (hand-off through a `0600` `.pane-env` consumed by the hidden
`pairmux __pane-exec` helper), plus the opt-in sub-agent tree docs. The annotated
tag is fixed to merged-main commit `f5a2e84` (PR #25), whose
[CI 45872007409](https://github.com/treeleaves30760/pairmux/actions/runs/45872007409)
and [Docs deployment 45872007464](https://github.com/treeleaves30760/pairmux/actions/runs/45872007464)
passed. The [tap credential check 45871953692](https://github.com/treeleaves30760/pairmux/actions/runs/45871953692)
passed before tagging. The companion skill was released as `pairmux-skills`
v0.7.0 (PR #9), byte-identical to `skills/pairmux/`.
[Release run 45872018099](https://github.com/treeleaves30760/pairmux/actions/runs/45872018099)
passed `validate`, `windows-smoke` and `publish` on its first attempt: nine
GitHub assets, six PyPI wheels and the Homebrew cask (`version "1.6.0"`). A local
isolated uv install of the public wheel on macOS ARM64 ran `version` (1.6.0) and a
healthy `doctor` (tmux backend), and reproduced the original report: a tmux server
started with stale `ANTHROPIC_*` values no longer leaks them into new shell or
`--cmd` terminals, the secret is absent from `ps`, and no `.pane-env` remains.
[Published-release acceptance 45874457897](https://github.com/treeleaves30760/pairmux/actions/runs/45874457897)
passed all seven jobs on its first attempt (dispatched about 13 minutes after the
PyPI upload). No tag or artifact was rebuilt or overwritten after PyPI publication.

**v1.6.1 published and accepted (2026-11-27).** `pairmux skill install` gains
`antigravity` (aliases `agy`, `antigravity-cli`) and 27 more agent targets, and
`-t all` detects Codex and Antigravity by their own home directories. The
annotated tag is fixed to merged-main commit `7728dfe` (PR #27), whose
[CI 45946455341](https://github.com/treeleaves30760/pairmux/actions/runs/45946455341) and [Docs deployment 45946455417](https://github.com/treeleaves30760/pairmux/actions/runs/45946455417) passed. The
[tap credential check 45946482905](https://github.com/treeleaves30760/pairmux/actions/runs/45946482905) passed before tagging.
`pairmux-skills` only received docs (PR #10); its skill files are unchanged and
byte-identical to `skills/pairmux/`, so it was not tagged.
[Release run 45946511431](https://github.com/treeleaves30760/pairmux/actions/runs/45946511431) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask
(`version "1.6.1"`). A local isolated `uv tool install --refresh pairmux==1.6.1`
on macOS ARM64 reported 1.6.1 and `skill install -t all` installed into the
codex, gemini and antigravity destinations of a scratch HOME.
[Published-release acceptance 45947941395](https://github.com/treeleaves30760/pairmux/actions/runs/45947941395) passed all seven jobs
on its first attempt (dispatched about 10 minutes after the PyPI upload). No tag
or artifact was rebuilt or overwritten after PyPI publication.

**v1.7.0 published and accepted (2026-11-27).** `pairmux tui` resizes a
selected full-screen program's pane (Claude Code, Codex, vim…) to the preview
box and gives it back on leaving, on both backends; the list is the smaller
side, the state column is a short word, the running command leads the preview,
and a long name scrolls on the selected row. The annotated tag is fixed to
merged-main commit `4aebe5a` (PR #29), whose
[CI 46028113292](https://github.com/treeleaves30760/pairmux/actions/runs/46028113292) and [Docs deployment 46028113424](https://github.com/treeleaves30760/pairmux/actions/runs/46028113424) passed. The
tap credential check was not run before tagging this time; the cask update
below succeeded. `skills/pairmux/` is byte-identical to `pairmux-skills`, which
was not changed or tagged.
[Release run 46028571857](https://github.com/treeleaves30760/pairmux/actions/runs/46028571857) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask
(`version "1.7.0"`). A local isolated `uv tool install pairmux==1.7.0` from
public PyPI on macOS ARM64 reported 1.7.0 with a healthy `doctor`.
[Published-release acceptance 46029378962](https://github.com/treeleaves30760/pairmux/actions/runs/46029378962) passed all seven jobs
on its first attempt. No tag or artifact was rebuilt or overwritten after PyPI
publication. The tagged `ChangeLog.md` dates the release 2026-11-28; it was
published on 2026-11-27 and the date was corrected on `main` afterwards. The
homepage repository's copies of the TUI screenshots (`pairmux-website`
`public/img/tui-*.svg` and `cli-supervise.svg`) were replaced with the v1.7.0
ones on 2026-11-28 (`pairmux-website` PR #7); the deployed files match
`website/static/img/` here byte for byte.

**v1.8.0 published and accepted (2026-12-01).** `pairmux setup` connects the
coding agents on a machine in one step, an opt-in approval policy holds chosen
commands until a person approves or denies them, and `wait --notify` also reaches
off-desk targets (ntfy, Slack, Discord, Telegram, Bark, webhooks or a command).
For an agent driving another agent's terminal UI, `wait --stable` waits for the
screen to settle and `peek --diff` returns only the rows that changed;
`pairmux export` turns a journal into a redacted asciicast or HTML replay, a new
guide covers resuming a fleet after the coding agent stops mid-task, and the
release carries fixes, among them PR #55's (a held completion no longer loses to
a quiet verdict such as `wait --done --idle` on bash 3.2; hints keep the
caller's path). The annotated tag is fixed to merged-main commit `bea2e20`
(PR #56, changelog only), whose
[CI 46664026866](https://github.com/treeleaves30760/pairmux/actions/runs/46664026866) and [Docs deployment 46664026789](https://github.com/treeleaves30760/pairmux/actions/runs/46664026789) passed. The
[tap credential check 46664037479](https://github.com/treeleaves30760/pairmux/actions/runs/46664037479) passed before tagging (as had
[46589953560](https://github.com/treeleaves30760/pairmux/actions/runs/46589953560) earlier that day). Local preparation at the PR #56
head `1211549` on macOS ARM64 was reported to pass on the first run: `gofmt -l`,
`go vet`, `go test -race ./...`, `test-update-uv.sh` (local uv 0.9.8), tmux
(3.7b) and built-in-backend integration, 82 packaging tests, ShellCheck,
`test-install.sh`, GoReleaser check and snapshot (nine native assets, no `.deb`;
six wheels checked with `build_wheels.py --check`), the website
ci/audit/typecheck/build and mandoc lint. `skills/pairmux/` is byte-identical to
`pairmux-skills` v0.8.0 (PR #13; annotated tag on its merged main `46ec503`, no
GitHub Release, as for v0.6.0 and v0.7.0), tagged the same day after the PyPI
upload. Its golden scenario self-test passed against the published 1.8.0 wheel on
Windows in PR #13's [CI 46667689627](https://github.com/treeleaves30760/pairmux-skills/actions/runs/46667689627) and again on its merged main in
[CI 46668795288](https://github.com/treeleaves30760/pairmux-skills/actions/runs/46668795288). On that merged-main run one Windows model-free harness
test (`test_m05_golden_and_in_place_sigint`) failed on the first attempt and
passed on a rerun (attempt 2). The same test had failed once and passed on rerun
on `pairmux-skills` PR #12 earlier that day
([CI 46586595174](https://github.com/treeleaves30760/pairmux-skills/actions/runs/46586595174)). The v0.8.0 tag was created six seconds after the
merge (14:33:43Z), before that run's first attempt had finished (14:38:24Z), so
the tag was not gated on merged-main CI this time.
[Release run 46665167403](https://github.com/treeleaves30760/pairmux/actions/runs/46665167403) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask
(`version "1.8.0"`, tap commit `c38e8fe`); the GitHub release was published at
2026-12-01T14:23:18Z. Independently, all eight downloaded assets match
`checksums.txt`, and the cask's four sha256 values equal it. A local isolated
`uv tool install pairmux==1.8.0` from public PyPI on macOS ARM64 reported 1.8.0
with a healthy `doctor`, and a built-in-backend `new`/`run` round trip returned
`done`, exit 0.
[Published-release acceptance 46669327930](https://github.com/treeleaves30760/pairmux/actions/runs/46669327930) passed all seven jobs
(`published`, `public-uv` on ubuntu-24.04 and macos-15, `homebrew`, `rpm`, `wsl`,
`windows-native`) on its first attempt (dispatched about 13 minutes after the
PyPI upload). As before, its WSL job is WSL1, its RPM job is Fedora 44 x86-64
userspace in Docker, and the Windows ARM64 binary is not run on real hardware.
No tag or artifact was rebuilt or overwritten after PyPI publication. The tagged
`ChangeLog.md` dates the release 2026-12-01, the day it was published.

**v1.9.0 published and accepted (2026-12-02).** A release for programs that
embed pairmux. `new -- <program> [args...]` starts a program terminal with an
exact argv, and `--size`, `--env-stdin`, `--bare` and `--no-log` give it a size,
an environment and a logging choice of its own; `new`, `peek` and `ls` report its
`pid`, `cols` and `rows` while it runs and its `exit` once it has ended (PR #58).
`attach --ignore-size` watches a terminal without resizing it, `attach --quiet`
prints nothing when the attach ends and `send --hex` delivers exact bytes
(PR #60); `kill --all --server` also stops the endpoint's server (PR #62). Fixed:
a busy built-in server is no longer taken for an absent one (PR #61), and on tmux
a program terminal whose program exits at once is reported dead instead of
failing `new` (PR #58). PR #61 also writes the exit record before a terminal is
listed dead and accepts Windows' per-drive variables (`=C:=C:\...`) in
`--env-stdin`. PR #59 pins fixed versions for nine npm advisories in the docs
site's tooling; one pin, websocket-driver 0.8.3, is outside sockjs's declared
range (`^0.7.4`). PR #63 adds only the changelog and the docs' `v1.9.0+` marks.
The annotated tag is fixed to merged-main commit `d3fece4` (PR #63), whose
[CI 46848282307](https://github.com/treeleaves30760/pairmux/actions/runs/46848282307) and [Docs deployment 46848282451](https://github.com/treeleaves30760/pairmux/actions/runs/46848282451) passed before
tagging. The tap credential check was not run before tagging this time; the cask
update below succeeded.
Three things went wrong on the way. The first program to embed the unreleased
features found that a terminal could be listed dead before its exit record
existed; main's own CI hit the same race at `255898c` (PR #62's merge), where
`TestExitRecord/builtin` in the macOS built-in integration job saw no exit code
([CI 46843084008](https://github.com/treeleaves30760/pairmux/actions/runs/46843084008)), and passed at `c6bb88b` after PR #61
([CI 46843818898](https://github.com/treeleaves30760/pairmux/actions/runs/46843818898)). PR #61's first CI
([46841286341](https://github.com/treeleaves30760/pairmux/actions/runs/46841286341)) failed one new test, `TestRefusedWithoutLockIsAbsent`,
on ubuntu only: the test built a stale socket in a way that only looks stale on
macOS. The test was fixed (`f2b4240`), not the code. PR #63's first CI attempt
([46845075034](https://github.com/treeleaves30760/pairmux/actions/runs/46845075034)) failed Windows `TestPowerShellRunsAcrossScreenScroll` in
the built-in integration job once and passed on a rerun (attempt 2). Separately,
during development a manual test run without the isolation variables was
reported to have created two short-lived windows in the maintainer's live default
tmux session and two state directories; they were removed, and nothing else was
affected.
Local preparation at the PR #63 head `5947b98` on macOS ARM64 was reported to pass
on the first run: `gofmt -l`, `go vet` (darwin, linux and windows),
`go test -race ./...`, `test-update-uv.sh`, `go test -race -tags integration
./test/...` (including conformance), 82 packaging tests, ShellCheck,
`test-install.sh`, the commit-subject self-test, GoReleaser check and snapshot
(nine native assets, no `.deb`; six wheels checked with `build_wheels.py --check`
on the snapshot binaries), the website ci/audit/typecheck/build and mandoc lint.
`skills/pairmux/` is byte-identical to `pairmux-skills` main `b08d411`
(`v0.8.0-6-gb08d411`, same tree). No `pairmux-skills` release was cut for 1.9.0,
and the skill text does not yet mention the new options.
[Release run 46849522015](https://github.com/treeleaves30760/pairmux/actions/runs/46849522015) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask
(`version "1.9.0"`, tap commit `f713bdf`); the GitHub release was published at
2026-12-02T09:26:23Z. The cask's four sha256 values equal `checksums.txt`.
[Published-release acceptance 46851221010](https://github.com/treeleaves30760/pairmux/actions/runs/46851221010) passed all seven jobs
(`published`, `public-uv` on ubuntu-24.04 and macos-15, `homebrew`, `rpm`, `wsl`,
`windows-native`) on its second attempt. In the first, dispatched about a minute
and a half after the PyPI upload, `public-uv (ubuntu-24.04)` found the six 1.9.0
wheels in its inventory check but could not resolve `pairmux==1.9.0` ("there is
no version of pairmux==1.9.0"; the PyPI JSON it read still named 1.8.0 as
latest), while `public-uv (macos-15)` already saw 1.9.0; rerunning only that job
passed. As before, its WSL job is WSL1, its RPM job is Fedora 44 x86-64
userspace in Docker, and the Windows ARM64 binary is not run on real hardware.
The manual clean-machine smoke tests of checklist step 7 were not run beyond what
that workflow covers. The root installers are unchanged since v1.8.0 (`install.sh`
and `install.ps1`), so the website was not rebuilt. No tag or artifact was
rebuilt or overwritten after PyPI publication. The tagged `ChangeLog.md` dates
the release 2026-12-02, the day it was published.

**v1.20.0 published and accepted (2027-01-02).** `wait --done --cmd ID` takes
`--pattern`, `--stable` and `--after`, `mcp serve -- COMMAND` runs one command as
an MCP client would, and the KohakuTerrarium package is new (PR #118, merge
`23a0fb1`). It also corrects 1.19.0, where jobs in a layer that a person had
opened still ended with KohakuTerrarium. PR #118 had three review passes; the
fixes for the last three, minor, findings (`6bafea6`) were tested but not
reviewed again. The embedded skill is identical to pairmux-skills v0.16.0. The
annotated tag is on merged-main commit `02df36b` (PR #119), whose
[CI 53174722439](https://github.com/treeleaves30760/pairmux/actions/runs/53174722439) and
[Docs 53174722434](https://github.com/treeleaves30760/pairmux/actions/runs/53174722434)
runs passed before tagging, and so did
[Tap credential 53173278259](https://github.com/treeleaves30760/pairmux/actions/runs/53173278259), dispatched
beforehand. Locally, every step of the validation passed on the
release-preparation commit `036c43e` itself. [Release run 53175800420](https://github.com/treeleaves30760/pairmux/actions/runs/53175800420)
passed `validate`, `windows-smoke` and `publish`: nine GitHub assets, six PyPI
wheels and the Homebrew cask (tap commit `ce241de`), published at
2027-01-01T17:59:56Z. `gh attestation verify` with the workflow, tag and commit
named passed for each of the fifteen downloaded files, and the four cask hashes
match the verified archives. The served `install.sh` and `install.ps1` are
identical to `main`. [Published-release acceptance 53177143160](https://github.com/treeleaves30760/pairmux/actions/runs/53177143160)
passed all seven jobs on the first attempt. The package's twenty tests passed
with the published macOS binary on tmux. The manual clean-machine smoke tests of
checklist step 8 were not run beyond what these cover.

**v1.19.0 published and accepted (2027-01-01).** Logs of long jobs are read in
pieces (PR #113, merge `ed89cfd`), `mcp serve --layer` gives an MCP client
terminals of its own, with a guide for KohakuTerrarium (PR #115, merge
`15d5c86`), and the website's `ws` and `js-yaml` were updated (PR #114, merge
`d02c550`). PR #115 had four review rounds; its last commit, `c1c1df5`, was
tested but not reviewed again. The embedded skill did not change and is
identical to pairmux-skills v0.15.0. The annotated tag is on merged-main commit
`ae36db7` (PR #116), whose [CI 53153449663](https://github.com/treeleaves30760/pairmux/actions/runs/53153449663) and
[Docs 53153449570](https://github.com/treeleaves30760/pairmux/actions/runs/53153449570)
runs passed before tagging, and so did
[Tap credential 53153452050](https://github.com/treeleaves30760/pairmux/actions/runs/53153452050), dispatched
beforehand. Locally, every step of the validation passed on the
release-preparation commit `b7cdc5d` itself. [Release run 53154423216](https://github.com/treeleaves30760/pairmux/actions/runs/53154423216)
passed `validate`, `windows-smoke` and `publish`: nine GitHub assets, six PyPI
wheels and the Homebrew cask (tap commit `e733223`), published at
2027-01-01T15:02:53Z. `gh attestation verify` with the workflow, tag and commit
named passed for each of the fifteen downloaded files, and the four cask hashes
match the verified archives. The served `install.sh` and `install.ps1` are
identical to `main`. [Published-release acceptance 53156178840](https://github.com/treeleaves30760/pairmux/actions/runs/53156178840)
passed all seven jobs on the first attempt. The manual clean-machine smoke tests
of checklist step 8 were not run beyond what that workflow covers.

**v1.18.0 published and accepted (2027-01-01).** Every command has an id a
caller can see and ask by: `cmd_id` in replies, `E_BUSY` names the command that
holds the terminal, `wait --done --cmd ID` and `exit_code` in `log --cmd`
(PR #108, merge `d28543c`). PR #110 (merge `1d1ac69`) brought the embedded
`SKILL.md` back to its 220-line limit; the two copies of `skills/pairmux/` are
identical, and pairmux-skills v0.15.0 was released first. The changelog section
is dated 2026-12-31, the day it was planned for; the tag was pushed on
2027-01-01. The annotated tag is on merged-main commit `f54d81c` (PR #111),
whose [CI 52781973575](https://github.com/treeleaves30760/pairmux/actions/runs/52781973575) and [Docs 52781973637](https://github.com/treeleaves30760/pairmux/actions/runs/52781973637)
runs passed before tagging, the six `govulncheck` jobs among them, and so did
[Tap credential 52781994784](https://github.com/treeleaves30760/pairmux/actions/runs/52781994784), dispatched beforehand. Locally, with Go
1.26.12, every step of the validation passed on the release-preparation commit
`d013038` itself. [Release run 53085798198](https://github.com/treeleaves30760/pairmux/actions/runs/53085798198) passed `validate`,
`windows-smoke` and `publish` on its first attempt: nine GitHub assets, six
PyPI wheels and the Homebrew cask (tap commit `6e0e6b4`). The release was
published at 2027-01-01T04:12:20Z. `gh attestation verify` with the workflow,
tag and commit named, as for v1.15.1 below, passed for each of the nine
downloaded release assets and each of the six wheels downloaded from PyPI, and
the four cask hashes match the verified archives. The installers did not
change; the served `install.sh` and `install.ps1` were compared with `main` and
found identical. [Published-release acceptance 53086879617](https://github.com/treeleaves30760/pairmux/actions/runs/53086879617),
dispatched once PyPI named 1.18.0, passed all seven jobs on the first attempt.
The manual clean-machine smoke tests of checklist step 8 were not run beyond
what that workflow covers. No tag or artifact was rebuilt or overwritten after
PyPI publication.

**v1.17.0 published and accepted (2026-12-27).** One addition, for the time
right after an update: `pairmux doctor` says when the built-in multiplexer that
is running is another version than the `pairmux` that asks (PR #104, merge
`35974d8`). The skill did not change; the two copies of `skills/pairmux/` are
identical. The annotated tag is on merged-main commit `6f5493f` (PR #106),
whose [CI 52051468966](https://github.com/treeleaves30760/pairmux/actions/runs/52051468966) and [Docs 52051468928](https://github.com/treeleaves30760/pairmux/actions/runs/52051468928)
runs passed before tagging, the six `govulncheck` jobs among them, and so did
[Tap credential 52051497505](https://github.com/treeleaves30760/pairmux/actions/runs/52051497505), dispatched beforehand. Locally, with Go
1.26.12, every step of the validation passed on the release-preparation commit
`aaba12e` itself. [Release run 52052339224](https://github.com/treeleaves30760/pairmux/actions/runs/52052339224) passed `validate`,
`windows-smoke` and `publish` on its first attempt: nine GitHub assets, six
PyPI wheels and the Homebrew cask (tap commit `7d3fd17`). The release was
published at 2026-12-27T03:55:29Z. `gh attestation verify` with the workflow,
tag and commit named, as for v1.15.1 below, passed for each of the nine
downloaded release assets and each of the six wheels downloaded from PyPI, and
the four cask hashes match the verified archives. The installers did not
change; the served `install.sh` and `install.ps1` were compared with `main` and
found identical. A first acceptance run (52053716956) was dispatched while
PyPI's JSON still named 1.16.0 as the latest version, and was cancelled before
it finished; [Published-release acceptance 52053770433](https://github.com/treeleaves30760/pairmux/actions/runs/52053770433), dispatched once
PyPI named 1.17.0, passed all seven jobs on the first attempt. The manual
clean-machine smoke tests of checklist step 7 were not run beyond what that
workflow covers. No tag or artifact was rebuilt or overwritten after PyPI
publication.

**v1.16.0 published and accepted (2026-12-25).** For whoever sits at the
keyboard of a coding agent's terminal: `Ctrl-b` keeps working when a program
switches the keyboard to modifyOtherKeys while someone is attached, and `send
--key` takes `BTab` and five control keys, also on a built-in multiplexer
started by an older version (PR #101, merge `00f8550`). The companion skill was
released first as `pairmux-skills` v0.14.0; the two copies of `skills/pairmux/`
are identical. The annotated tag is on merged-main commit `8c42186` (PR #103),
whose [CI 51689609094](https://github.com/treeleaves30760/pairmux/actions/runs/51689609094) and [Docs 51689609021](https://github.com/treeleaves30760/pairmux/actions/runs/51689609021)
runs passed before tagging, the six `govulncheck` jobs among them. The `Tap
credential` workflow was not dispatched beforehand this time; the cask was
published without trouble. Locally, with Go 1.26.12, every step of the
validation passed on `168b752`; the release-preparation commit `e7d9fc4`
differs from it only in the wording of the changelog's introduction.
[Release run 51691450852](https://github.com/treeleaves30760/pairmux/actions/runs/51691450852) passed `validate`, `windows-smoke`
and `publish` on its first attempt: nine GitHub assets, six PyPI wheels and the
Homebrew cask (tap commit `a55ae59`). The release was published at
2026-12-25T00:17:44Z. `gh attestation verify` with the workflow, tag and
commit named, as for v1.15.1 below, passed for each of the nine downloaded
release assets and each of the six wheels downloaded from PyPI, and the four
cask hashes match the verified archives. The installers did not change; the
served `install.sh` and `install.ps1` were compared with `main` and found
identical. [Published-release acceptance 51693005360](https://github.com/treeleaves30760/pairmux/actions/runs/51693005360) passed
all seven jobs on the first attempt. The manual clean-machine smoke tests of
checklist step 7 were not run beyond what that workflow covers. No tag or
artifact was rebuilt or overwritten after PyPI publication.

**v1.15.1 published and accepted (2026-12-19).** One fix, for WSL1, found by
the acceptance run for v1.15.0 below. uv 0.14.0, released two days earlier,
cannot install a wheel into an empty cache on WSL1: it hard-links a file out of
the directory it has just unpacked and then renames that directory, and WSL1
refuses the first rename of a directory with a file linked out of it.
`install.sh` and `pairmux update` pass `--no-cache`, so every attempt started
empty and failed. On WSL1 they now use an empty cache of their own, removed
afterwards, and try once more (PR #98, merge `594470a`). On a `windows-2025`
runner with Ubuntu 24.04 imported as WSL1 (kernel `4.4.0-26100-Microsoft`), uv
0.14.0 on an empty cache failed 13 times out of 13, whatever the link mode,
cache location or concurrency, and a second attempt on the same cache succeeded
5 times out of 5; with the fix, a fresh install, an install over it and
`pairmux update` from 1.14.0 each succeeded and left no temporary directory
([third diagnostic run 50498908992](https://github.com/treeleaves30760/pairmux/actions/runs/50498908992); the branch that ran it is deleted). uv was not told: no issue
was opened upstream. The annotated tag is on merged-main commit `c6f3ebb`
(PR #99), whose [CI 50502418464](https://github.com/treeleaves30760/pairmux/actions/runs/50502418464), [Docs 50502418397](https://github.com/treeleaves30760/pairmux/actions/runs/50502418397) and
[Tap credential 50503415990](https://github.com/treeleaves30760/pairmux/actions/runs/50503415990) runs passed before tagging. Locally, with
Go 1.26.12, all twenty steps of the validation passed on the
release-preparation commit `243c60b`. `skills/pairmux/` is unchanged and still
byte-identical to `pairmux-skills` v0.13.0, so no skills release went with it.
[Release run 50503451989](https://github.com/treeleaves30760/pairmux/actions/runs/50503451989) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask (tap
commit `8526495`). The release was published at 2026-12-19T15:23:16Z. `gh
attestation verify FILE --repo treeleaves30760/pairmux --signer-workflow
treeleaves30760/pairmux/.github/workflows/release.yml --source-ref
refs/tags/v1.15.1 --source-digest c6f3ebbfc0cef406e717b163d23e0125238a9c29`
passed for each of the nine downloaded release assets and each of the six
wheels downloaded from PyPI, and the four cask hashes match the verified
archives. `install.sh` changed, so the website was rebuilt after PR #98 by
re-running `pairmux-website`'s latest `ci` run, and the served `install.sh`
and `install.ps1` were compared with `main` and found identical.
[Published-release acceptance 50504759882](https://github.com/treeleaves30760/pairmux/actions/runs/50504759882) was dispatched three minutes after
publication and all seven jobs passed on the first attempt, `wsl` among them.
That job installs from the website and does not run `pairmux update`; the
updater's fix was exercised on WSL1 only in the diagnostic run above, on a
build of the fix branch. The manual clean-machine smoke tests of checklist
step 7 were not run beyond what that workflow covers. No tag or artifact was
rebuilt or overwritten after PyPI publication.

**v1.15.0 published (2026-12-19); accepted once the installer was fixed.**
`pairmux doctor` says what each installed agent CLI will report and whether
the approval policy is in force (PR #91, merge `8d968e7`), and `pairmux --json
doctor` lists its checks one by one (PR #95, merge `d97c308`). Three checks
that failed for reasons of their own were repaired on the way: the acceptance
workflow's wait for PyPI (PR #92), a sizing test that did not allow a repeated
carriage return (PR #94) and a `vi` test that assumed the editor's mode
(PR #96). The annotated tag is on merged-main commit `d672f15` (PR #97), whose
[CI 50493071534](https://github.com/treeleaves30760/pairmux/actions/runs/50493071534), [Docs 50493071648](https://github.com/treeleaves30760/pairmux/actions/runs/50493071648) and
[Tap credential 50493111656](https://github.com/treeleaves30760/pairmux/actions/runs/50493111656) runs passed before tagging. Locally, with
Go 1.26.12, all twenty steps of the validation passed on the
release-preparation commit `2683dfa`, one of them on a second run: the script
was first started under `nohup`, which makes every child ignore SIGHUP, and
three unit tests that send a real hang-up to a child failed
(`TestKilledWaitsForTheGroupsSIGKILL`, `TestStatusTellsSignalFromCode`,
`TestHangUpGroupsReal`); `go test -race ./...` run again without `nohup`
passed. Only the tests are sensitive to it: a built-in server started under
`nohup` still gives its terminals the default SIGHUP. Do not run the
validation under `nohup`. `skills/pairmux/` is byte-identical to
`pairmux-skills` main at `e6507e3`, published as v0.13.0.
[Release run 50493895934](https://github.com/treeleaves30760/pairmux/actions/runs/50493895934) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask (tap
commit `567cfe5`). The release was published at 2026-12-19T13:47:11Z. `gh
attestation verify FILE --repo treeleaves30760/pairmux --signer-workflow
treeleaves30760/pairmux/.github/workflows/release.yml --source-ref
refs/tags/v1.15.0 --source-digest d672f15d97812d8f65cfef47dec3a7e8d519a974`
passed for each of the nine downloaded release assets and each of the six
wheels downloaded from PyPI, and the four cask hashes match the verified
archives.
[Published-release acceptance 50495175125](https://github.com/treeleaves30760/pairmux/actions/runs/50495175125) was dispatched three minutes after
publication. Six of its seven jobs passed on the first attempt, both
`public-uv` jobs among them: the first release since PR #92, whose wait held.
`wsl` failed, and failed again when rerun, with uv's `failed to rename file
... Permission denied`. The cause was not in v1.15.0: the installer bootstraps
the current uv, which had become 0.14.0, and the same wheel installed at once
with uv 0.13.17. After PR #98 was merged and the website rebuilt,
[a second acceptance run for v1.15.0 50500967741](https://github.com/treeleaves30760/pairmux/actions/runs/50500967741) passed all seven jobs. The 1.15.0
binary itself still cannot update on WSL1 with uv 0.14 (`pairmux update`
answers `E_UPDATE` and leaves the installation as it was); v1.15.1 above
carries that half of the fix. The manual clean-machine smoke tests of
checklist step 7 were not run beyond what that workflow covers. No tag or
artifact was rebuilt or overwritten after PyPI publication.

**v1.14.0 published and accepted (2026-12-18).** One call returns an agent's
real final message: `--until RE` on `ask` and `wait --turn` passes over a turn
that ends while a command the agent started is still running (PR #89, merge
`5001bd7`). It was written by one model and reviewed line by line by another
over three rounds. The second round's build passed every unit and integration
test and was still wrong for the CLI it was written for: tried against a real
agy, it reported `unmatched` 32 seconds into a 65-second wait, because agy's
screen does not move while its command runs. The third round added the check
for a live process started by the agent since the message, and the same trial
then returned the final message in one call, as did one with Claude Code and a
background command. Codex, and real agents on Linux and Windows, were not
tried. The annotated tag is on merged-main commit `39b30c2` (PR #90), whose
[CI 50156732181](https://github.com/treeleaves30760/pairmux/actions/runs/50156732181), [Docs 50156732399](https://github.com/treeleaves30760/pairmux/actions/runs/50156732399) and
[Tap credential 50158277021](https://github.com/treeleaves30760/pairmux/actions/runs/50158277021) runs passed before tagging. Locally, with
Go 1.26.12, all twenty steps of the validation passed on the
release-preparation tree: formatting, `go vet` for three systems, `go test
-race ./...`, the integration suite on both backends, the packaging tests,
`shellcheck`, the install and `uv` update tests, `goreleaser check`, a snapshot
build of all nine assets and the website build. The run started on `5050c9c`;
`c817737`, three lines in the skill's troubleshooting page, was added while it
ran, and the skill tests were run again on it. `skills/pairmux/` is
byte-identical to `pairmux-skills` main at `667da57`, published as v0.12.0.
[Release run 50158385393](https://github.com/treeleaves30760/pairmux/actions/runs/50158385393) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask (tap
commit `5870736`). The release was published at 2026-12-17T21:21:13Z, which is
2026-12-18 in the timezone the tagged `ChangeLog.md` dates it in. `gh
attestation verify FILE --repo treeleaves30760/pairmux --signer-workflow
treeleaves30760/pairmux/.github/workflows/release.yml --source-ref
refs/tags/v1.14.0 --source-digest 39b30c2a789ded57cbcc5b266cdcc3de2150253b`
passed for each of the nine downloaded release assets and each of the six
wheels downloaded from PyPI, and the four cask hashes match the verified
archives.
[Published-release acceptance 50161207861](https://github.com/treeleaves30760/pairmux/actions/runs/50161207861) was dispatched once PyPI's simple
index listed all six wheels from the dispatching machine, four minutes after
the upload. Five of its seven jobs passed on the first attempt. Both
`public-uv` jobs failed on a copy of the index from before the upload: on
macOS `uv tool install pairmux==1.14.0` found "no version" one second after
the job's own inventory step had counted six wheels, and on Ubuntu the pinned
install found 1.14.0 and the upgrade after it resolved 1.13.1. Rerunning only
those two jobs passed. The wait PR #87 added reads the index with one `Accept`
header and uv asks with another; PyPI's CDN keeps a copy per header for up to
ten minutes. PR #92 makes the first job wait until the newest wheel is older
than such a copy can be. The manual clean-machine smoke tests of checklist
step 7 were not run beyond what that workflow covers. No tag or artifact was
rebuilt or overwritten after PyPI publication.

**v1.13.1 published and accepted (2026-12-18).** Fixes only. A turn whose end
the agent's CLI never reports no longer holds `wait --turn`, `ask` or a gather
until the timeout: after 30 seconds of an unchanged screen the wait records
`turn_quiet` and returns `stable` (PR #85, merge `aaa48ec`). It was found in
use, when two Codex terminals reached their usage limit mid-turn and never
reported an end, and was confirmed on those same two terminals with the fixed
build. PR #84 (merge `7b2cbdf`) fixes eight defects found while the security
pages were written. Both changes were written by one model and reviewed line by
line by another before merging. The annotated tag is on merged-main commit
`0a2b44d` (PR #86), whose
[CI 50129874741](https://github.com/treeleaves30760/pairmux/actions/runs/50129874741), [Docs 50129874600](https://github.com/treeleaves30760/pairmux/actions/runs/50129874600) and
[Tap credential 50129892346](https://github.com/treeleaves30760/pairmux/actions/runs/50129892346) runs passed before tagging. Locally, with
Go 1.26.12, the packaging tests, `shellcheck`, the install and `uv` update
tests, `goreleaser check` and a snapshot build of all nine assets passed on the
release-preparation tree; `go test -race ./...` and the integration suite on
both backends passed on `d72a41b`, whose tree is the one `main` had before the
changelog-only preparation commit. `skills/pairmux/` is byte-identical to
`pairmux-skills` main at `5c1620e`, published as v0.11.1.
[Release run 50131488319](https://github.com/treeleaves30760/pairmux/actions/runs/50131488319) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask (tap
commit `4fb8bf8`). The release was published at 2026-12-17T19:04:31Z, which is
2026-12-18 in the timezone the tagged `ChangeLog.md` dates it in. `gh
attestation verify FILE --repo treeleaves30760/pairmux --signer-workflow
treeleaves30760/pairmux/.github/workflows/release.yml --source-ref
refs/tags/v1.13.1` passed for each of the nine downloaded release assets and
each of the six wheels downloaded from PyPI.
[Published-release acceptance 50134310722](https://github.com/treeleaves30760/pairmux/actions/runs/50134310722) was dispatched once PyPI's simple
index listed all six wheels from the dispatching machine. Six of its seven jobs
passed on the first attempt; `windows-native` failed one second into `uv tool
install` with "there is no version of pairmux==1.13.1", because that runner was
still served an older copy of the index. Rerunning only that job passed.
Watching the index from one machine is therefore not enough either; PR #87
makes `scripts/release-acceptance.py`, which every job runs before it installs,
wait until its own runner sees every wheel. The manual clean-machine smoke
tests of checklist step 7 were not run beyond what that workflow covers. No tag
or artifact was rebuilt or overwritten after PyPI publication.

**v1.13.0 published and accepted (2026-12-18).** One call briefs several agents
and gathers every answer: `tell a,b`, `ask a,b` and `wait a,b --turn --all`
(PR #80, merge `33732f9`). The approval policy covers `send --hex` and keys that
submit, a decision is recorded before anything is typed, journal failures reach
the caller, and the built-in server's log is kept and bounded (PR #81, merge
`654ce63`). PR #79 (merge `ae42253`) adds `govulncheck` to CI and a weekly scan,
attests every release file, and moves the build from Go 1.25, which had left
security support, to Go 1.26.12; `go.mod` names the patch release because a
runner resolved `go 1.26` to a cached 1.26.11 that still carried the
advisories. PRs #77 and #78 (merges `f7d5338`, `2ba9903`) add the security,
administration and compatibility guides and the Traditional Chinese site.
Before #81 merged, the Windows unit jobs found that a note written in the same
clock tick as the action before it was treated as already seen, so
`wait --human` could miss an approval's outcome; notes are now ordered by
journal position (`671fe7a`). A second model reviewed #80 and #81 before each
merge. The annotated tag is on merged-main commit `dbf2e8f`, whose
[CI 50108419572](https://github.com/treeleaves30760/pairmux/actions/runs/50108419572) and [Docs 50108419317](https://github.com/treeleaves30760/pairmux/actions/runs/50108419317) passed before tagging,
including the six vulnerability scans. The standalone tap credential workflow
was not dispatched this time; the release preflight's own check of the tap
passed and the cask was pushed. The local validation suite passed in full with
Go 1.26.12; `TestStreamBackpressureDisconnect` (muxd) failed once while other
suites were running on the same machine and passed in eight reruns.
`skills/pairmux/` is byte-identical to `pairmux-skills` main at `c6eb01f`,
prepared as v0.11.0.
[Release run 50110045062](https://github.com/treeleaves30760/pairmux/actions/runs/50110045062) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask (tap
commit `395cdeb`). The release was published at 2026-12-17T17:18:42Z, which is
2026-12-18 in the timezone the tagged `ChangeLog.md` dates it in. This is the
first release whose files carry build provenance: the attestation step ran
before anything was public, and afterwards `gh attestation verify FILE --repo
treeleaves30760/pairmux` passed for each of the nine downloaded release assets
and each of the six wheels downloaded from PyPI; the certificate names
`release.yml@refs/tags/v1.13.0` and commit `dbf2e8f`.
[Published-release acceptance 50113111243](https://github.com/treeleaves30760/pairmux/actions/runs/50113111243) was dispatched about five minutes
after publication and all seven jobs passed on the first attempt. The manual
clean-machine smoke tests of checklist step 7 were not run beyond what that
workflow covers. No tag or artifact was rebuilt or overwritten after PyPI
publication.

**v1.12.0 published and accepted (2026-12-17).** A release for agents that run
other coding agents. `new` installs per-run hooks in Claude Code, Codex and agy,
so a turn's start, end, failure and permission prompt are recorded in the
terminal's journal. `ask` and `tell` deliver a prompt and say how it was taken,
`wait --turn` waits for the turn to end or stop at a prompt, and `new`, `ls` and
`peek` carry an additive `agent` object (PR #73, merge `8ac6da9`). `attach` shows
its keys with `Ctrl-b ?` (PR #72, merge `9f966ef`). PR #74 (merge `49ff989`)
pins website dependencies whose new advisories failed the Docs audit. Before the
change was merged the hooks were checked by hand on both backends with Claude
Code 2.1.351 (plugin directory, floor 2.1.76) and Codex 0.177.3 (native hooks,
`notify` as the fallback), and an independent review found three defects in the
hook command (no lock, a stale blocked marker, a late Codex notification), fixed
with tests in `d3e7fbd`. Codex 0.178.0 was compared at source level only: the
files that compute the trusted-hook hashes are unchanged from 0.177.3. The
annotated tag is on merged-main commit `beae821`, whose
[CI 50059551360](https://github.com/treeleaves30760/pairmux/actions/runs/50059551360) and [Docs 50059551067](https://github.com/treeleaves30760/pairmux/actions/runs/50059551067) passed before tagging,
as did the [tap credential check 50059609803](https://github.com/treeleaves30760/pairmux/actions/runs/50059609803). The local validation suite
passed in full, including `TestStreamBackpressure*` (muxd), which had failed on
this macOS machine for v1.11.0. `skills/pairmux/` is byte-identical to
`pairmux-skills` v0.10.0 (merge `84fa767`), released the same day.
[Release run 50060864338](https://github.com/treeleaves30760/pairmux/actions/runs/50060864338) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask (tap
commit `729e06d`). The release was published at 2026-12-17T13:21:41Z.
[Published-release acceptance 50063153462](https://github.com/treeleaves30760/pairmux/actions/runs/50063153462) was dispatched about three minutes
after publication, as soon as PyPI's JSON API reported 1.12.0. Six of its seven
jobs passed on the first attempt. `windows-native` failed in `uv tool install`
with "there is no version of pairmux==1.12.0": PyPI's simple index, which uv
reads, was still serving the cached page. Rerunning only that job passed, as in
v1.0.0 and v1.9.0. The JSON API is therefore not a sufficient signal; wait for the simple
index (`https://pypi.org/simple/pairmux/`) to list the new wheels before
dispatching. The manual clean-machine smoke tests of checklist step 7 were not
run beyond what that workflow covers. No tag or artifact was rebuilt or
overwritten after PyPI publication.

**v1.11.0 published and accepted (2026-12-09).** A release for agents that drive
another coding agent's terminal UI. `new --size` now works on tmux: the window is
resized before the start gate is released, the size is recorded in
`@pairmux_size`, and a per-window `client-detached[1000+N]` session hook restores
it once no client is left. `peek --screen` folds runs of six or more blank rows
into `… N blank rows …`, `send --key WheelUp`/`WheelDown` send wheel events in
the program's mouse encoding, and `peek --screen` on an alternate screen adds a
scroll hint (PR #69, merge `215ba14`). Before the change, Claude Code v2.1 was
checked by hand on both backends: at 140x200 `peek --screen` showed a whole
exchange, and WheelUp/WheelDown scrolled its alternate-screen transcript.
PR #69 also pins `dompurify` 3.5.1 in the website overrides
(GHSA-qm7q-q8h9-jg8q, GHSA-hrxw-jjj6-2g2j), whose new advisories failed the
Docs audit. Its first CI also failed `TestProgramSize` on tmux. That test now
also runs on tmux, and CI sets no `TERM`, so `tmux attach` in its pty refused to
start; the test now passes `TERM=xterm-256color`. tmux 3.6, the CI version, was
built locally to rule out a tmux difference. The annotated tag is on
merged-main commit `215ba14`, whose
[CI 48342862149](https://github.com/treeleaves30760/pairmux/actions/runs/48342862149) and [Docs 48342861893](https://github.com/treeleaves30760/pairmux/actions/runs/48342861893) passed before tagging,
as did the [tap credential check 48344399612](https://github.com/treeleaves30760/pairmux/actions/runs/48344399612). `skills/pairmux/` is
byte-identical to `pairmux-skills` v0.9.0 (merge `346f212`), released the same
day. Locally, `TestStreamBackpressure*` (muxd) fails on this macOS machine at
`main` before the change as well; CI passes it.
[Release run 48344490274](https://github.com/treeleaves30760/pairmux/actions/runs/48344490274) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask (tap
commit `4a65ea0`, `brew fetch` verified). The release was published at
2026-12-09T16:14:13Z.
[Published-release acceptance 48348576495](https://github.com/treeleaves30760/pairmux/actions/runs/48348576495), dispatched about ten minutes after
publication, passed all seven jobs on its first attempt. `brew info` warns that
the cask's `url` uses the deprecated `verified` parameter, which the cask
template should drop. The manual clean-machine smoke tests of checklist step 7
were not run beyond what that workflow covers. No tag or artifact was rebuilt or
overwritten after PyPI publication.

**v1.10.0 published and accepted (2026-12-02).** A release for programs that
embed pairmux and process what a terminal prints. `attach --stream` receives a
program's output as a stream and is never sent a redraw of the screen in its
place, `new --hold-output` keeps a program's output back until the first client
that sizes the terminal attaches, and `new`, `peek` and `ls` report `held` until
then (PR #66, merge `1f046f6`). PR #66 also fixed the exit path: a terminal's
`raw.log` and `raw.timing` are now closed before the terminal is reported gone.
PR #65 (merge `a298649`, after 1.9.0) retries a failed delete of the endpoint's
files in `kill --all --server` on Windows. PR #67 adds only the changelog and one
CLI-reference wording fix. The annotated tag is fixed to merged-main commit
`cfcf4a1` (PR #67), whose
[CI 46898415380](https://github.com/treeleaves30760/pairmux/actions/runs/46898415380) and [Docs deployment 46898415395](https://github.com/treeleaves30760/pairmux/actions/runs/46898415395) passed before
tagging. The tap credential check was not run before tagging (its last run was
on 2026-12-01); the cask update below succeeded.
Two things went wrong on the way, both in PR #66's CI and both in tests the PR
added. Its first CI ([46886676526](https://github.com/treeleaves30760/pairmux/actions/runs/46886676526), at `67b492b`) failed
`TestHoldOutputReleasedByPlainAttach` on `windows-unit` and `windows-arm64-unit`:
the test's `t.TempDir` cleanup could not remove `raw.log`, which the server still
had open because the test's terminal was still running when the cleanup ran.
Looking into it showed a real ordering problem as well: a terminal whose program
ended on its own left the list, and its clients were told it had exited, before
its files were closed — a narrow window, present since 1.0.0, in which a caller
that deleted the terminal's directory at once could fail on Windows. `f98b9f8`
kills such test terminals before their directories are removed and closes the
files first. The second CI ([46888267083](https://github.com/treeleaves30760/pairmux/actions/runs/46888267083), at `f98b9f8`) failed
`TestHoldOutputReleasedByExit` once on `unit (macos-latest)` ("exit record
false"). Three new tests asserted that a terminal was gone through the managed
list, which never listed their terminals because they had no name, so the checks
held from the start and the exit-record read raced the server writing it.
Making them falsifiable (`fae3e66`) exposed a defect and another flaky test: a
held program blocked on a full terminal could not be killed within the kill's
5-second bound on macOS, where a process cannot finish exiting while output it
wrote is unread (a kill and the server's shutdown now release the hold); and a
test helper could send input before the program had turned echo off, which put
the echo in the stream under load. CI then passed at `fae3e66` and at the PR head
`997aa4d`. The first program to use the release, all-code (its PR #80), met on
Windows the window that `held` documents: when a held program exits at once, the
hold is released by the exit before its exit record is written, so for a moment
the terminal is listed alive and no longer held before it is listed dead; an
embedder has to read `status` (or wait for the terminal to be dead) rather than
take the end of `held` alone as a successful attach. This is handled in all-code;
the two could be made one atomic step in a later release.
Local preparation at the PR #67 head `2d7f4e6` on macOS ARM64 passed on the first
run: `gofmt -l`, `go vet` (darwin, linux and windows), `go test -race ./...`
(24 packages), `test-update-uv.sh`, `go test -race -tags integration ./test/...`
(including conformance), 82 packaging tests (one skipped), ShellCheck,
`test-install.sh`, the commit-subject self-test, GoReleaser check and snapshot
(nine native assets, no `.deb`; six wheels checked with `build_wheels.py --check`
on the snapshot binaries), the website ci/audit/typecheck/build and mandoc lint.
The local uv was 0.9.8, not the 0.11.16 that CI pins; actionlint was not run; the
snapshot was named `1.9.1-snapshot-2d7f4e6` because no 1.10.0 tag existed yet.
`skills/pairmux/` is byte-identical to `pairmux-skills` main `b08d411`
(`v0.8.0-6-gb08d411`, unchanged since 1.9.0). No `pairmux-skills` release was cut
for 1.10.0, and the skill text does not mention the new options, which are for
programs that embed pairmux rather than for agents driving terminals.
[Release run 46899772828](https://github.com/treeleaves30760/pairmux/actions/runs/46899772828) passed `validate`, `windows-smoke` and `publish` on its
first attempt: nine GitHub assets, six PyPI wheels and the Homebrew cask
(`version "1.10.0"`, tap commit `6f42bd8`); the GitHub release was published at
2026-12-02T14:20:50Z. The cask's four sha256 values equal `checksums.txt`.
[Published-release acceptance 46901859675](https://github.com/treeleaves30760/pairmux/actions/runs/46901859675) passed all seven jobs
(`published`, `public-uv` on ubuntu-24.04 and macos-15, `homebrew`, `rpm`, `wsl`,
`windows-native`) on its second attempt. In the first, dispatched about two
minutes after the PyPI upload, `public-uv (macos-15)` found the six 1.10.0 wheels
in its inventory check but failed because the PyPI JSON it read still named 1.9.0
as the latest stable version, while `public-uv (ubuntu-24.04)` already saw 1.10.0
— the same failure as 1.9.0's first attempt, on the other OS; rerunning only that
job passed. As before, its WSL job is WSL1, its RPM job is Fedora 44 x86-64
userspace in Docker, and the Windows ARM64 binary is not run on real hardware;
the acceptance workflow is unchanged since 1.9.0. The manual clean-machine smoke
tests of checklist step 7 were not run beyond what that workflow covers. The root
installers are unchanged since v1.8.0 (`install.sh` and `install.ps1`), so the
website was not rebuilt. No tag or artifact was rebuilt or overwritten after PyPI
publication. The tagged `ChangeLog.md` dates the release 2026-12-02, the day it
was published.

**v1.5.1 published and accepted (2026-11-22).** A security-only patch release:
the terminal-escape hardening from PR #22 (control characters in human-readable
output, `watch` and the TUI shown as visible escapes; MCP tools refuse a
`terminal` argument starting with `-`; journal files `0600` in a `0700`
directory). The annotated tag is fixed to merged-main commit `ebf5287` (PR #23,
changelog only), whose
[CI 45040904925](https://github.com/treeleaves30760/pairmux/actions/runs/45040904925)
and [Docs deployment 45040904959](https://github.com/treeleaves30760/pairmux/actions/runs/45040904959)
passed; the full local release checklist also passed on the pre-changelog head
`ee4f0d1`. The [tap credential check 45040632624](https://github.com/treeleaves30760/pairmux/actions/runs/45040632624)
passed before tagging. The skill did not change, so no `pairmux-skills` release
was made; `skills/pairmux/` still matches its `main`.
[Release run 45040915621](https://github.com/treeleaves30760/pairmux/actions/runs/45040915621)
passed `validate`, `windows-smoke` and `publish` on its first attempt: nine
native assets, six PyPI wheels and the Homebrew Cask at 1.5.1. Independently,
all eight downloaded assets match `checksums.txt`, PyPI's JSON lists the six
1.5.1 wheels, and the tap's Cask has `version "1.5.1"` with four sha256 values
equal to `checksums.txt`. A local isolated uv install of the public wheel on
macOS ARM64 ran `version` (1.5.1) and a healthy `doctor` (tmux backend); its
binary is identical to the `darwin_arm64` archive's.

[Published-release acceptance 45041330877](https://github.com/treeleaves30760/pairmux/actions/runs/45041330877)
passed all seven jobs on its second attempt. In the first, dispatched a few
minutes after the PyPI upload, `public-uv (macos-15)` installed and accepted
1.5.1 but then failed with `public stable changed during acceptance: expected
1.5.0, got 1.5.1` because PyPI's cached index answered with the old latest;
rerunning only that job passed. No tag or artifact was rebuilt or overwritten
after PyPI publication.

**v1.5.0 published and accepted (2026-11-19).** The annotated tag is fixed to
merged-main commit `d09c5d5` (PR #20, native Windows parity), whose
[CI 44429777904](https://github.com/treeleaves30760/pairmux/actions/runs/44429777904)
and [Docs deployment 44429777636](https://github.com/treeleaves30760/pairmux/actions/runs/44429777636)
passed. The [tap credential check 44429796684](https://github.com/treeleaves30760/pairmux/actions/runs/44429796684)
passed before tagging. The companion skill was released as `pairmux-skills`
v0.6.0 (PR #8), byte-identical to `skills/pairmux/`.
[Release run 44430150367](https://github.com/treeleaves30760/pairmux/actions/runs/44430150367)
passed `validate`, `windows-smoke` and `publish` on its first attempt: nine
native assets, six PyPI wheels and the Homebrew Cask at 1.5.0. Independently,
all eight downloaded assets match `checksums.txt`, PyPI's JSON lists the six
1.5.0 wheels, and the tap's Cask has `version "1.5.0"` with four sha256 values
equal to `checksums.txt`. A local isolated uv install of the public wheel on
macOS ARM64 ran `version` (1.5.0) and a healthy `doctor` (tmux backend); its
binary is identical to the `darwin_arm64` archive's. The live docs serve the new
`PAIRMUX_CONSOLE_PROBE` documentation.

[Published-release acceptance 44431646821](https://github.com/treeleaves30760/pairmux/actions/runs/44431646821)
passed all seven jobs on its first attempt (dispatched about 15 minutes after the
PyPI upload). The new Windows TUI, mouse and attach round trip are covered by
unit tests only; they have not been exercised interactively on real Windows
hardware. No tag or artifact was rebuilt or overwritten after PyPI publication.

**v1.4.0 published and accepted (2026-11-18).** The annotated tag is fixed to
merged-main commit `4da6418a55ccaf0e94e18f81a4c160c28e777584` (PR #18), whose
[CI 44280446216](https://github.com/treeleaves30760/pairmux/actions/runs/44280446216)
and [Docs deployment 44280443160](https://github.com/treeleaves30760/pairmux/actions/runs/44280443160)
passed. The [tap credential check 44279788039](https://github.com/treeleaves30760/pairmux/actions/runs/44279788039)
passed before tagging. The companion skill was released first as
`pairmux-skills` v0.5.0 (PR #7), byte-identical to `skills/pairmux/`.
[Release run 44280922108](https://github.com/treeleaves30760/pairmux/actions/runs/44280922108)
passed `validate`, `windows-smoke` and `publish` on its first attempt: nine
native assets, six PyPI wheels and the Homebrew Cask at 1.4.0. Independently,
all eight downloaded assets match `checksums.txt`, the PyPI simple index lists
the six 1.4.0 wheels, and the tap's Cask has `version "1.4.0"` with four sha256
values equal to `checksums.txt`. A local isolated uv install of the public wheel
on macOS ARM64 ran `version` (1.4.0), `doctor` (tmux backend) and
`events --wait --timeout 1s --exit-with-parent`; its binary is identical to the
`darwin_arm64` archive's. The live docs serve the new `--exit-with-parent` and
`PAIRMUX_TUI_AMBIGUOUS_WIDTH` documentation.

[Published-release acceptance 44281844763](https://github.com/treeleaves30760/pairmux/actions/runs/44281844763)
passed all seven jobs on its second attempt. In the first, which started about a
minute after the PyPI upload, `public-uv (ubuntu-24.04)`, `public-uv (macos-15)`
and `windows-native` could not resolve `pairmux==1.4.0` from PyPI's cached index
although their inventory check already found the six 1.4.0 wheels and PyPI's
JSON named 1.4.0 as latest; rerunning only those three jobs about five minutes
later passed. No tag or artifact was rebuilt or overwritten after PyPI
publication.

**v1.0.0: built-in multiplexer and native Windows.** v1.0.0 makes tmux
optional (a built-in PTY/ConPTY multiplexer is used when tmux is absent, and
always on Windows) and adds native Windows x86-64 and ARM64 artifacts.
Release-shape changes from that tag:

- GitHub Releases gain `pairmux_<version>_windows_amd64.zip` and
  `pairmux_<version>_windows_arm64.zip` (each `pairmux.exe`, LICENSE, README.md,
  `man/pairmux.1`): **nine native assets** instead of seven.
- PyPI gains `win_amd64` and `win_arm64` wheels: **six wheels** instead of four.
- The RPM's tmux dependency becomes `Recommends: tmux >= 3.2` (weak); the
  Homebrew cask is unchanged and still installs tmux.
- The tag workflow adds a `windows-smoke` job, required before publication: it
  installs the preserved `win_amd64` wheel with pip into a fresh venv, runs
  `pairmux.exe version` from it and from the checksummed `windows_amd64` zip,
  and requires identical executable bytes. It checks identity and version, not a
  live terminal.
- `install.ps1` installs natively by default (uv + PyPI wheel, `install.sh`'s
  source policy); the former WSL behavior is opt-in with
  `$env:PAIRMUX_INSTALL_TARGET = 'wsl'`.
- A source checkout installs offline through the root `pyproject.toml` and
  its in-tree backend (`python -m pip install .`, `uv tool install --offline .`).
  `make local-wheel` builds that host-only development wheel into
  `dist/local-wheel`; `make pypi-test` runs the packaging unit tests, including
  the source-install backend. These are never release artifacts.

**Release ordering.** Every build of the website
(`treeleaves30760/pairmux-website`) fetches the root `install.ps1` from this
repository's `main` and serves it publicly. Until a release with Windows wheels
is on PyPI, the native default fails (with a hint to use WSL) for everyone who
runs the public one-liner, so the branch was merged on 2026-10-14 and v1.0.0
prepared for release the same day. For future installer changes, keep that
ordering: merge and release together, or do not rebuild the website until the
release is public.

**Verified before v1.0.0.** Native Windows is validated by CI on hosted
Windows runners (unit, ConPTY integration with PowerShell, source install and
installer tests, plus cross-compiled vet for both architectures) and by the
release smoke job above. Draft PR #10's CI passed all of them on
`windows-latest` (Windows Server 2025) at `ce3f74e`, including PowerShell's
OSC 133 marks reaching pairmux through ConPTY. On 2026-10-14 the branch was
also accepted on real Windows 11 Pro x86-64 hardware (build 26200) with a
locally built binary: unit, packaging and built-in integration suites;
`doctor`; the `new` → `run` → `peek` → `log` → `kill` loop with exit codes and
CJK/emoji output in Windows PowerShell 5.1, cmd.exe and Git Bash terminals;
interactive prompts answered with `send`; job-object process-tree kill; Ctrl-C
delivery; the server's idle exit and on-demand restart; a human `attach` driven
through a nested ConPTY (mirroring, typing, `Ctrl-b d`); `watch`; `mcp serve`
over stdio; and `install.ps1` with `PAIRMUX_DRY_RUN`. That acceptance found and
fixed the cmd.exe sentinel output and exit-status defects and the inherited
Ctrl-C suppression recorded in the changelog. Older Windows 10 builds are
untested, and the Windows ARM64 binary has been cross-compiled but not run. The
published-release acceptance workflow keeps its WSL1 job (now through the
opt-in WSL target) and gains a `windows-native` job, described below, that has
not yet run against a published release.

## Release channels

| Channel | Implementation | Release operation |
| --- | --- | --- |
| GitHub Releases | GoReleaser builds four macOS/Linux `.tar.gz` archives, two Windows `.zip` archives (`windows_amd64`, `windows_arm64`), two Linux `.rpm` packages, and `checksums.txt`: **nine native assets** from v1.0.0 (seven through v0.6.0). | Push a canonical SemVer tag. The existing workflow verifies and stages the exact artifacts before publishing the release. No `.deb` is produced. |
| PyPI | Six platform wheels (macOS x86-64/ARM64, manylinux x86-64/aarch64, `win_amd64`, `win_arm64`; four through v0.6.0) wrap the same verified Go binaries; wheel installation requires Python >= 3.9. | Configure the `PYPI_TOKEN` repository secret or migrate to Trusted Publishing. The tag workflow uploads only the verified wheels, after the Windows smoke job passes. Smoke-test persistent `uv tool install` and `pairmux update` first, plus optional `uvx` quick runs. |
| Website installer | Root `install.sh` installs the pairmux wheel from `https://pypi.org/simple` through uv, bootstrapping official Astral uv and a compatible managed Python if needed. `install.ps1` applies the same policy natively on Windows by default; `PAIRMUX_INSTALL_TARGET=wsl` delegates into WSL as before. | After either root installer changes on `main`, rebuild the website (re-run the latest `ci` workflow in `treeleaves30760/pairmux-website`, or push a commit there), then test the public `/install.sh` and `/install.ps1` endpoints against `main`; see [Websites and installer delivery](#websites-and-installer-delivery). Mind the release ordering above for `install.ps1`. The Bash installer no longer selects GitHub archives or consumes `checksums.txt`. |
| RPM files | GoReleaser emits installable `.rpm` release assets for Linux x86-64 and ARM64. Through v0.6.0 they require tmux >= 3.2; from v1.0.0 they only recommend it (`Recommends: tmux >= 3.2`). | No extra work for direct package downloads. Verify checksums and smoke-test a local RPM; there is no Yum repository. |
| Homebrew tap | **Active.** GoReleaser renders the cask (binary + manpage, `depends_on formula: tmux`, quarantine-stripping postflight) during the build; the release workflow pushes `Casks/pairmux.rb` to [`homebrew-pairmux`](https://github.com/treeleaves30760/homebrew-pairmux) after the release goes public. Prereleases are skipped. | Smoke-test `brew install --cask treeleaves30760/pairmux/pairmux` + `pairmux doctor` on a clean machine after each stable release. |

The public entry points are [Home](https://pairmux.treeleaves30760.com),
[PyPI](https://pypi.org/project/pairmux/), and
[Docs](https://pairmux-docs.treeleaves30760.com/). GitHub remains the repository,
issue tracker, release archive, and source of the changelog.

## Release checklist

1. Sync `../pairmux-skills/skills/pairmux/` into `skills/pairmux/` and confirm
   that `diff -ru` reports no differences.
2. Update `ChangeLog.md`: move `[Unreleased]` entries into the next dated
   version and add its release comparison link. Do not call a version published
   until its tag workflow and public release verification complete.
3. Run the local validation suite from the repository root:

   ```sh
   gofmt -w .
   go vet ./...
   go test -race -count=1 ./...
   PAIRMUX_TEST_UV="$(command -v uv)" \
   PAIRMUX_TEST_PYTHON="$(command -v python3)" \
     ./scripts/test-update-uv.sh
   go test -race -tags integration -count=1 ./test/...
   python3 -m unittest discover -s packaging/pypi -p 'test_*.py'   # or: make pypi-test
   shellcheck install.sh scripts/*.sh
   ./scripts/test-install.sh
   ./scripts/validate-commit-subjects.sh --self-test
   goreleaser check
   goreleaser release --snapshot --clean --skip=publish
   npm --prefix website ci
   npm --prefix website run audit
   npm --prefix website run typecheck
   npm --prefix website run build
   ```

   The opt-in `uvintegration` tests require the supplied installed uv/Python and
   use local test wheels in isolated HOME/config/cache/tool/bin directories,
   without tmux or package/Python downloads. `test-update-uv.sh` first verifies
   the exact tagged suite exists, so a missing test or a mock-only name match
   cannot pass the gate. A test-only runner checks the production updater argv
   before redirecting installation to that local wheelhouse; it is not a
   production source override. CI is configured to run this with uv 0.11.16 on
   macOS/Linux and again in release validation. The older fixture contains the
   new updater with an older version stamp: real v0.5.3 has no update command, so
   public bootstrap is a separate post-publication check.

   Use only a fresh build output. From v1.0.0, verify
   **four `.tar.gz` archives + two Windows `.zip` archives + two RPMs + one
   checksum file = nine native assets**, six wheels (including `win_amd64` and
   `win_arm64`), and zero `.deb` files. (v0.6.0 and earlier: seven native
   assets and four wheels.) `go test` on macOS/Linux does not exercise the
   Windows build; rely on the Windows CI jobs for that, including
   `windows-arm64-unit` on `windows-11-arm`, which runs the unit and packaging
   tests on native ARM64 (the Windows ARM64 binary has still not been accepted
   on real hardware).
   The release workflow retains its build-once / verify / publish pipeline;
   it validates wheel installation against the staged artifacts before
   publishing, not against a version that is not yet on PyPI.
4. Record the full commit hash to tag and confirm the `govulncheck` jobs passed
   on that commit. Check the `publish` job's GitHub permissions (`contents: write`,
   `id-token: write` and `attestations: write`), PyPI secret presence and the stable-release
   Homebrew tap credential (see below). `uv publish --dry-run`
   validates local distributions, not the PyPI token's upload authorization;
   treat prior successful uploads as historical evidence only. Confirm actual
   publishing authorization from the upload result, and preserve the original
   artifacts for recovery if any wheel is accepted. For the v0.5.3 migration,
   the homepage and migration guide source are available and the former APT
   publisher is retired. Documentation HTTPS was deferred during that release
   and confirmed complete on 2026-10-09; do not infer new CLI publication from
   website availability.
   The `go` line in `go.mod` names an exact patch release on purpose: CI, the
   release workflow and anyone building from source then use at least that
   toolchain, instead of whichever patch a runner image happens to cache
   (the first scan ran on a cached 1.26.11 one release behind the fix). When
   the weekly scan fails with `Fixed in: …@go1.X.Y`, raise that line to
   `go 1.X.Y` in a pull request, let CI run, and release.
5. Create and push the next annotated SemVer tag from validated `main`.
   Confirm that tag and PyPI version do not already exist. `v0.5.3` is already
   published and must not be recreated or moved.
6. Watch the tag workflow. After the Windows smoke test and publish
   preflight, the workflow attests the **nine** verified native assets and
   **six** wheels for releases after 1.12.0. If attestation fails, rerun
   only the failed job while the validated artifacts are still available
   (one-day retention). No draft or package has been written by that attempt.
   After attestation, the job stages the native assets in a draft GitHub
   release, publishes the wheels to PyPI, makes the GitHub release public
   and updates Homebrew for stable tags. Do not rebuild between stages.
7. After publication, download the nine assets from GitHub and all six wheels
   from PyPI. Check the archives and RPMs against `checksums.txt`. For releases
   after 1.12.0, verify **each** download, including `checksums.txt`. Replace
   `FILE`, `vX.Y.Z` and `COMMIT_SHA` with its path, the release tag and the
   full commit hash recorded in step 4.

   ```sh
   gh attestation verify FILE --repo treeleaves30760/pairmux \
     --signer-workflow treeleaves30760/pairmux/.github/workflows/release.yml \
     --source-ref refs/tags/vX.Y.Z --source-digest COMMIT_SHA
   ```

   Stop on any mismatch. For a stable release, also check each cask `sha256`
   against the corresponding verified tarball.
8. On clean or isolated systems, smoke-test persistent `uv tool install pairmux`
   and, from v0.6.0, `pairmux update` followed by `version`/`doctor`. Also test the
   website installer, optional uvx quick runs, a direct RPM, and Homebrew. From
   v1.0.0, also test a native Windows install (`install.ps1` default
   and `uv tool install pairmux`), where `pairmux update` must succeed on a
   uv install (reporting `refreshed` or `updated`, with `version` and `doctor`
   healthy afterwards and no `pairmux.exe.old-*` file left in the tool root or
   executable directory other than one still held by a running process) and a
   macOS/Linux machine without tmux, where `doctor` must report the built-in
   backend. Windows installs that cannot update (a custom `UV_TOOL_DIR` run
   from the copied executable, a path containing ` (`) must refuse with
   `E_UPDATE` and the documented hint. A console without VT input should keep
   the `ls` table and fail `tui` with `E_BAD_ARGS`.
   Start an older-release bootstrap check with `uv tool install 'pairmux==0.5.3'`,
   then `uv tool install --upgrade pairmux`, and only then `pairmux update`.
   Substitute a new release pin only **after** its upload succeeds. A same-version
   update reports `refreshed`, not a write-free no-op; a failed uv operation may
   have changed the environment, so do not promise automatic rollback.
   Verify wheel metadata has the new Home/Docs domains and the GitHub
   Repository URL. Use isolated HOME/tool/cache directories so an existing
   installation or cache does not stand in for the release under test.
   Never publish artifacts from an old local `dist/` directory.

### Published-release platform acceptance

After the stable release and tap publication succeed, dispatch the
`Published release acceptance` workflow with its exact canonical `vX.Y.Z` tag.
It can be dispatched at once. Its first job waits until PyPI's simple index,
which uv reads, lists the new wheels (the JSON API can name the new version a
few minutes earlier), and then until the newest wheel is eleven minutes old.
The second wait is there because seeing the wheels is not enough: the index is
served with `cache-control: max-age=600` and `vary: Accept`, so the CDN keeps
a copy per `Accept` header for up to ten minutes, and uv sends a different
header than the check does. v1.13.1 and v1.14.0 each had jobs fail on a copy
from before the upload after the check had read a current one. Expect the
first job to take up to that long straight after a release, and no time for a
release older than that. To look at the index yourself:

```sh
curl -s -H 'Accept: application/vnd.pypi.simple.v1+json' https://pypi.org/simple/pairmux/ \
  | grep -o 'pairmux-X\.Y\.Z-[^"]*\.whl' | sort -u
```

A job that still fails with "there is no version of pairmux==X.Y.Z", or with
"public stable changed during acceptance", read a cached page all the same:
rerun only that job (`gh run rerun <run> --failed`) and record it, because
the wait is then too short.
For releases after 1.12.0 the inventory job verifies the attestation for
`checksums.txt` against the release workflow and tag. Keep the per-file checks
in step 7 above. Acceptance consumes public artifacts only. It records
release/PyPI sources and checksums, and requires the installed binary to match
the selected native bytes, an exact version, healthy JSON `doctor`, and a live
isolated terminal command with `done`, exit 0 and one unique marker line.

- Public uv on Ubuntu/macOS: fresh isolated persistent install, public v0.5.3
  bootstrap followed by uv upgrade and same-version `refreshed`, and the public
  pinned Bash installer. The actual upgraded version is matched to its verified
  native/wheel bytes even for historical tags or differing channel-latest values;
  missing/inconsistent public provenance fails closed. The refresh probe retains
  the old canonical executable open, requires a distinct replacement inode and
  unchanged held bytes, then verifies the replacement hash/version. A healthy
  `refreshed` JSON response alone cannot pass. Public installer hashes are logged;
  checkout/deployed bytes are checked separately because website deployment can lag.
- Homebrew on fresh macOS: real tap/cask installation, tap commit and checksum,
  tmux dependency metadata and whether tmux was already installed, plus refusal
  of non-uv `pairmux update` without changing the binary.
- RPM: real `dnf` installation in official Fedora 44 x86-64 userspace on an
  Ubuntu Docker host, resolving tmux from pairmux's dependency. This is not
  bare-metal Fedora or ARM64 RPM runtime coverage.
- WSL: Windows 2025 importing checksum-verified official Canonical Ubuntu 24.04
  as an owned **WSL1** distribution, a non-root default user, production
  `install.ps1`, and Linux runtime/cleanup. Unsupported runner features fail;
  mocks and WSL2 are not substitutes.
- Native Windows (v1.0.0 and later): Windows 2025 installing the public
  `win_amd64` wheel with uv into an isolated tool directory under the PyPI-only
  policy, requiring the installed `pairmux.exe` to match the checksummed
  `windows_amd64` zip, a healthy `doctor`, and a built-in-backend
  `new`/`run`/`kill` round trip. The published-release check decides whether the
  tag has Windows assets: the job is skipped only for a verified macOS/Linux-only
  release such as v0.6.0, and fails closed for any inconsistent asset set.

All jobs preserve logs/provenance even on failure. The helpers first passed
local model-free tests and the common runtime probe against the unchanged
installed v0.5.2, and exact-source actionlint after renewed authorization.
Actual hosted/public channel acceptance then passed in
[run 37950571238](https://github.com/treeleaves30760/pairmux/actions/runs/37950571238)
for v0.6.0 with the coverage and limitations recorded above. Prepared checks are
not substituted for those actual installation results.
Review also reproduced and fixed relative uv discovery with `PATH=.` and
`GODEBUG=execerrdot=0`; lookup results are now rejected before path resolution,
with zero subprocess calls in the regression. Post-fix local Go vet/race and real tmux integration,
all six real offline uv cases, 25 packaging tests, 20 acceptance-helper tests,
installer mocks/ShellCheck, 24 landing tests/build, and GoReleaser configuration
checks passed. The helper regressions include no-op refresh, held-byte mutation,
wrong actual-version bytes under channel-latest disagreement, and unverifiable
historical upgrades; focused post-fix review found no remaining actionable defect.
At that checkpoint, those results did not replace the final-head hosted CI
gate. At `aea81e2`,
[CI run 37880838961](https://github.com/treeleaves30760/pairmux/actions/runs/37880838961)
passed both real uv 0.11.16 suites and Windows parsing but failed Linux ShellCheck
on the runtime-helper argument guard and a Linux tmux test's temporary HOME
teardown race. The guard now uses an equivalent explicit conditional. The
test-only cleanup tracker retains owned process birth identities across pane
removal and server shutdown, waits for live exit writers before removing HOME,
and skips tmux instrumentation for intentionally malformed socket fixtures.
Controlled history-writer and malformed-endpoint regressions were red before
the fixes and green afterward; the final focused race suite passed 20 repeats,
independent review found no outstanding defect, and the final full tagged
vet/race suite passed locally (87.725 seconds). Production behavior and existing
assertions are unchanged. At that checkpoint, current-head hosted CI still had
to pass; the failed run was not a release gate pass. The separately authorized
[tap credential run 37886587406](https://github.com/treeleaves30760/pairmux/actions/runs/37886587406)
passed read/write and probe deletion, with its final survivor check confirming
cleanup. The public Bash installer still lagged the checkout's ambiguous-uv
listing guard at that checkpoint; verify deployment bytes again after `main`
publication rather than treating the local build as deployed.

### Rotating `HOMEBREW_TAP_GITHUB_TOKEN`

Run `scripts/set-tap-token.sh`. Do not do this by hand: the procedure has two
traps that both fail *silently*, and v0.3.0 hit both.

- A token handed between commands in an environment variable is lost whenever
  each command runs in its own shell — an agent's shell-out, a new tab, a `!`
  prefix. It then reads as empty rather than unset.
- `gh` treats an empty `GH_TOKEN` as "none supplied" and falls back to the
  ambient login, so the verification kept passing against a different
  credential entirely, and `gh secret set` stored an empty secret.

The script runs the whole thing in one process: it proves the token can read
**and write** the tap before storing it (read access alone is not enough — a
`Contents: Read` token passes a read check and still cannot push the cask),
stores it over stdin so it never reaches argv, then dispatches the **Tap
credential** workflow, because only Actions can see what was actually stored.
That workflow (`gh workflow run tap-credential.yml`) is also the standalone
check to run any time; it removes the probe file it writes. The release
preflight repeats the read check for stable tags, so a broken token fails the
run before anything is published rather than after PyPI.

## Homebrew (activated 2026-08-01)

Homebrew installs pairmux and its tmux >= 3.2 dependency in the same command.
From v1.0.0 tmux is optional for pairmux, but the cask still installs
it, so tmux remains the automatically selected backend on Homebrew machines.
How it is wired:

- The tap repo is [`treeleaves30760/homebrew-pairmux`](https://github.com/treeleaves30760/homebrew-pairmux);
  a repo-scoped PAT lives in the `HOMEBREW_TAP_GITHUB_TOKEN` Actions secret
  (the workflow's default `GITHUB_TOKEN` cannot push cross-repo).
- This pipeline uses GoReleaser as a **builder only** (`--skip=publish`), so
  the cask config's `skip_upload: auto` never publishes from GoReleaser
  itself. Instead the validate job preserves the rendered
  `dist/homebrew/Casks/pairmux.rb` as an artifact, and the publish job pushes
  it to the tap via the GitHub contents API **after** the release goes
  public — never for prerelease tags — then reads it back and byte-compares.
- After each stable release, smoke-test on a clean machine:
  `brew tap treeleaves30760/pairmux`, `brew trust --tap treeleaves30760/pairmux`
  (Homebrew 7+ loads third-party casks only from trusted taps), then
  `brew install --cask treeleaves30760/pairmux/pairmux`, then
  `pairmux version` and `pairmux doctor` (confirms tmux arrived and that no
  Gatekeeper prompt appears; the cask's postflight strips the quarantine
  attribute from the fetched binary).

Signing and notarization of the macOS binaries and an SBOM remain recommended
for a wider stable release. The build provenance attestation covers the
tarballs. The cask installs from checksummed GitHub tarballs independently of
the PyPI-based `install.sh`.

## Recovering a partially published release

Wheels embed the Go binary whose build stamps `mod_timestamp` from the commit,
so **artifacts are not reproducible across commits** and PyPI forbids filename
reuse. Consequences, learned on v0.2.0:

- Once the PyPI step has succeeded, **never delete/re-point the tag, rebuild
  the published wheels, or rerun the full release workflow**. A retag/rebuild
  can produce different bytes and PyPI rejects reused filenames with
  "File already exists". Complete the remaining steps manually with the
  original validated artifacts instead: undraft with
  `gh release edit vX.Y.Z --draft=false`, download the run's
  `validated-homebrew-cask` artifact, verify its sha256 values against the
  release's `checksums.txt`, and push it to the tap with the contents API
  (same call as the workflow step). If new bytes are needed, publish a new
  version rather than changing the old tag or PyPI version.
- Deleting a release's tag flips the published release back to **draft**;
  restoring the tag does not un-draft it.
- A failed publish job cannot simply be re-run: its preflight refuses a tag
  whose release already exists and is no longer a draft. Complete by hand.
- v0.3.0 hit exactly this with the tap token (`403 Resource not accessible by
  personal access token`) *after* PyPI and the public release had both
  succeeded. The manual completion above worked unchanged: download
  `validated-homebrew-cask`, match its four sha256 values against the release's
  `checksums.txt`, PUT it with the contents API, read back and byte-compare,
  then `brew fetch --cask` to confirm. The preflight added afterwards is what
  stops that ordering from recurring.
- Smoke-test after recovery: `brew tap treeleaves30760/pairmux` and
  `brew fetch --cask treeleaves30760/pairmux/pairmux` must verify checksums.

## Websites and installer delivery

The two sites have separate deployment paths:

- **Homepage:** `https://pairmux.treeleaves30760.com`, a Vue 3 + vite-ssg site
  in the private `treeleaves30760/pairmux-website` repository. Its own GitHub
  Actions `ci` workflow builds it from that repository's `main` and deploys it
  to the Cloudflare Pages project `pairmux-website`. The build fetches this
  repository's root `install.sh` and `install.ps1` from `main`
  (`https://raw.githubusercontent.com/treeleaves30760/pairmux/main/install.sh`),
  so there is no second installer implementation, but an installer change here
  is not public until the website rebuilds. After changing either installer,
  re-run that repository's latest `ci` workflow (Actions → ci → Re-run jobs) or
  push a commit there, then verify that the served scripts match `main`:

  ```sh
  curl -fsSL https://pairmux.treeleaves30760.com/install.sh | diff - <(curl -fsSL https://raw.githubusercontent.com/treeleaves30760/pairmux/main/install.sh)
  curl -fsSL https://pairmux.treeleaves30760.com/install.ps1 | diff - <(curl -fsSL https://raw.githubusercontent.com/treeleaves30760/pairmux/main/install.ps1)
  ```

  Until 2026-10-15 the homepage was built from this repository's `landing/`
  directory by the Git-integrated Cloudflare Pages project `pairmux`; both were
  retired when the site moved.
- **GitHub Pages docs:** `https://pairmux-docs.treeleaves30760.com/`, built
  from `website/` by `.github/workflows/docs.yml`. Docusaurus uses `baseUrl: '/'`
  and preserves the existing page slugs and strict broken-link checks.

Follow [website/README.md](./website/README.md#deployment-and-custom-domains)
for the docs site's custom-domain registration, DNS, HTTPS, and deploy
verification; the homepage's Cloudflare Pages project and custom domain are
managed with `pairmux-website`. GitHub Actions Pages ignores repository `CNAME`
files; configure the docs custom domain in Pages settings/API instead.

## APT / Debian retirement

v0.5.3 removes `.deb` generation and APT distribution guidance, but retains
RPMs, tarballs, Homebrew, PyPI, and `apt install tmux` as the way to get tmux.
The [migration guide](https://pairmux-docs.treeleaves30760.com/migrating-from-apt)
covers the former source, origin pin, keyring package/file, and PATH shadowing.
The installer does not run sudo or clean up system-package configuration.

The external retirement was completed on 2026-10-08 after the operator approved
proceeding without waiting for documentation HTTPS. The publisher was disabled
and its waiting run cancelled before its Pages and public repository were
removed. Only the 16 approved historical `.deb` assets were deleted; all 56
surviving release assets and historical tags were verified unchanged. Dated
retirement notices were appended to the original release notes, pointing to the
[migration guide source](./website/docs/migrating-from-apt.md). The local
`pairmux-apt` clone remains an offline backup, not a complete backup of Issues,
Actions or secrets; third-party forks and caches cannot be removed by this process.

Keep historical checksums, other release assets, and published PyPI versions
unchanged. Old checksums may still list `.deb` hashes as a historical record;
do not apply the new seven-asset rule retroactively or re-publish an existing
PyPI version.
