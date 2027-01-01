---
title: Agent hierarchy
description: "Start workers in their own layers, give them tasks with ask or tell, collect their answers with wait --turn, and follow the whole tree."
---

# Agent hierarchy

An agent that runs in a pairmux terminal can use pairmux itself. Whatever it opens lands **one layer
down**, on an endpoint of its own, so a coordinator can start workers, each worker can start its
own sub-agents, and every layer stays separate: names never collide across layers, `ls` at one layer
lists that layer, and killing a terminal tears down every layer below it.

![Concept: you at the top; a lead agent drives api and web workers; api drives its own tests, lint and release sub-agents; reports flow up; a passphrase prompt is handed to you; front ends read the same tree](/img/concept-agent-tree.svg)

```text
you (human, your own terminal)       ← the top: no scope, drives everything
└─ lead      claude                  ← layer "pairmux"
   ├─ api    codex                   ← layer "pairmux-lead"
   │  └─ tests  shell                ← layer "pairmux-lead-api"
   └─ web    claude
```

## Control flows down, never up

Every terminal pairmux creates is given a **scope**: the layer below it. A process inside the
terminal may address that layer and anything under it, and nothing else.

| from `api`'s pane | result |
|---|---|
| `pairmux ls`, `pairmux run tests "go test ./..."` | allowed — its own layer |
| `pairmux --socket pairmux-lead-api-tests ls` | allowed — further down |
| `pairmux --socket pairmux ls` (the top layer) | `E_SCOPE` |
| `pairmux --socket pairmux-lead send web --text …` (a sibling) | `E_SCOPE` |
| `pairmux --socket pairmux-lead kill api` (itself, from above) | `E_SCOPE` |
| `pairmux report "API done; 3 tests added"` | allowed — the one upward channel |

So the top of the tree — the agent you run in your own terminal, or a session you started from the
TUI — is never driven by anything below it. Only a human (a process with no scope) can address it.

The scope is a **guardrail for cooperating agents, not a security boundary**: every layer runs as the
same user, and a process that deliberately clears `PAIRMUX_SCOPE` is outside it. What it reliably
stops is the realistic failure: an agent copying a `--socket` out of a hint, a log, or its own
instructions and typing into a terminal it was never given. Terminals created by an earlier
pairmux carry no scope and are unrestricted until recreated.

## Reach any descendant by path

A coordinator does not need to know derived endpoint names. Address a terminal below by its path,
relative to where you stand:

```bash
pairmux ls --tree                       # the whole subtree, each row with its path
pairmux peek api/tests                  # terminal tests in the layer api drives
pairmux run api/tests "go test ./..." --timeout 30s
pairmux wait api/tests --done --timeout 120s
pairmux new --name api/lint --cmd "npm run lint -- --watch"   # create directly in api's layer
pairmux kill api/tests
```

Replies come back in the same terms: `terminal` is `api/tests`, and every suggested `next` command
addresses `api/tests`, so following them stays on the right layer. Each `wait`, `tell` or
`ask` can name several terminals of **one** layer (`wait api/tests,api/lint --done --all`).
Use separate calls for different layers.

## An agent outside pairmux

An agent that does not run in a pairmux terminal has no scope, so an MCP client you connect with
`pairmux mcp serve` works on your own layer. Give it one of its own with `--layer` (v1.19.0+):

```json
{"command": "pairmux", "args": ["mcp", "serve", "--layer", "trainer"]}
```

It then stands where an agent in a terminal called `trainer` would: it drives what it opens and what
is below that, and cannot address your terminals or another layer's. Two clients with different names
can both have a terminal called `job`. You reach them as `trainer/job`:

```bash
pairmux ls --tree              # lists trainer/job beside your own terminals
pairmux attach trainer/job     # look, take over, hand back
pairmux kill trainer           # end the layer and everything in it
```

The layer outlives the client. A client started again with the same name finds its terminals as it
left them. Clients that should share terminals use the same name. `pairmux kill trainer` ends the
layer and everything below it; `pairmux kill --all` leaves it running and says so. A layer and a
terminal cannot have the same name; `pairmux prune trainer` frees the name of a layer you no longer
use.

Some clients end every program their MCP server started, this layer included.
[KohakuTerrarium](./kohakuterrarium.md#jobs-that-run-for-hours) is one. Open the layer yourself first,
with `pairmux new --name trainer/home`, and its terminals stay.

## Talking to a worker

In v1.12.0+, try `pairmux ask api "Which tests cover GET /users?"` once the worker is at its
input prompt. With `agent.hooks` set to `active`, [`ask`](../cli-reference.md#ask) returns the
worker's own final message in `output`. Whether a CLI reports its turns depends on its version and
the operating system; from v1.15.0, `pairmux doctor` says what each installed one (`claude`,
`codex`, `agy`) will report on this machine, before you start a worker. The first
message asks the worker to begin with
`DONE`, `BLOCKED` or `QUESTION`. Check the evidence it gives before relying on the answer.

Claude Code 2.1.76 or newer loads [turn hooks](../cli-reference.md#agent-hooks) through
`--plugin-dir` from the terminal's state directory. A host can keep updating its original
`--settings` file. With `--bare --agent-hooks`, pairmux only adds flags and leaves every
host argument and the files it names untouched.

For three agents, let the coordinator give independent tasks to workers `a` and `b` in its layer.
[`tell`](../cli-reference.md#tell) returns after delivery, so both can work at once.

```bash
pairmux tell a "Find callers that assume GET /users always returns a row."
pairmux tell b "Find tests that exercise GET /users with no rows."
pairmux wait a,b --turn --timeout 30m
```

Check both deliveries before waiting. On `pasted`, pairmux withheld Enter. Inspect that
worker's screen. Once both messages are submitted, `wait` names the first worker to finish or
need a decision in `terminal`. After a `turn-end` from `a`, use `pairmux wait b --turn` for the
other answer. Reading an answer leaves it available until the next input. On `timeout`, inspect
the screen and repeat the wait.

To collect both answers together, add `--all` to the turn wait. For the same question
to two models, use `pairmux ask a,b "Which empty-list cases are missing?"`. Either way,
read the ordered `results`. The [coordinator recipe](#a-coordinator-recipe) shows how to
use the answers.

`blocked` means the agent CLI needs a decision. Read `output` and `peek NAME --screen`.
Only answer prompts you have authority to handle. Use `wait NAME --human --notify` for
a human handoff, then resume `wait NAME --turn`. Codex 0.177.3+ with
[native hooks](../cli-reference.md#agent-hooks) reports permission prompts and returns
`turn-failed` on refusal or Esc. With `notify` alone, check the screen for prompts on `timeout`.

If a worker with active hooks finishes or aborts a turn without its stop hook firing (for
example, a withheld message or a usage-limit notice), `wait --turn` returns `status: stable`
after 30 seconds of unchanged rendered screen text and records `turn_quiet`. That closes the
turn so `agent.state` returns to `idle` and the next `tell` or `ask` is accepted normally.
`ask` puts the settled screen in `output`; inspect `peek NAME --screen` before acting, because
this is the screen rather than the agent's final message. In a `--all` gather, such a row
settles as `stable` without stopping the other workers.

### Wait past interim turns with `--until`

Some agent CLIs end a turn while a command they started is still running, with a sentence such
as "the tests are now running", and start the next turn by themselves when the command
finishes. `ask` and `wait --turn` then return the interim sentence, not the result.

Ask for a fixed closing line in the brief, for example by ending `brief.md` with
`End with a line starting STATUS:`, and give that line's pattern to `--until` (v1.14.0+):

```bash
pairmux ask worker --file brief.md --until '(?m)^STATUS:'
```

`--until` takes a Go regular expression and matches it against the turn's whole final message.
A turn that ends without matching is passed over and pairmux waits for the next one; the turn
that matches is returned with `until: "matched"`.

When a turn ends without matching, the screen holds still for 30 seconds (`PAIRMUX_TURN_QUIET`
changes this), and no process the agent started since your message is still running, pairmux
returns that turn with `until: "unmatched"`: the agent looks finished, without the closing line
you asked for. A job that detached itself from the agent is not seen. Where the process table
cannot be read, the still screen alone decides and `next` says how to raise `PAIRMUX_TURN_QUIET`
and wait again.

`blocked`, `turn-failed`, `pending-approval`, `dead` and `stable` are not affected by `--until`
and return at once. On a timeout, `next` says how many turns were passed over. A turn that was
passed over is not marked as read, so `pairmux wait worker --turn` without `--until` still
returns the latest one.

## Report upward

Use `report` for an update a worker sends without being asked, even while it is still working.
It leaves a note on the reporter's own row in the layer that owns it.

```bash
# inside api's pane
pairmux report "The API schema changed. Please alert the web worker."
```

The coordinator receives it in the `notes` of its next `run`/`peek` on `api`, or blocks for it:

```bash
# lead, waiting for any of its workers to report
pairmux wait api,web --note --timeout 1800s
```

`report` is the only command that addresses anything above the caller's layer. A normal
answer goes back automatically when the parent uses `ask` or `wait --turn` with hooks active.

## Supervise without polling: `events --wait`

A coordinator with several workers should not loop over `peek`. One blocking call returns as soon as
anything in its subtree changes, names what changed, and says what to do about it:

```bash
# lead: block until any worker or sub-worker needs input or dies
pairmux events --tree --wait --status awaiting-input,dead --timeout 30m
```

![An agent's terminal: ls --tree lists the fleet, events --wait returns when lead/api/tests reaches a passphrase prompt, and peek shows the prompt with the instruction to hand off to the human](/img/cli-supervise.svg)

`--status` keeps only the events that leave a terminal in one of the given states (`running`,
`idle`, `awaiting-input`, `dead`); without it, the first change of any kind returns. `--max N` waits
for N changes before it returns. On `timeout`, the reply's `next` repeats the call with a longer
deadline. Over MCP, use `pairmux_events`. A worker's `agent.state` can change while the
terminal's `status` stays `running`. Omit `--status` to see those changes too. Use `wait --turn`
to collect an answer and `wait --note` for a specific worker's `report`.

## The environment each terminal carries

| variable | value inside terminal `api` of layer `pairmux-lead` |
|---|---|
| `PAIRMUX_NAME` | `api` |
| `PAIRMUX_SOCKET` | `pairmux-lead-api` — where its own `pairmux` commands go |
| `PAIRMUX_SCOPE` | `pairmux-lead-api` — the highest layer it may address |
| `PAIRMUX_OWNER_SOCKET` | `pairmux-lead` — where `report` writes |

## Watching and steering the tree: `pairmux tui`

`pairmux tui` is the human's console over the whole tree. Typing a bare `pairmux ls` (or `list`)
at your own terminal opens it too; agents, pipes and `--json` keep getting the listing.

![The pairmux TUI: the agent tree with live status on the left, the selected agent's screen on the right, and every control set into the box borders](/img/tui-overview.svg)

In the TUI you can attach to any terminal with `⏎` (or double-click its row), create workers at the
top (`n`) or under the selected agent (`c`), answer a prompt an agent handed you, leave notes, and
run any pairmux command. Destructive actions ask first, and every action runs the same subcommand an
agent would, so the TUI follows the CLI's rules exactly. The [TUI guide](./tui.md) has the full key
map, the mouse controls, and a tour of each view.

## A coordinator recipe

```bash
# From your own terminal, give the lead a task and permission to use pairmux workers.
pairmux new --name lead --size 160x200 -- claude
pairmux peek lead --screen
pairmux ask lead "Use pairmux workers for the /users API and web view. Verify both changes." --timeout 30m
```

Inside `lead`, give the implementers separate directories in the same checkout. Start a
read-only reviewer at the repository root. Inspect each screen for the expected model,
login and input box before sending work.

```bash
pairmux new --name api --cwd ./services/api --size 160x200 -- codex
pairmux new --name web --cwd ./web --size 160x200 -- agy
pairmux new --name review --size 160x200 -- claude
pairmux peek api --screen
pairmux peek web --screen
pairmux peek review --screen
```

Save the following as `brief.md`. The first message names each terminal, so one file
can assign distinct jobs. The reviewer reads the committed code while the other two
edit, avoiding a review of half-written files.

```text
Use your terminal name to pick one job. Do not commit.
api   Implement GET /users in services/api. An empty result must be a JSON array.
web   Build the users view in web. Show an empty state when the array is empty.
review   Read the API and client at HEAD with git show. Identify one failure case
         for each implementer. Label findings api and web. Do not edit files.
Implementers, stay in your directory. Run the affected tests and give the results.
```

```bash
pairmux --json tell api,web,review --file brief.md
# Once all three rows show delivered or sent
pairmux --json wait api,web,review --turn --all --timeout 30m
```

Read all three `results` entries, even on error. If `review` answered while `web` stopped
for permission and `api` is still working, the reply names `web` as `blocked`. Keep the
review, handle the prompt within your authority and resume `wait web --turn` after the
decision. The outer `next` also gives the wait for `api` alone. Never repeat the brief
to recover one missing answer.

Suppose the reviewer found a nil slice that serialises as `null` and a client that
keeps a stale row after refresh. Verify each finding, then give each implementer its
own follow-up and gather the new answers.

```bash
pairmux tell api "Review found a nil slice can encode as null. Return [] and test the response body."
pairmux tell web "Review found stale rows after refresh. Test a populated list followed by [] and fix it."
# Check both deliveries before waiting.
pairmux wait api,web --turn --all --timeout 30m
```

Check the changed files and test results before reporting back. On a version without
`--all`, send one `tell` per worker and collect the first answer with `wait api,web --turn`,
then follow `next` for the remaining worker.

The `api` worker can use its own shell terminal for tests. It includes the result in its
final message to `lead`. The lead can check the helper directly with `pairmux peek api/tests`.

```bash
# Inside api
pairmux new --name tests
pairmux run tests "go test ./..." --timeout 30s
```

If `web` has `hooks: none` or no `agent` field, `wait --turn` falls back to a screen unchanged
for two seconds. Check it, since a worker waiting for input can also be quiet. To adjust
the interval and see what changed, run the following inside `lead`.

```bash
pairmux wait web --stable 1500 --timeout 600s
pairmux peek web --diff
```

`peek --diff` (v1.8.0+) remembers what each caller last saw. An agent running inside a pairmux terminal is
told apart by that terminal automatically, so the lead's diffs of `web` are never consumed by
another agent peeking at `web`; agents outside pairmux terminals that share one use `--as`.

To have an agent run its sub-agents this way instead of its host's native sub-agents, ask it
explicitly; see [Sub-agent trees (opt-in)](./subagent-tree.md).
