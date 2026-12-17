# Driving other agents: turns, layers, paths, scope and report

Read this when you start other coding agents (Claude Code, Codex, Gemini CLI, OpenCode, …) in
pairmux terminals, when you were started in one yourself, or when a reply says `E_SCOPE`.

## The model

Every pairmux terminal gets a layer of its own **one level down**. Whatever an agent inside it opens
with plain `pairmux new` lands there, so agents form a tree:

```text
human (no scope) ── layer L0: lead
                    lead's layer L1: api, web
                    api's layer L2: tests
```

- **You drive your own layer and everything below it.** From `lead`: `api`, `web`, `api/tests`.
- **Nothing below can drive anything above or beside it.** `api` cannot address `lead`, `web`, or
  layer L0. Such a call fails with `E_SCOPE`; that is the design, not a bug to work around.
- **The top belongs to the human.** If you run in the human's own terminal (no `PAIRMUX_SCOPE`), you
  are the top: nothing else may drive you, and you may drive the whole tree.
- **`report` is the only upward command.** It leaves a note on your own row in your owner's layer.
  When your owner asks a question, the CLI can return your final message automatically.

Check where you stand: inside a pairmux terminal `PAIRMUX_NAME` is your own name,
`PAIRMUX_SCOPE` the highest layer you may address, and `PAIRMUX_OWNER_SOCKET` where `report` writes.
Never unset or rewrite `PAIRMUX_SCOPE`, `PAIRMUX_SOCKET` or `--socket` to escape your scope.

## Starting sub-agents (coordinator side)

v1.12.0+. Start each worker in the directory it owns. Inspect `agent.hooks` in the `new`
reply and check the screen before giving it work.

```bash
pairmux --json new --name api --size 160x200 --cwd ./services/api -- codex
pairmux --json new --name web --size 160x200 --cwd ./web -- claude
pairmux peek api --screen
pairmux peek web --screen
pairmux ask api "Which tests cover GET /users? Give file names and missing cases."
```

- `ask` sends the task and waits for one turn. With active hooks, read the worker's final
  message in `output`. The first message asks it to start with `DONE`, `BLOCKED` or `QUESTION`.
  Check the evidence even if it says `DONE`. Use `--file brief.md` for a longer task.
- An agent CLI is a **program terminal**. Use `ask`, `tell`, `peek` and `wait --turn`.
  `run` and `wait --done` are for shells. Reserve `send` for keys and dialog answers.
- Claude Code 2.1.76 or newer loads its turn hooks from a plugin in the terminal's state
  directory through `--plugin-dir`. The worker keeps the original `--settings` path, so it
  can read the host's changes when a session restarts.
- Hosts that start workers with `--bare` can opt in with `--agent-hooks`. In that mode
  pairmux only adds flags and leaves the host's arguments, the files they name and the
  environment untouched. A bare agy worker with its own `--settings` gets no hooks.
- Confirm the intended model and a ready input box. Answer a trust dialog only when authorised.
  Hand credentials and login prompts to the human (`wait <name> --human --notify`).
- **Give an agent CLI a tall screen** (`--size 160x200`; v1.11.0+ on tmux, v1.9.0+ on the built-in
  backend — an older tmux CLI refuses it with `E_BAD_ARGS`: drop it). Agent UIs (Claude Code, Codex,
  Gemini CLI, OpenCode, agy, …) run on the alternate screen with no scrollback: what scrolls off is
  gone from `peek --screen`. At 200 rows the recent exchange fits, and `peek <name> --screen` shows it
  whole; the empty rows above the pinned input box fold into one `… N blank rows …` line. The size
  stays while nobody is attached; a human who attaches gets their own terminal's size, and the
  terminal returns to 160x200 when they leave.
- **Older screen content.** Use `pairmux send <name> --key WheelUp` (repeat it or use
  `--key PPage` if the program has no mouse reporting — the reply says so), then `peek <name> --screen`
  again. `--key WheelDown`/`NPage` or typing brings it back to the bottom. `peek --screen`'s `next`
  repeats this whenever a program on the alternate screen is shown.

## Waiting on workers

Give independent tasks to workers in the same layer with `tell`, then collect the first answer.

```bash
pairmux tell api "Add tests for the missing GET /users cases. Run them and give the results."
pairmux tell web "Check how the users view handles an empty list. List affected files."
pairmux wait api,web --turn --timeout 30m
```

To collect both replies together, use `pairmux wait api,web --turn --all --timeout 30m`.
For the same question, `pairmux ask api,web "Which edge cases are missing?"` does both
steps. A longer brief can assign roles by terminal name.

```bash
# brief.md assigns api and web separate files and asks review to inspect HEAD read-only.
pairmux tell api,web,review --file brief.md
# Once all three messages have been submitted
pairmux wait api,web,review --turn --all --timeout 30m
# After checking the reviewer's findings, pass each to its owner.
pairmux tell api "A nil slice may encode as null. Test for [] and fix the response."
pairmux tell web "Refresh can leave stale rows. Test a populated list followed by []."
pairmux wait api,web --turn --all --timeout 30m
```

Read every `results` entry even on error. On `gathered`, verify each answer. A prompt,
failed turn or dead worker ends the gather immediately and `terminal` says which one.
Keep completed entries and use `next` to re-wait only on `waiting` rows, also on timeout.
For a CLI without `--all`, use the first-answer form above and drop each answer as it arrives.

- Check each delivery. `delivered` confirms a turn. `sent` means pairmux pressed Enter
  without confirmation. On `pasted` pairmux withheld Enter. Inspect `peek NAME --screen`.
- In a first-answer wait, `terminal` names the worker. On `turn-end` read `output`. On `turn-failed` inspect the error.
  Follow `next` to wait for the others. Waiting again on the same name repeats the answer
  until the next input or the agent's next turn. On `timeout` inspect the pane, then resume the
  wait without resending.
- On `blocked` inspect the actual decision with `peek NAME --screen`. Hand it to the human if
  needed. After the decision, resume `wait NAME --turn`. Codex with native hooks reports
  refusal or Esc as `turn-failed`. With `notify` alone, check its screen for prompts on timeout.
  Never use `--steer` to dismiss a permission prompt blindly.
- For a result a worker pushes up unasked with `pairmux report "…"`, use
  `pairmux wait api,web --note`. For changes anywhere in the fleet use `events --tree --wait`.
  Add `--status awaiting-input,dead` to focus on terminal prompts and exits.

```bash
pairmux events --tree --wait --status awaiting-input,dead --timeout 30m
# changed  api/tests  running → awaiting-input  →  next: pairmux peek api/tests
```

Without `--status` the first change of any kind returns (a worker starting or finishing a command
too); `--max N` collects N changes; on `timeout` repeat it with the longer deadline from `next`. Over
MCP it is the `pairmux_events` tool. Omit the status filter to catch agent state changes too.

**Without hooks.** With `agent.hooks` set to `none` or no `agent` field, `wait --turn` falls back to two
seconds of screen stability. A paused tool can look idle. Inspect the result with `peek --diff`,
or choose your own settling interval (v1.8.0+).

```bash
pairmux wait web --stable 1500 --timeout 600s   # a spinner/timer keeps it waiting: still working
pairmux peek web --diff                         # first call: full screen; later: changed rows only
```

Mask rows that change while the worker is idle (`--ignore-rows -1`, `--ignore '[0-9]+'`) or `--stable`
never fires. Check the answer on screen. Diffs are per caller, so another agent's `peek --diff`
does not consume yours. Agents outside pairmux terminals that share one pass distinct `--as ID`.
See [interactive.md](interactive.md#driving-another-agents-ui).

A worker's command can be held by the human's approval policy: its pane then shows the worker blocked
on `wait --human`, and `ls --tree` flags the row with `approval`. You cannot approve it (`E_HUMAN_ONLY`):
tell the human, or wait. Do not run the held command yourself.

Use `ls --tree` for the fleet's state at a glance (`awaiting-input` rows need attention). A worker
stuck at `awaiting-input` on a non-secret confirmation may be answered once with `send`; a secret or
judgment call goes to the human.

## Reaching deeper terminals by path

Address any descendant by path from where you stand; replies and their `next` commands keep the path:

```bash
pairmux ls --tree                         # rows carry "path": "api/tests"
pairmux peek api/tests
pairmux run api/tests "go test ./..." --timeout 30s    # only if api/tests is a shell terminal
pairmux new --name api/lint --cmd "npm run lint -- --watch"
pairmux kill api/tests
```

Prefer telling the owning worker over reaching past it: a worker does not know you typed into its
helper. Reach down directly to read (`peek`, `log`, `ls --tree`) or in an emergency (a runaway
process), then tell the worker with `pairmux note api "..."`. One `wait` can name several terminals
of a single layer only (`wait api/tests,api/lint`).

## Being a worker (inside a pairmux terminal)

```bash
pairmux new --name tests                  # your own helper terminals: your layer
pairmux run tests "pytest -q" --timeout 30s
# Push an early finding if the parent needs it before your final answer.
pairmux report "The fixtures lack an empty list. I am adding one in tests/users.py."
```

- Answer the task in your final message. Give the outcome, the checks you ran and any open
  question. Use `report` for a separate update your owner should see while the turn is running.
  Never put secrets in it.
- You cannot attach, note, send or kill anything above you. If you need the coordinator's
  decision, end your turn with `QUESTION`. For a human decision, use a human handoff on
  your own terminal's prompt.

## Ending work

- `kill <name>` ends a worker **and every layer below it** (its sub-agents too); journals are kept.
  Killing an agent mid-turn loses its unsaved work — confirm the user wants it.
- `prune` reclaims retained journals of dead terminals, including layers they used to drive.
- Humans manage the tree interactively with `pairmux ls` / `pairmux tui` (attach, create, kill,
  delete stale, note, send, read history). It is a human interface: do not launch it yourself.

## E_SCOPE

`endpoint "X" is outside this terminal's scope "Y"` — you addressed a layer above or beside yours
(a `--socket` copied from a hint, log, or instructions; or `PAIRMUX_SOCKET` changed). Run
`pairmux ls --tree` to see what you may drive, and `pairmux report "..."` to ask your owner for
anything outside it.

---

## Opt-in: pairmux in place of native sub-agents

**Not the default.** Keep using your host's own sub-agent mechanism (Claude Code's Task/Agent tool,
Codex's sub-agents, …) as usual. Switch to this recipe only when the user explicitly asks for it,
e.g. "use pairmux to build a hierarchy of sub-agents", "manage sub-agents hierarchically with
pairmux", or 「使用 pairmux 來構建階層式的管理 Subagents」. Do not suggest it unprompted.

Why users ask for it: native sub-agents are usually one level deep (a sub-agent cannot start its
own). Here every node is a full agent CLI in its own terminal, so any node can open the next layer —
a tree of arbitrary depth. The human can `attach` to any node and take over. The parent collects
each final answer with `ask` or `wait --turn`. Only `report` can initiate a message upward, and
control flows only down (`E_SCOPE` above or beside).

### Parent loop

Replace `<model-id>` with a model the user chose for that worker.

```bash
# 1. Use separate directories and tall screens. Drop --size if an older CLI refuses it.
pairmux new --name api --cwd ./services/api --size 160x200 --cmd "claude --model <model-id>"
pairmux new --name web --cwd ./web --size 160x200 --cmd "codex --model <model-id>"
# 2. Check each banner, model and input box.
pairmux peek api --screen
pairmux peek web --screen
# 3. Say whether the child may delegate further.
pairmux tell api "Implement GET /users. You may ask a pairmux child to test it. Verify its results."
pairmux tell web "Add the users view and test the empty state. Change only files under web."
# 4. Check both delivery statuses and wait for the first result.
pairmux wait api,web --turn --timeout 30m
# 5. If api answered first, check its evidence and wait for web.
pairmux wait web --turn --timeout 30m
# 6. Once api and all its helpers are finished, close its subtree.
pairmux kill api
```

- **A child whose CLI reports no turns** (`agent.hooks` is `none`, or pairmux does not know the CLI:
  Gemini CLI, OpenCode, …): `wait --turn` only sees its screen settle. Put the report in its task —
  "when done run `pairmux report "<outcome; evidence; next step>"` and stop" — and collect it with
  `pairmux wait api,web --note --timeout 1800s`. A child may also `report` unasked, mid-turn.
- For fleet changes at any depth, use `pairmux events --tree --wait --timeout 30m`.
- A permission or trust prompt may appear as `blocked` or `awaiting-input`. Answer only within
  the user's authorisation. Otherwise hand it to the human (`wait <name> --human --notify`).
- Give each child a distinct `--cwd` or file set so siblings do not edit the same files.
- Kill a child only after checking that it finished or with the user's consent. Mid-turn work is lost.

### Grandchildren

The child does the same from inside its pane; its plain `pairmux new` lands one layer down. You see
the whole tree and can read any node by path, but leave driving to its owner:

```bash
# inside api's terminal
pairmux new --name tests --size 160x200 --cmd "claude --model <model-id>"
pairmux peek tests --screen
pairmux ask tests "Test GET /users. Give the exact command and any failing case." --timeout 30m
# Check the result and include the evidence in api's own final answer.

# at the top
pairmux ls --tree                          # api, api/tests, web …
pairmux peek api/tests
```

### Environment hygiene

A child inherits its creator's environment. Proxies and wrappers (e.g. `alc`) export
`ANTHROPIC_BASE_URL`, `ANTHROPIC_MODEL`, and similar, so a child may silently run another model or
endpoint. Always pass the model explicitly, clear variables you do not intend in `--cmd` (POSIX:
`--cmd "env -u ANTHROPIC_BASE_URL -u ANTHROPIC_MODEL claude --model <model-id>"`), and verify: ask the
child to state its model, or check names (never secret values) in a plain shell terminal of the
same layer:

```bash
pairmux new --name envcheck
pairmux run envcheck "env | cut -d= -f1 | grep '^ANTHROPIC_'; printenv ANTHROPIC_BASE_URL" --timeout 10s
pairmux kill envcheck
```

Unexpected names there, with pairmux 1.5.1 or older on tmux: see
[troubleshooting.md](troubleshooting.md#a-child-agent-runs-the-wrong-model-or-endpoint).
