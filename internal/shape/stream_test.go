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
	return DropEchoedCommand(trimTrailingBlankLines(string(StripANSI(CollapseCR([]byte(raw))))), cmd)
}

func streamPieces() []string {
	return []string{
		"step 100 loss=0.5", "\n", "\n", "\r\n", "\r\r\n", "\r", "\r", " ", "        ", "%", "\t",
		"\r 47%|█████     | 47/100 [00:10<00:12,  4.5it/s]", "downloading 12%          \r",
		"\x1b[7m%\x1b[27m\x1b[1m\x1b[0m" + strings.Repeat(" ", 30) + "\r \r",
		"\x1b[32m", "\x1b[0m", "\x1b[K", "\x1b[?25h", "\x1b[2", "\x1b", "\x1b]0;a title\x07",
		"\x1b]133;C\x07", "\x1b]133;D;0\x1b\\", "\x1b]8;;http://x", "\x1bPtmux;q\x1b\\", "\x1bc", "\x07",
		core.SentinelBoundary, "\u200b", "$ python train.py", "python tra", "in.py", "   \n",
	}
}

func TestStreamAgreesWithTheWholeOutput(t *testing.T) {
	pieces := streamPieces()
	rng := rand.New(rand.NewSource(7))
	for round := range 15000 {
		var sb strings.Builder
		for range rng.Intn(25) {
			sb.WriteString(pieces[rng.Intn(len(pieces))])
		}
		raw := sb.String()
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
		var sb strings.Builder
		if rng.Intn(2) == 0 {
			sb.WriteString([]string{"$ python train.py\r\n", "\r\n$ python tra\r\nin.py\r\n"}[rng.Intn(2)])
		}
		for range rng.Intn(40) {
			sb.WriteString(pieces[rng.Intn(len(pieces))])
		}
		raw := sb.String()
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
	}
}

// A progress line redrawn for hours is held once, in every style of redraw.
func TestStreamForgetsRedraws(t *testing.T) {
	for _, frame := range []string{
		"\r 47%|█████     | 47/100 [00:10<00:12, loss=0.5]",
		" 47% 12 MB/s          \r",
		"\r\x1b[K\x1b[32m 47%\x1b[0m done",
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
