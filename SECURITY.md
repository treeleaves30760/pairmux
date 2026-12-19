# Security policy

## Supported versions

Security fixes target the latest stable minor release of pairmux. Use the latest patch in that
line. Older minor releases and prereleases do not receive regular security fixes.

## Report a vulnerability privately

Use [GitHub private vulnerability reporting for treeleaves30760/pairmux](https://github.com/treeleaves30760/pairmux/security/advisories/new).
Please keep the details out of public issues, discussions and pull requests.

Include the output of `pairmux version`, your operating system, the backend (tmux or built-in),
how you installed pairmux, and the smallest steps that show the problem. Tell us what access
someone needs and what they could read or change. Use dummy credentials. Leave out real
transcripts, environment dumps, notification URLs and tokens.

## What to report

Reports about the CLI, either terminal backend, the MCP server, agent hooks, journals and
exports, installers, and release packages are welcome. Examples include another local user
being able to control your terminals, an unexpected disclosure of credentials, or a release
installing different code from the one you selected.

One user's pairmux is one trust domain. Scope and approval checks guide cooperating agents.
A process running as you can already use your shell, change your files and access your sockets.
See the [security overview](./website/docs/security.md) for the controls and their limits.
If you are unsure whether a problem falls in scope, please report it privately.

## What to expect

A maintainer will try to acknowledge the report in the private thread, reproduce the problem
and discuss next steps with you. There is no fixed response or release deadline. Please give
the maintainer a chance to coordinate a fix and disclosure with you before publishing details.

## Checking for known vulnerabilities

pairmux uses only the Go standard library. On pull requests, pushes to `main` and a weekly
schedule, [govulncheck](./.github/workflows/govulncheck.yml) scans the code and integration
tests for all six release targets using the Go version selected from `go.mod`. A call path to
a known vulnerable symbol fails the scan. Affected imports without a call path appear in
the log. This checks the standard library used by the code. It does not audit the
compiler or certify previously released binaries.

## Verifying a download

Before you unpack an archive or install an RPM, compare its SHA-256 with the exact filename
in `checksums.txt` from the same [release](https://github.com/treeleaves30760/pairmux/releases).
For a wheel, use the SHA-256 on PyPI for that filename or a digest you recorded separately.
Stop if the entry is missing or the hash differs. Someone who replaces both the file and
its checksum can make the hashes match.

For **1.13.0 and later releases**, verify the downloaded file with GitHub CLI. Replace `FILE`
with the archive, RPM, `checksums.txt` or wheel. Use the original file before extraction.

```sh
gh attestation verify FILE --repo treeleaves30760/pairmux
```

To require the release workflow and a particular commit, add
`--signer-workflow treeleaves30760/pairmux/.github/workflows/release.yml`,
`--source-ref refs/tags/vX.Y.Z` and `--source-digest COMMIT_SHA`. Supply the expected
tag and full commit hash from your release review. Stop if verification fails.

The signed attestation ties the file's digest to the release workflow at that commit.
It cannot tell you whether the source is bug-free or what a package manager delivered.
Verify the PyPI wheel directly and check that any copy you install has the same SHA-256
as the attested wheel. For Homebrew, compare the cask's `sha256` for your platform and the
hash of the downloaded tarball with the SHA-256 of the verified release tarball.
See [Verifying a download](./website/docs/security.md#verifying-a-download) for commands.
