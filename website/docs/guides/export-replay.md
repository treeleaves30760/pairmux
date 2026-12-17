---
title: Export and replay a session
description: "Turn a pairmux terminal's journal into an asciinema .cast or one self-contained HTML replay, with best-effort redaction of secrets, home directory, user and host names."
---

# Export and replay a session

:::note v1.8.0+
`pairmux export` and the `raw.timing` sidecar are new in v1.8.0.
:::

Every pairmux terminal keeps a journal that outlives `kill`: the bytes the terminal printed
(`raw.log`), the commands, notes and sends pairmux recorded (`index.jsonl`), and `meta.json`.
`pairmux export` turns that journal into something a person can watch: for a post-mortem, an audit
of what an agent did, or a demo.

```bash
pairmux export build --html            # build-20261201-091500.html in the current directory
pairmux export build --cast -o run.cast
pairmux export worker/tests --html --cmd 7
pairmux export build --cast -o - | asciinema play -
```

`export` is a human command. It is not offered as an MCP tool: sending a transcript off the machine
is a decision for the person who owns it.

## The two formats

**`--cast`** writes [asciicast v2](https://docs.asciinema.org/manual/asciicast/v2/): a header line
(`width`, `height`, `timestamp`, `env.TERM`, `title`) and one `[time, code, data]` event per line.
Output events (`"o"`) are always whole: no event ends inside a UTF-8 character or an escape
sequence. Commands, notes and input sends become markers (`"m"`). A pane resize recorded by the
built-in backend becomes a resize event (`"r"`). Play it with `asciinema play` or embed it with
asciinema-player.

**`--html`** writes one HTML file with everything inside it: page, styles, player script and
data. It loads nothing (its Content-Security-Policy is `default-src 'none'`), so it works offline
and from `file://`. pairmux renders the screen itself, with its own terminal emulator, into
keyframes: each frame lists only the rows that changed, by reference to a table of distinct rows.
The player has play/pause, a scrubber with marker ticks, speed (0.5x to 16x), and a list of
commands (with exit code and duration), notes and sends that seek when clicked. It follows the
system's light or dark theme. Keys: Space play/pause, Left/Right 5 s, Home/End, N/P next or previous
marker, +/- speed. Add `#t=SECONDS` to the address to open at a moment. Colours, bold, italic,
underline, reverse and dim are shown; the scrollback is not (each frame is the visible screen).

The HTML file is limited to 64 MB by default (`--max-size`); a larger replay fails and names the
ways to make it smaller: `--cmd`/`--range`, a higher limit, or `--cast`.

On macOS and Linux files are created with mode 0600 (on Windows they inherit the directory's
access list), and an existing file is never replaced without `--force`. With
`--force` the new file is written beside it and renamed over it, so a failed export leaves the old
one intact.

## Choosing what to export

| flag | exports |
|---|---|
| (none) | the whole journal |
| `--cmd N` | command N, as numbered by `pairmux log --cmd` |
| `--range A:B` | commands A through B; `A:end` runs to the end of the journal |
| `--prev` | the archived journal `<name>.prev`, left when a dead terminal's name was reused |

Commands and sends recorded with a position in the journal belong to the range that position is
in; a command starting exactly where the range ends belongs to the next one. Notes, and sends
recorded before sends had a position, are placed by time: they belong to the range when they
happened at or after the start of its first command (from the start of the journal when the range
does) and before the next command after the range was sent (no limit when the range runs to the end
or no command follows). So a note left after a command finished travels with that command, and a
closing note left after the last output is in a whole-journal export.

Dead and killed terminals export like live ones, and terminals in other layers are named by path
(`worker/tests`). The journal is streamed in one pass, never loaded whole.

## Timing: what is real and what is estimated

`raw.log` has no timestamps: neither backend stamps the chunks it appends. What a journal does have:

- the times of the events in `index.jsonl`: when each command was sent (with `raw.log`'s size at
  that moment), when its end was recorded, when input was sent (since this release), when the
  terminal was created;
- the time `raw.log` was last written.

On the **built-in backend**, pairmux owns the write path and now also keeps `raw.timing` beside
`raw.log`: the time of each chunk, coalesced to about one record per 10 ms, and pane resizes. An
export over it reports `timing: recorded`. The sidecar is kept for every built-in terminal, so it is
capped at 32 MiB: a record is at most about 27 bytes and there are at most about 200 a second, so a
program redrawing a spinner at 100 Hz all day would write about 230 MB; 32 MiB is some 1.7 hours of
the worst case and months of an ordinary shell. Past the cap pairmux stops recording and the rest
of the journal is reconstructed (`timing: mixed`). The recorder holds its newest record for up to
10 ms before writing it, so an export taken right after the last output can find a few bytes past
the last record; they count as recorded when `raw.log` was last written within that window after
it (they cannot be from anything else), and as reconstructed when the sidecar was capped or
`raw.log` was written later than that. An export covers `raw.log` as it was when the export
started, even if the terminal keeps printing. The sidecar moves, is archived and is pruned
together with its `raw.log`; one that claims more bytes than `raw.log` holds is ignored.

On **tmux**, `raw.log` is written by `pipe-pane 'cat >> raw.log'`, which pairmux never sees, so there
is no `raw.timing`. The same holds for journals written before this release. Their exports report
`timing: reconstructed`: the event times are real, and the output between two events is placed at
the start of the gap, spread over at most 2 seconds. This matches the common case (a command prints
soon after it is sent, then the terminal waits for the next one). It is wrong for output that came
slowly, such as a dev server logging for an hour, which is compressed into the start of its gap. A
journal partly covered by `raw.timing` reports `timing: mixed`.

Markers (commands, sends, notes) are placed at their own time on the same clock as the output, so
capping a pause moves them together. A marker with a position in the journal is kept between the
output before that position and the output after it: a command's marker comes with its echo, and a
send's marker comes after the prompt and at or before the response. With reconstructed timing a
piece of output is shown at the estimated time of its first byte, so a command's echo and its marker
appear together. Notes and sends after the last output extend the replay.

Approval requests, `authorization` records and the later decision notes are separate markers
in both formats. The authorization records the time of approval, denial or withdrawal before
the request is cleared. It does not establish that input reached the terminal. These markers
use their own timestamps, and export redacts their text like a command line. Journal event types a version of export does not know are skipped.

Either way, `--idle-limit` (default `2s`) caps every pause of the replay so a 40-minute session
plays in minutes; `--idle-limit 0` keeps the gaps as they were.

Command durations shown in the HTML command list come from the journal's timestamps. A command that
timed out and was settled by a later `run` shows the later time.

The pane size is not recorded on tmux either. The replay uses the built-in backend's recorded size,
else the live pane's size, else 220x50 (the size both backends create); `--size COLSxROWS` overrides
it.

### Windows: what a built-in journal holds

On Windows the built-in backend runs programs under ConPTY, and its `raw.log` holds what ConPTY
sent, not what the program wrote. ConPTY renders the console's screen into a stream of its own:
it repaints rows, positions text with cursor moves instead of writing spaces, and may reorder a
sequence it passes through ahead of the text it arrived with. A replay shows the screen correctly,
but the byte stream, and so a cast's events, are ConPTY's repaints rather than the program's own
output. Redaction treats cursor moves as spaces between words for this reason; a secret ConPTY
repaints only in part (one changed cell) can escape the rules (see below).

## Redaction

An export is meant to leave the machine, so it is redacted by default. Redaction is **best effort**.
It reduces what an export reveals; it does not make one safe to share, and pairmux never says it
does. Review the file before you share it. Every export ends with that reminder and the count of
matches each rule masked:

```text
exported  terminal=build
  file      /home/me/build-20261201-091500.html (html, 61640 bytes)
  replay    6.957s, timing reconstructed
  frames    79
  journal   bytes 0-25701, 6 marker(s)
  masked    139 (github-token 2, identity-host 8, identity-user 129)
  dropped   21 escape sequence(s)/string(s)
next:
  redaction is best-effort: review /home/me/build-20261201-091500.html before sharing it
```

### How it works

Masking happens on the text a viewer reads, not on raw bytes. Escape sequences are taken out of the
text before the rules run, so a secret coloured in the middle (`ghp_ab\e[1mcd…`) or written in two
separate chunks still matches. The text is read twice: once with control characters ignored (so
text a program rewrites in place reads as one run), and once with a carriage return as a line break
and other controls as spaces (so `s\bsk-…`, the way zsh echoes a keystroke, still starts a word).
Masks from both are combined.

A line of that text ends where the screen's line does, not only at a newline. Export follows the
cursor with pairmux's own terminal emulator, and a cursor move to another row, a jump of more than
three columns along the row, or a cleared screen ends the line just as a newline does. So "the rest
of the line" after `Password:` is what is on that row next to the prompt: rows a program paints
afterwards (another tmux pane, a status bar) are not masked because of it. The secret-prompt rule
also opens an answer field on the prompt's row, from the column after the prompt. Text drawn
there later is masked wherever its bytes are in the stream, so an answer a program echoes after
moving the cursor elsewhere and back, or a password field a TUI redraws on every key, stays masked.
The field ends when its row is left by a line feed, redrawn from before the field, or the screen
is cleared or switched; text drawn further right on the same row (a pane beside it) is outside
it.

Each masked character becomes as many fill characters as it was cells wide: `*` for secrets, `#`
for identity. The layout of the replay is unchanged. The same redacted stream feeds both formats,
and command lines and notes, which are content too, pass through the same rules.

These are always removed, even with `--no-redact`, because they draw nothing and can carry content
or act on a viewer's terminal: OSC strings (window titles, which often hold `user@host:path`,
hyperlink targets, clipboard writes), DCS, SOS, PM and APC strings, device queries and reports, and
kitty keyboard mode changes. Bytes that are not UTF-8 become U+FFFD.

### What is masked

| rule | masks |
|---|---|
| `secret-prompt` | the rest of the prompt's row, and later text drawn in the answer field on that row, after a password-style prompt (`Password:`, `Enter API token:`, `密碼：`…, the wording pairmux uses to detect secret prompts, plus `PAIRMUX_SECRET_PROMPT_RE`): what a human or agent typed into a prompt that echoes |
| `pem-private-key` | `-----BEGIN … PRIVATE KEY-----` through its END line |
| `aws-access-key` | `AKIA…`, `ASIA…` key IDs |
| `github-token` | `ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_`, `github_pat_` and what follows, at any length |
| `gitlab-token`, `sk-key`, `slack-token`, `google-api-key`, `stripe-key`, `npm-token` | `glpat-…`, `sk-…` (OpenAI, Anthropic), `xox?-…`, `AIza…`, `sk_live_…`, `npm_…` |
| `jwt` | `eyJ….eyJ….…` |
| `authorization`, `bearer` | the credential in `Authorization: Bearer …` / `Basic …` and after `Bearer` |
| `url-credentials` | the `user:password@` part of a URL |
| `assignment` | the value in `password=…`, `api_key: …`, `DB_SECRET=…`, `client_secret: "…"` |
| `flag-secret` | the value after `--password`, `--token`, `--api-key` and similar |
| `redact#N` | matches of your own `--redact RE` (repeatable; RE2; group 1 if the pattern has one) |
| `identity-home`, `identity-user`, `identity-host` | your home directory, user name and host name (as whole words), on by default; `--keep-identity` turns them off |

Identity masking is on by default because prompts and paths put the user name and host name on
almost every screen. A user or host name shorter than three characters, or `localhost`, is not
masked as a word: it would match too much. The identity masked is the one of the machine running
`export`, which is normally the machine the session ran on.

`--no-redact` turns masking off. It has to be asked for explicitly.

### What redaction does not catch

- **Secrets of no known shape**: a database password printed on its own, a session cookie, a
  private hostname, customer data. Use `--redact` for patterns you know about.
- **Answers to prompts that echo but are not worded like a password prompt** ("Widget:"), unless
  `PAIRMUX_SECRET_PROMPT_RE` or `--redact` covers them. Answers to getpass-style prompts (echo off)
  never reach `raw.log`, so there is nothing to mask.
- **What a human typed while attached.** The journal does not record handoffs or attach sessions;
  only what the terminal echoed is in `raw.log`, and it is redacted like everything else.
- **Partial repaints on Windows**: ConPTY rewriting only the changed cells of a row that holds a
  secret.
- **Text drawn out of order**: a full-screen program that writes a secret's characters at separate
  cursor positions, or redraws only part of it. Rules see text in the order it was written.
- **Partial tokens of fixed-length shapes** (`AKIA…`, `sk-…`, JWTs) that a shell redraws keystroke
  by keystroke: a prefix shorter than the rule's minimum length is left as it was.
- **A secret split by a line break** (wrapped by the program itself), except PEM blocks.
- **Encoded or transformed secrets**: base64 of a token, a token in a QR code or box drawing.
- **Identity in other forms**: an abbreviated path (`~/…` is fine; `/U/m/…` is not), a full name,
  an email address, another machine's names, an IP address.
- **An answer drawn on another row** than its prompt (a field below its label), or more than three
  columns away from the prompt or from what was already typed.
- **Secrets longer than about 16 KB of text**, or held back by more than 1 MB of escape sequences,
  may be cut where the streaming window commits.

### What redaction masks that it need not

- **Command lines and output that contain prompt or assignment wording** (`printf 'Password: …'`,
  `token: …` in JSON or YAML): the rest of that row is masked.
- **Text later drawn right after a prompt on its row**, while the answer field is open: a form
  whose `Password:` label stays on screen masks whatever the program redraws next to it.
- **Identity words inside ordinary output**: a user or host name that is also a common word.

The cursor is followed on the size the export starts with; a pane resized during the recording can
put a field on the wrong row until the screen is redrawn.

## Formats at a glance

On a real 25.7 KB session (six commands: `git log`, `go test -v`, `ls -la`, `top -l 1` and others,
on tmux), the cast was 34 KB (353 events) and the HTML page 62 KB (79 frames, about 12 KB of it the
player); the page compresses to 20 KB.
