package shape

import (
	"bytes"
	"io"
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// whole is the in-memory pipeline Lines must agree with.
func whole(raw, cmd string) string {
	if at := afterEcho([]byte(raw), cmd); at > 0 {
		raw, cmd = raw[at:], ""
	}
	var s Stream
	s.Add([]byte(raw))
	return dropEcho(trimTrailingBlankLines(string(StripANSI(CollapseCR([]byte(raw))))), cmd, s.Redrawn())
}

func streamPieces() []string {
	return []string{
		"step 100 loss=0.5", "\n", "\n", "\r\n", "\r\r\n", "\r", "\r", " ", "        ", "%", "\t",
		"\r 47%|█████     | 47/100 [00:10<00:12,  4.5it/s]", "downloading 12%          \r",
		"\x1b[7m%\x1b[27m\x1b[1m\x1b[0m" + strings.Repeat(" ", 30) + "\r \r",
		"\x1b[32m", "\x1b[0m", "\x1b[K", "\x1b[?25h", "\x1b[2", "\x1b", "\x1b]0;a title\x07",
		"\x1b]133;C\x07", "\x1b]133;D;0\x1b\\", "\x1b]8;;http://x", "\x1bPtmux;q\x1b\\", "\x1bc", "\x07",
		core.SentinelBoundary, "\u200b", "$ python train.py", "python tra", "in.py", "   \n",
		" 47% \r", "47%          \r", "eta 5m ", "\x1b%", "\x1b]0;a title cut short",
	}
}

// longPieces are runs about as long as a string sequence may be before it is
// given up, which decides what the text after an unterminated one is.
func longPieces() []string {
	return []string{strings.Repeat("y", stringPayloadCap-20), strings.Repeat("line\r\n", 300), strings.Repeat("z", 30)}
}

func randomOutput(rng *rand.Rand, pieces []string, n int) string {
	var sb strings.Builder
	long := rng.Intn(20) == 0
	for range rng.Intn(n) {
		if long && rng.Intn(4) == 0 {
			sb.WriteString(longPieces()[rng.Intn(3)])
		}
		sb.WriteString(pieces[rng.Intn(len(pieces))])
	}
	return sb.String()
}

func TestStreamAgreesWithTheWholeOutput(t *testing.T) {
	pieces := streamPieces()
	rng := rand.New(rand.NewSource(7))
	for round := range 15000 {
		raw := randomOutput(rng, pieces, 25)
		if promptSPInString(raw) {
			continue
		}
		want := string(StripANSI(CollapseCR([]byte(raw))))
		var s Stream
		var got []string
		for rest := []byte(raw); len(rest) > 0; {
			n := 1 + rng.Intn(len(rest))
			got = append(got, s.Add(rest[:n])...)
			rest = rest[n:]
		}
		if text := strings.Join(append(got, s.Rest()...), "\n"); text != want {
			t.Fatalf("round %d: %q\n got %q\nwant %q", round, raw, text, want)
		}
	}
}

// promptSPInString reports a PROMPT_SP trailer or a line end inside a title or
// another string sequence. CollapseCR resolves trailers before it looks for
// sequences, so there the two readings may differ, and no shell writes one.
func promptSPInString(raw string) bool {
	for _, seq := range stringSeqRe.FindAllString(raw, -1) {
		if promptSPRe.MatchString(seq) {
			return true
		}
	}
	return false
}

var stringSeqRe = regexp.MustCompile(`(?s)\x1b[\]P_X^].*?(?:\x07|\x1b\\|$)`)

func TestRenderFromAgreesWithRender(t *testing.T) {
	pieces := streamPieces()
	rng := rand.New(rand.NewSource(9))
	for round := range 15000 {
		raw := ""
		if rng.Intn(2) == 0 {
			raw = []string{"$ python train.py\r\n", "\r\n$ python tra\r\nin.py\r\n"}[rng.Intn(2)]
		}
		raw += randomOutput(rng, pieces, 40)
		if promptSPInString(raw) {
			continue
		}
		cmd := []string{"", "python train.py"}[rng.Intn(2)]
		var lines []string
		for line := range Lines(iotest.OneByteReader(strings.NewReader(raw)), cmd) {
			lines = append(lines, line)
		}
		if got, want := strings.Join(lines, "\n"), whole(raw, cmd); got != want {
			t.Fatalf("round %d, cmd %q: %q\n got %q\nwant %q", round, cmd, raw, got, want)
		}
		head, tail := rng.Intn(5)-1, rng.Intn(5)-1
		got, gotOmitted := RenderFrom(strings.NewReader(raw), cmd, head, tail)
		want, wantOmitted := Render([]byte(raw), cmd, head, tail)
		if full, _ := Render([]byte(raw), cmd, 1<<20, 0); full == "" {
			want, wantOmitted = "", 0 // no output has no lines to leave out
		}
		if got != want || gotOmitted != wantOmitted {
			t.Fatalf("round %d, cmd %q, head %d, tail %d: %q\n got %q, %d\nwant %q, %d",
				round, cmd, head, tail, raw, got, gotOmitted, want, wantOmitted)
		}
		n := 1 + rng.Intn(4)
		last := lines[max(0, len(lines)-n):]
		if got, omitted := TailFrom(strings.NewReader(raw), cmd, n); got != strings.Join(last, "\n") || omitted != len(lines)-len(last) {
			t.Fatalf("round %d: TailFrom(%d) of %q = %q, %d", round, n, raw, got, omitted)
		}
	}
}

// A progress line redrawn for hours is held once, in every style of redraw.
func TestStreamForgetsRedraws(t *testing.T) {
	for _, frame := range []string{
		"\r 47%|█████     | 47/100 [00:10<00:12, loss=0.5]",
		" 47% 12 MB/s          \r",
		"\r\x1b[K\x1b[32m 47%\x1b[0m done",
		" 47% \r", "\rDownloading 47%  ", "\x1b[32m47%\x1b[0m \r", "\reta 5m ",
	} {
		var s Stream
		block := bytes.Repeat([]byte(frame), 1000)
		for range 200 {
			if lines := s.Add(block); len(lines) != 0 {
				t.Fatalf("%q completed lines %q", frame, lines)
			}
			if len(s.buf) > 2*len(frame) {
				t.Fatalf("%q: %d bytes held after a block", frame, len(s.buf))
			}
		}
	}
}

func TestLinesStopsWhenTheCallerDoes(t *testing.T) {
	r := strings.NewReader(strings.Repeat("line\n", 3*streamBlock/5))
	for range Lines(r, "") {
		break
	}
	if left, _ := io.Copy(io.Discard, r); left == 0 {
		t.Fatal("Lines read everything for a caller that wanted one line")
	}
}

// A '%' and a wide pad before the \r is what zsh writes after a line with no
// end, so each such frame is a line, and none of them is held.
func TestStreamGivesOutPaddedPercentFrames(t *testing.T) {
	var s Stream
	lines := 0
	for range 200 {
		lines += len(s.Add([]byte(strings.Repeat("47%          \r", 1000))))
		if len(s.buf) > 100 {
			t.Fatalf("%d bytes held", len(s.buf))
		}
	}
	if lines != 200*1000-1 {
		t.Fatalf("%d lines", lines)
	}
}

// Text after a title sequence that never ends is output, whatever it is read in.
func TestStreamAfterAnUnterminatedTitle(t *testing.T) {
	raw := "\x1b]0;title cut short\r\nRESULT: 3 tests failed\r\n" + strings.Repeat("y", 5000)
	for _, n := range []int{len(raw), 100, 21, 1} {
		var s Stream
		var got []string
		for rest := []byte(raw); len(rest) > 0; rest = rest[min(n, len(rest)):] {
			got = append(got, s.Add(rest[:min(n, len(rest))])...)
		}
		if text := strings.Join(append(got, s.Rest()...), "\n"); text != string(StripANSI(CollapseCR([]byte(raw)))) {
			t.Fatalf("%d bytes at a time: %.80q", n, text)
		}
	}
}

// The command line is dropped when a line editor redrew it, also in parts, and
// output that reads like the end of the command is not.
func TestRenderRedrawnEcho(t *testing.T) {
	const long = "echo a sentence that is too long for one line of this terminal"
	for _, tt := range []struct{ name, raw, cmd, want string }{
		{"redrawn", "echo a sentence that is too long \r for one line of this terminal\r\nout\r\n", long, "out"},
		{"redrawn, short", "echo ab \rb cd; true\r\nout\r\n", "echo ab cd; true", "out"},
		{"wide characters, zsh", "t\btrue \u8a13\x1b[7m \x1b[27m\u8a13\x1b[K\u8a13; echo hello\x1b[?2004l\r\r\n\x1b]133;C\ahello\r\n", "true \u8a13\u8a13\u8a13; echo hello", "hello"},
		{"a space at the end, zsh", "e\becho hel \r\x1b[Kl\rlo \x1b[?2004l\r\r\n\x1b]133;C\x1b\\hello\r\n", "echo hello ", "hello"},
		{"a space at the end, bash", "echo hello \r\nhello\r\n", "echo hello ", "hello"},
		{"the mark of a program", "zsh\r\nwelcome\r\n\x1b]133;C\ahello\r\n", "zsh", "welcome\nhello"},
		{"the mark, no echo", "\x1b]133;C\athis terminal\r\n", long, "this terminal"},
		{"no echo", "a sentence that is too long for one line of this terminal\r\n", long, "a sentence that is too long for one line of this terminal"},
		{"no echo, after a blank line", "\r\na sentence that is too long for one line of this terminal\r\n", long, "a sentence that is too long for one line of this terminal"},
		{"no echo, a \\r before it", "\r\x1b[Kthis terminal\r\n", long, "this terminal"},
		{"no echo, a later redraw", "this terminal\r\n10%\r20%\r\n", long, "this terminal\n20%"},
		{"no echo, no newline", "this terminal\x1b[7m%\x1b[27m" + strings.Repeat(" ", 40) + "\r \r$ ", long, "this terminal\n$ "},
	} {
		got, _ := RenderFrom(strings.NewReader(tt.raw), tt.cmd, 100, 0)
		if whole, _ := Render([]byte(tt.raw), tt.cmd, 100, 0); got != tt.want || whole != tt.want {
			t.Errorf("%s: %q, in memory %q, want %q", tt.name, got, whole, tt.want)
		}
	}
}
