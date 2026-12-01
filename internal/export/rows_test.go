package export

import (
	"strings"
	"testing"
)

// The README demo bug: text a program paints on other rows after a prompt
// (cursor positioning, no newline in between) is not "the rest of the
// prompt's line" and must stay visible.
func TestPromptMaskStopsAtRowChange(t *testing.T) {
	in := "Password: \x1b[5;1Hv2.4.1 is live on staging\x1b[6;1Hdone exit=0\n"
	out, r := redactChunks(t, RedactOptions{KeepIdentity: true}, []byte(in))
	for _, want := range []string{"v2.4.1 is live on staging", "done exit=0"} {
		if !strings.Contains(out, want) {
			t.Errorf("visible output masked: %q (counts %v)", out, r.Counts)
		}
	}
	if n := r.Counts["secret-prompt"] + r.Counts["assignment"]; n != 0 {
		t.Errorf("masked %v, want nothing (the password was never echoed)", r.Counts)
	}
}

// tmux, two panes stacked: the top pane waits at a getpass prompt while the
// bottom pane's rows are repainted after it, without a newline in between.
func tmuxStacked() string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	b.WriteString("\x1b[1;1H$ sudo -k deploy\x1b[2;1H[sudo] password for me: ")
	b.WriteString("\x1b[12;1H\x1b[32m────────────────────────────────────────\x1b[0m")
	for i, ln := range []string{"$ make deploy", "building v2.4.1", "pushing image", "v2.4.1 is live on staging", "done exit=0"} {
		b.WriteString("\x1b[" + itoa(13+i) + ";1H" + ln + "\x1b[K")
	}
	b.WriteString("\x1b[2;26H") // cursor back in the top pane's prompt
	return b.String()
}

// Side by side: the left pane's prompt row shares screen rows with the
// right pane, which tmux paints at a column far to the right.
func tmuxSideBySide() string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	b.WriteString("\x1b[1;1HEnter API token: ")
	for i, ln := range []string{"tail -f app.log", "GET /health 200", "GET /items 200"} {
		b.WriteString("\x1b[" + itoa(1+i) + ";41H│" + ln)
	}
	b.WriteString("\x1b[1;18H")
	return b.String()
}

func itoa(i int) string {
	return strings.TrimSpace(strings.Repeat(" ", 0) + string(rune('0'+i/10)) + string(rune('0'+i%10)))
}

func TestTmuxPanesNotMaskedByPrompt(t *testing.T) {
	for name, in := range map[string]string{"stacked": tmuxStacked(), "side-by-side": tmuxSideBySide()} {
		out, r := redactChunks(t, RedactOptions{KeepIdentity: true}, []byte(in))
		for _, want := range []string{"v2.4.1 is live on staging", "done exit=0", "GET /items 200", "tail -f app.log", "─────"} {
			if strings.Contains(in, want) && !strings.Contains(out, want) {
				t.Errorf("%s: %q masked (counts %v)", name, want, r.Counts)
			}
		}
	}
}

// A TUI password field that redraws the field after each key, positioning
// the cursor first: the typed secret must still be masked, wherever its
// bytes arrive.
func TestRepositionedFieldStillMasked(t *testing.T) {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J\x1b[5;3HPassword: ")
	b.WriteString("\x1b[20;1Hstatus: ready") // something else painted in between
	typed := "hunter2-tui"
	for i := 1; i <= len(typed); i++ {
		b.WriteString("\x1b[5;13H" + typed[:i] + "\x1b[20;9Hkey " + itoa(i))
	}
	b.WriteString("\x1b[21;1Hok\r\n")
	out, _ := redactChunks(t, RedactOptions{KeepIdentity: true}, []byte(b.String()))
	plain := stripSeq(out)
	if strings.Contains(plain, "hunter") || strings.Contains(plain, "-tui") {
		t.Fatalf("repositioned secret leaked: %q", plain)
	}
	if !strings.Contains(plain, "status: ready") || !strings.Contains(plain, "ok") {
		t.Fatalf("unrelated rows masked: %q", plain)
	}
	// Echoed immediately on the prompt's row, then the cursor moves on.
	out, _ = redactChunks(t, RedactOptions{KeepIdentity: true}, []byte("Password: s3cr3t-echoed\x1b[3;1Hnext row\r\n"))
	if p := stripSeq(out); strings.Contains(p, "s3cr3t") || !strings.Contains(p, "next row") {
		t.Fatalf("same-row echo: %q", p)
	}
}

// Token-shaped secrets on a row painted after a cursor move still match.
func TestTokensAfterCursorMove(t *testing.T) {
	in := "\x1b[3;1Hexport T=ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5\x1b[4;5HAuthorization: Bearer abcdefgh12345678\x1b[5;1Hpassword=hunter2\r\n"
	out, _ := redactChunks(t, RedactOptions{KeepIdentity: true}, []byte(in))
	for _, leak := range []string{"aB3dE5", "abcdefgh1234", "hunter2"} {
		if strings.Contains(out, leak) {
			t.Errorf("leaked %q: %q", leak, out)
		}
	}
}

// Every split point of the reproduction gives the same output.
func TestRowBreaksSplitInvariant(t *testing.T) {
	in := tmuxStacked() + "\x1b[2;26Hhunter2-typed\r\n"
	whole, _ := redactChunks(t, RedactOptions{KeepIdentity: true}, []byte(in))
	if strings.Contains(stripSeq(whole), "hunter2-typed") {
		t.Fatalf("typed answer leaked: %q", stripSeq(whole))
	}
	for i := 0; i <= len(in); i++ {
		got, _ := redactChunks(t, RedactOptions{KeepIdentity: true}, []byte(in[:i]), []byte(in[i:]))
		if got != whole {
			t.Fatalf("split at %d differs", i)
		}
	}
}

func TestSideBySideTypedAnswerMasked(t *testing.T) {
	in := tmuxSideBySide() + "hunter-side-42\x1b[3;41H│GET /more 200\x1b[1;32H\r\n"
	out, _ := redactChunks(t, RedactOptions{KeepIdentity: true}, []byte(in))
	p := stripSeq(out)
	if strings.Contains(p, "hunter") {
		t.Fatalf("typed answer leaked: %q", p)
	}
	for _, want := range []string{"GET /more 200", "GET /items 200", "tail -f app.log"} {
		if !strings.Contains(p, want) {
			t.Errorf("right pane masked: %q", p)
		}
	}
}
