package shape

import (
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/vt"
)

// collapseCRCases pins what CollapseCR does with carriage returns, and how that
// compares with what a real terminal (internal/vt) shows for the same bytes.
//
// The model is last-segment-wins: on each line only the text after the final
// \r survives. A real terminal overwrites cell by cell instead, so a later
// segment SHORTER than an earlier one leaves the earlier one's tail visible
// ("abcdef\rxy" shows "xycdef"). CollapseCR deliberately does not model that:
// redraws in practice erase the line first (ESC[K, dropped before \r is
// resolved) or pad to full width, and the journal is a byte stream, not a
// screen, so a tail left over from an earlier frame is noise, not output. Those
// cases are marked vtDiffers and the terminal's rendering is recorded too.
//
// A run of \r immediately before \n is the line ending, not an overwrite: on a
// cooked tty a program that writes "\r\n" reaches the journal as "\r\r\n"
// (ONLCR adds a \r), and a terminal shows the line intact.
var collapseCRCases = []struct {
	name string
	in   string
	want string // CollapseCR output
	// vtDiffers marks inputs where a terminal shows something else; vtWant is
	// then the terminal's text (rows joined with "\n", trailing blank rows dropped).
	vtDiffers bool
	vtWant    string
}{
	{name: "program crlf on cooked tty", in: "one\r\r\ntwo\r\n", want: "one\ntwo\n"},
	{name: "every line cr cr lf", in: "one\r\r\ntwo\r\r\nthree\r\r\n", want: "one\ntwo\nthree\n"},
	{name: "run of crs before lf", in: "one\r\r\r\ntwo\r\n", want: "one\ntwo\n"},
	{name: "bare crlf", in: "\r\n", want: "\n"},
	{name: "crlf only", in: "\r\n\r\n\r\n", want: "\n\n\n"},
	{name: "empty lines between", in: "a\r\n\r\n\r\r\nb\r\n", want: "a\n\n\nb\n"},
	{name: "progress bar overwrites", in: "10%\r50%\r100%\r\n", want: "100%\n"},
	{name: "progress bar then cooked crlf", in: "10%\r50%\r100%\r\r\n", want: "100%\n"},
	{name: "mid-line cr then text then cr cr lf", in: "old\rnew\r\r\nnext\r\n", want: "new\nnext\n"},
	{
		name: "shorter overwrite is last segment wins", in: "abcdef\rxy\r\n", want: "xy\n",
		vtDiffers: true, vtWant: "xycdef",
	},
	{
		name: "shorter overwrite with erase agrees", in: "abcdef\r\x1b[Kxy\r\n", want: "xy\n",
	},
	{
		// A line still being drawn: the terminal still shows it, CollapseCR
		// drops it. Kept: zsh's PROMPT_SP padding ("      \r") relies on it and
		// TestRenderZshFixture pins it.
		name: "trailing cr without lf", in: "done\r\n47%\r", want: "done\n",
		vtDiffers: true, vtWant: "done\n47%",
	},
	{
		name: "lone trailing cr", in: "\r", want: "",
	},
	{name: "ansi around cr cr lf", in: "\x1b[32mone\x1b[0m\r\r\n\x1b[1mtwo\x1b[0m\r\n", want: "one\ntwo\n"},
	{name: "ansi between the crs", in: "one\r\x1b[?25h\r\ntwo\r\n", want: "one\ntwo\n"},
	{name: "erase then overwrite then cr cr lf", in: "47%\r\x1b[K100%\r\r\n", want: "100%\n"},
}

func TestCollapseCRTable(t *testing.T) {
	for _, tc := range collapseCRCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(CollapseCR([]byte(tc.in))); got != tc.want {
				t.Fatalf("CollapseCR(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestCollapseCRMatchesTerminal feeds the same bytes to the vt emulator and
// checks CollapseCR keeps the same text a terminal shows, except for the
// documented last-segment-wins cases.
func TestCollapseCRMatchesTerminal(t *testing.T) {
	for _, tc := range collapseCRCases {
		t.Run(tc.name, func(t *testing.T) {
			s := vt.New(80, 24, 0)
			s.Feed([]byte(tc.in))
			screen := strings.TrimRight(s.Capture(0), "\n")
			got := strings.TrimRight(string(StripANSI(CollapseCR([]byte(tc.in)))), "\n")
			if tc.vtDiffers {
				if screen != tc.vtWant {
					t.Fatalf("terminal shows %q for %q, want %q", screen, tc.in, tc.vtWant)
				}
				if got == screen {
					t.Fatalf("case marked vtDiffers but CollapseCR agrees with the terminal (%q)", got)
				}
				return
			}
			if got != screen {
				t.Fatalf("CollapseCR(%q) keeps %q, terminal shows %q", tc.in, got, screen)
			}
		})
	}
}
