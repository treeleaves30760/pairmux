// Package shape turns the raw terminal journal byte stream into clean,
// agent-readable text.
//
// raw.log is exactly what tmux pipe-pane captured off a pane: it is full of
// carriage-return overwrites (progress bars, spinners), ANSI/VT control
// sequences (colors, cursor moves, erases), OSC marks, and the echo of the
// command the caller typed. The functions here reduce that to the text a human
// would have read off the screen.
//
// The canonical entry point is Render, which composes the individual steps in
// the one order that is correct: CollapseCR (while the \r positions are still
// intact; it drops escape sequences first, since they occupy no column) ->
// StripANSI -> trailing-blank trim -> DropEchoedCommand -> leading-blank trim
// -> Truncate. The steps are exported individually so callers (peek/log) can
// compose subsets.
package shape

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// truncMarker is the single-line placeholder Truncate inserts between the head
// and tail blocks. A lone horizontal-ellipsis rune reads as an omission marker
// and cannot be confused with the "..." that appears in real program output.
const truncMarker = "…"

// stringPayloadCap bounds how far StripANSI scans for a string-sequence
// terminator (OSC, DCS, APC, SOS, PM). Past this an unterminated sequence is
// abandoned so a single malformed sequence cannot swallow the rest of the stream.
const stringPayloadCap = 4096

// promptSPRe matches zsh's PROMPT_SP partial-line trailer: an inverse '%'
// wrapped in SGR sequences, 8+ pad spaces to force a wrap, a CR, and optionally
// a " \r" tail. zsh emits it BEFORE precmd when the last command's output had
// no trailing newline, so it lands inside a run's output region. The 8-space
// floor keeps genuine progress overwrites like "47%   \r" out of its reach.
var promptSPRe = regexp.MustCompile(`(?:\x1b\[[0-9;]*m)*%(?:\x1b\[[0-9;]*m)*[ ]{8,}\r(?: \r)?`)

// CollapseCR resolves carriage-return overwrites the way a terminal would: a \r
// returns the cursor to column zero so later bytes overwrite earlier ones. It
// splits on LF, drops the run of \r that ends each LF-terminated line, then keeps
// only the content after the final remaining \r. A run of \r before LF is the
// line ending, not an overwrite: on a cooked tty a program that writes "\r\n"
// reaches the journal as "\r\r\n" (ONLCR adds a \r), and a terminal shows the
// line intact. Normalising only a single "\r\n" left "one\r" and lost the line.
//
// The model is last-segment-wins, not a cell-by-cell overwrite: "abcdef\rxy\n"
// gives "xy", where a terminal would show "xycdef". Redraws normally erase the
// line (ESC[K) or pad it, so a tail left from an earlier frame is noise. A final
// line with no LF that ends in \r is still cleared ("47%\r" gives ""): zsh's
// PROMPT_SP padding relies on that.
//
// A pre-pass rewrites each PROMPT_SP trailer (promptSPRe) to a single "\n":
// its visual meaning is "keep the partial content, continue on a fresh line",
// so `200<trailer>` becomes "200\n". Without this, the keep-after-final-\r rule
// below would wipe the whole partial line — the trailer ends in \r — and eat
// the output of any command that does not print a trailing newline. It runs
// first because the trailer is recognised by its SGR sequences.
//
// Escape sequences are then dropped (dropEscapes), before any \r is resolved:
// they occupy no column, so they are not content that a \r overwrites. ConPTY
// emits a cursor-show between the \r and \n of a line end when the screen
// scrolls; counted as content, "out\r\x1b[?25h\n" read as an overwrite of the
// whole line, and the run returned no output.
//
// Run this BEFORE StripANSI: StripANSI drops \r as a C0 control, so the overwrite
// information would be lost if the order were reversed.
func CollapseCR(b []byte) []byte {
	b = promptSPRe.ReplaceAll(b, []byte("\n"))
	b = dropEscapes(b)
	lines := bytes.Split(b, []byte("\n"))
	for i, line := range lines {
		if i < len(lines)-1 {
			line = bytes.TrimRight(line, "\r") // \r+\n is a line end, not an overwrite
		}
		lines[i] = line
		if idx := bytes.LastIndexByte(line, '\r'); idx >= 0 {
			lines[i] = line[idx+1:]
		}
	}
	return bytes.Join(lines, []byte("\n"))
}

// StripANSI removes terminal control sequences and stray control bytes, leaving
// printable text plus \n and \t. It removes:
//   - CSI sequences: ESC '[' , parameter/intermediate bytes (0x20-0x3f), a final
//     byte in 0x40-0x7e. Private-parameter forms like ESC[?2004h are covered
//     because '?' is a parameter byte.
//   - String sequences: OSC (ESC ']'), DCS (ESC 'P'), APC (ESC '_'), SOS
//     (ESC 'X'), PM (ESC '^'), each skipped up to a BEL (0x07) or ST (ESC '\').
//     BEL is standard only for OSC, but emitters vary, so both terminators are
//     accepted for all five. The payload is capped at stringPayloadCap bytes so
//     a malformed sequence cannot eat the stream. tmux's DCS passthrough
//     (ESC P tmux; ... ESC \) is skipped whole.
//   - Any other ESC + single byte (e.g. ESC c full reset).
//   - C0 control bytes other than \n and \t (this includes \r, which callers who
//     care about \r must resolve with CollapseCR first).
//   - core.SentinelBoundary, the invisible text the Windows sentinels print to
//     mark the end of a command's output; it is pairmux's, not the program's.
//
// Other bytes >= 0x80 pass through untouched so UTF-8 text is preserved.
// StripANSI only deletes; it never rewrites surviving bytes.
func StripANSI(b []byte) []byte {
	out := make([]byte, 0, len(b))
	n := len(b)
	i := 0
	for i < n {
		c := b[i]
		switch {
		case c == core.SentinelBoundary[0] && bytes.HasPrefix(b[i:], []byte(core.SentinelBoundary)):
			i += len(core.SentinelBoundary)
		case c == 0x1b: // ESC — start of an escape sequence
			if i+1 >= n {
				i++ // lone trailing ESC: drop it
				continue
			}
			switch b[i+1] {
			case '[': // CSI
				i = skipCSI(b, i)
			case ']', 'P', '_', 'X', '^': // OSC / DCS / APC / SOS / PM
				i = skipStringSeq(b, i)
			default: // ESC + single char
				i += 2
			}
		case c == '\n' || c == '\t':
			out = append(out, c)
			i++
		case c < 0x20:
			i++ // other C0 control (\r, BEL, ...): drop
		default:
			out = append(out, c)
			i++
		}
	}
	return out
}

// dropEscapes removes the escape sequences StripANSI recognises — CSI, the
// OSC/DCS/APC/SOS/PM strings, ESC plus a single byte — and keeps every other
// byte, \r and the other C0 controls included, for CollapseCR to resolve.
func dropEscapes(b []byte) []byte {
	if bytes.IndexByte(b, 0x1b) < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	n := len(b)
	i := 0
	for i < n {
		if b[i] != 0x1b {
			out = append(out, b[i])
			i++
			continue
		}
		if i+1 >= n {
			i++ // lone trailing ESC: drop it
			continue
		}
		switch b[i+1] {
		case '[':
			i = skipCSI(b, i)
		case ']', 'P', '_', 'X', '^':
			i = skipStringSeq(b, i)
		default:
			i += 2
		}
	}
	return out
}

// skipCSI returns the index just past a CSI sequence starting at i (b[i]=ESC,
// b[i+1]='['). If the sequence is malformed (no final byte, or an out-of-range
// byte before one), it abandons by skipping only the ESC so the '[' and any
// following bytes are reprocessed as literal text.
func skipCSI(b []byte, i int) int {
	n := len(b)
	j := i + 2
	for j < n {
		d := b[j]
		if d >= 0x40 && d <= 0x7e {
			return j + 1 // final byte consumed
		}
		if d >= 0x20 && d <= 0x3f {
			j++ // parameter / intermediate byte
			continue
		}
		break // invalid byte inside CSI: malformed
	}
	return i + 1 // abandon
}

// skipStringSeq returns the index just past a string sequence starting at i
// (b[i]=ESC, b[i+1] one of ']' 'P' '_' 'X' '^': OSC, DCS, APC, SOS, PM). It
// consumes through a BEL or ST terminator found within stringPayloadCap bytes.
// If none is found: an unterminated-but-short sequence at the end of the buffer
// is dropped whole (truncated capture), while a run past the cap is abandoned by
// skipping only the ESC so the stream is not swallowed.
func skipStringSeq(b []byte, i int) int {
	n := len(b)
	j := i + 2
	limit := i + 2 + stringPayloadCap
	if limit > n {
		limit = n
	}
	for j < limit {
		if b[j] == 0x07 { // BEL
			return j + 1
		}
		if b[j] == 0x1b && j+1 < n && b[j+1] == '\\' { // ST = ESC '\'
			return j + 2
		}
		j++
	}
	if limit == n {
		return n // unterminated at end of buffer: drop the truncated sequence
	}
	return i + 1 // ran past the cap with data still following: abandon
}

// StripBoundary removes every core.SentinelBoundary from already-rendered text,
// such as a screen capture, which StripANSI never sees.
func StripBoundary(s string) string {
	return strings.ReplaceAll(s, core.SentinelBoundary, "")
}

// maxEchoWrapLines caps how many leading lines a hard-wrapped command echo may
// span. At ~220 columns that admits commands over a thousand characters long.
const maxEchoWrapLines = 6

// DropEchoedCommand removes the echoed command line. If the first non-empty line
// ends with cmd (any prompt prefix is tolerated), that line — and any blank lines
// before it — are dropped. Terminals hard-wrap input longer than the pane width,
// so when the single-line match fails the first 2..maxEchoWrapLines consecutive
// non-blank lines are tried as one wrapped echo: joined raw (a terminal wrap
// inserts no bytes, so mid-token splits rejoin exactly) and joined with each line
// right-trimmed (tmux may pad captured lines with trailing spaces). If a join
// ends with cmd, all its lines plus the leading blanks are dropped. If nothing
// matches, the text is returned unchanged. An empty cmd is a no-op.
func DropEchoedCommand(text, cmd string) string {
	cmd = strings.TrimRight(cmd, " \t") // as the lines it is compared with
	if cmd == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++ // leading blank lines are dropped together with a matched echo
	}
	if i == len(lines) {
		return text // all blank
	}
	if strings.HasSuffix(strings.TrimRight(lines[i], " \t"), cmd) {
		return strings.Join(lines[i+1:], "\n")
	}
	for k := 2; k <= maxEchoWrapLines && i+k <= len(lines); k++ {
		last := lines[i+k-1]
		if strings.TrimSpace(last) == "" {
			break // wrapped echo lines are consecutive; a blank ends the run
		}
		// A genuine wrap means cmd itself spans lines, so cmd must be longer
		// than the content of the candidate's last line. This rejects accidental
		// suffix matches produced by joining unrelated short output lines.
		if len(cmd) <= len(strings.TrimRight(last, " \t")) {
			continue
		}
		if wrapJoinEndsWith(lines[i:i+k], cmd) {
			return strings.Join(lines[i+k:], "\n")
		}
	}
	return text
}

// IsRedrawnEcho reports whether line, the first with text, is what is left of the
// echo of cmd. A line editor that wraps by itself (bash's) goes back with \r
// instead of a newline, and CollapseCR then leaves the last part alone. redrawn
// says that there was such a \r (Stream.Redrawn): without one, a line that reads
// like the end of the command is its output, as with echo sentence.
func IsRedrawnEcho(line, cmd string, redrawn bool) bool {
	tail := strings.TrimRight(line, " \t")
	return redrawn && tail != "" && strings.HasSuffix(strings.TrimRight(cmd, " \t"), tail)
}

// outputStartRe is the mark a shell writes between the command line and its output.
var outputStartRe = regexp.MustCompile("\x1b\\]133;C[^\x07\x1b]*(?:\x07|\x1b\\\\)")

// echoTail is how many characters of the end of a command tell its echo.
const echoTail = 8

// afterEcho returns where the output of cmd begins in raw as the shell's mark says,
// or 0. The text before the mark has to end as cmd does: in a shell that writes no
// marks, the first one is a program's, and what precedes it is output. Spaces do
// not count. A line editor puts some where a wide character does not fit.
func afterEcho(raw []byte, cmd string) int {
	at := outputStartRe.FindIndex(raw)
	if cmd == "" || at == nil {
		return 0
	}
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), "") }
	shown, want := squeeze(strings.Join(splitShaped(raw[:at[0]]), " ")), squeeze(cmd)
	tail := []rune(want)
	tail = tail[max(0, len(tail)-echoTail):]
	if strings.HasSuffix(shown, string(tail)) || strings.HasSuffix(want, shown) {
		return at[1]
	}
	return 0
}

// dropEcho is DropEchoedCommand that also knows a redrawn echo.
func dropEcho(text, cmd string, redrawn bool) string {
	body := strings.TrimLeft(text, " \t\n")
	if line, rest, _ := strings.Cut(body, "\n"); IsRedrawnEcho(line, strings.TrimLeft(cmd, " \t"), redrawn) {
		return rest
	}
	return DropEchoedCommand(text, cmd)
}

// wrapJoinEndsWith reports whether the candidate wrapped-echo lines end with cmd
// under either join a wrap can produce: raw concatenation, or concatenation with
// each line right-trimmed of the padding tmux may add.
func wrapJoinEndsWith(seg []string, cmd string) bool {
	if strings.HasSuffix(strings.TrimRight(strings.Join(seg, ""), " \t"), cmd) {
		return true
	}
	trimmed := make([]string, len(seg))
	for i, l := range seg {
		trimmed[i] = strings.TrimRight(l, " \t")
	}
	return strings.HasSuffix(strings.Join(trimmed, ""), cmd)
}

// Truncate keeps the first head and last tail lines when the text has more than
// head+tail lines, joining the two blocks with a lone ellipsis marker line, and
// reports how many lines were omitted. If the text fits within head+tail lines it
// is returned unchanged with a zero count. Negative head/tail are treated as 0.
func Truncate(text string, head, tail int) (string, int) {
	if head < 0 {
		head = 0
	}
	if tail < 0 {
		tail = 0
	}
	lines := strings.Split(text, "\n")
	n := len(lines)
	if n <= head+tail {
		return text, 0
	}
	omitted := n - head - tail
	kept := make([]string, 0, head+1+tail)
	kept = append(kept, lines[:head]...)
	kept = append(kept, truncMarker)
	kept = append(kept, lines[n-tail:]...)
	return strings.Join(kept, "\n"), omitted
}

// Render is the full pipeline: CollapseCR -> StripANSI -> trailing-blank trim ->
// DropEchoedCommand -> leading-blank trim -> Truncate. It returns the cleaned
// text and the number of lines Truncate omitted (0 when nothing was truncated).
//
// CollapseCR drops escape sequences before it resolves \r, because a sequence
// between a \r and its \n (ConPTY's cursor-show at a scroll) is not content and
// must not turn a line end into an overwrite; StripANSI then removes the
// remaining control bytes.
//
// The leading trim runs AFTER DropEchoedCommand: dropping the echoed command
// line can expose blank echo artifacts (zsh hooks mode emits one between the
// command line and its output) that would otherwise survive as a leading "\n".
// It lives here, not in DropEchoedCommand, so peek/log composing subsets keep
// that function's contract unchanged.
func Render(raw []byte, cmd string, head, tail int) (string, int) {
	if at := afterEcho(raw, cmd); at > 0 {
		raw, cmd = raw[at:], ""
	}
	b := CollapseCR(raw)
	b = StripANSI(b)
	text := trimTrailingBlankLines(string(b))
	var s Stream
	s.Add(raw)
	text = dropEcho(text, cmd, s.Redrawn())
	text = trimLeadingBlankLines(text)
	return Truncate(text, head, tail)
}

// trimLeadingBlankLines removes leading lines that are empty or whitespace-only.
func trimLeadingBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	return strings.Join(lines[start:], "\n")
}

// trimTrailingBlankLines removes trailing lines that are empty or whitespace-only,
// including the empty final element a trailing newline produces.
func trimTrailingBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[:end], "\n")
}
