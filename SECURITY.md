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
