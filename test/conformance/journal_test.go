//go:build integration

package conformance

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// journalFixture is a fixed output: a first byte the program writes the
// instant it starts, UTF-8, colour and cursor sequences, an OSC (the shape of
// pairmux's sentinels), a bare CR, and a terminating marker. Lines end in LF:
// the tty's output processing (ONLCR) turns each into CRLF on both backends,
// so the journal holds onlcr(journalFixture).
const journalFixture = "\x00first byte\n" +
	"\x1b[1;31mred\x1b[0m 中文 😀\n" +
	"\x1b]7779;p;0\x07osc\n" +
	"\x1b[2K\x1b[10Gcol10\rcr\n" +
	"END-OF-FIXTURE\n"

func onlcr(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// TestJournal — the journal (NewWindowReq.Journal / PipePaneAppend).
//
// Contract: with the journal wired the way the CLI wires it (AtomicJournal:
// in the request; otherwise PipePaneAppend behind the start gate), the
// journal holds exactly the bytes the program wrote, from its very first
// byte — no start-up race — including the output of a program that exits at
// once, and of one that writes 256 KiB and exits (nothing lost at exit).
// The journal is appended to, never truncated. On Windows ConPTY re-renders
// output, so only the text is checked there.
func TestJournal(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		check := func(what, path, want string) {
			t.Helper()
			want = onlcr(want)
			data := waitFileContains(t, path, "END-OF-FIXTURE")
			if runtime.GOOS == "windows" {
				same(t, e, what+" (text)", strings.Contains(string(data), "END-OF-FIXTURE"), true)
				return
			}
			same(t, e, what, string(data), want)
		}

		stay := e.create(t, "stay", fixture("print", hexArg(journalFixture)))
		check("journal of a running program", stay.journal, journalFixture)

		for i := 0; i < 5; i++ {
			quick := e.create(t, fmt.Sprintf("quick%d", i), fixture("print", hexArg(journalFixture), "0"), unnamed)
			e.waitGone(t, quick.id)
			check(fmt.Sprintf("journal of a program that exits at once (#%d)", i), quick.journal, journalFixture)
		}

		var big strings.Builder
		for i := 0; big.Len() < 256<<10; i++ {
			fmt.Fprintf(&big, "%06d %s\n", i, strings.Repeat("x", 60))
		}
		big.WriteString("END-OF-BIG")
		payload := filepath.Join(e.dir, "big.bin")
		if err := os.WriteFile(payload, []byte(big.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		bp := e.create(t, "big", fixture("printfile", payload, "0"), unnamed)
		e.waitGone(t, bp.id)
		data := waitFileContains(t, bp.journal, "END-OF-BIG")
		if runtime.GOOS != "windows" {
			// ONLCR adds a CR per LF, and the macOS tty layer can add one more
			// where a large write is split ("\r\r\n"), on both backends alike;
			// modulo CRs the journal must be exact.
			noCR := func(s string) string { return strings.ReplaceAll(s, "\r", "") }
			same(t, e, "journal of 256 KiB then exit: length without CRs", len(noCR(string(data))), len(big.String()))
			same(t, e, "journal of 256 KiB then exit: identical without CRs", noCR(string(data)) == big.String(), true)
		}
	})
}

// TestJournalAppend — PipePaneAppend on a pane and file the CLI did not
// prepare.
//
// Contract: PipePaneAppend appends — what the file held before is kept.
// Calling it again on a pane that is already journalled is a no-op for the
// built-in multiplexer but toggles the pipe OFF on tmux (deviation
// pipe-toggle), and a journal file that does not exist yet is created with
// different permissions (deviation journal-mode).
func TestJournalAppend(t *testing.T) {
	unixOnly(t, "uses cooked-mode echo and Unix permissions")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		// No journal in the request: wire it here, as PipePaneAppend's caller.
		p := e.create(t, "append", fixture("sleep"), func(o *createOpts) { o.journal = false })
		e.waitScreen(t, p, "SLEEP-READY")
		j := filepath.Join(e.dir, "append.log")
		if err := os.WriteFile(j, []byte("PRE-EXISTING\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		same(t, e, "PipePaneAppend()", e.m.PipePaneAppend(p.id, j), error(nil))
		// The cooked tty echoes what is typed: that echo is pane output.
		if err := e.m.SendLiteral(p.id, "one\n"); err != nil {
			t.Fatal(err)
		}
		data := waitFileContains(t, j, "one")
		same(t, e, "pre-existing content kept", strings.HasPrefix(string(data), "PRE-EXISTING\n"), true)

		same(t, e, "PipePaneAppend() again", e.m.PipePaneAppend(p.id, j), error(nil))
		if err := e.m.SendLiteral(p.id, "two\n"); err != nil {
			t.Fatal(err)
		}
		e.waitScreen(t, p, "two")
		time.Sleep(300 * time.Millisecond)
		data, _ = os.ReadFile(j)
		differ(t, e, "pipe-toggle", "journal after a second PipePaneAppend", string(data),
			"PRE-EXISTING\none\r\n", "PRE-EXISTING\none\r\ntwo\r\n")

		fresh := filepath.Join(e.dir, "fresh.log")
		q := e.create(t, "fresh", fixture("print", hexArg("FRESH\r\n")), func(o *createOpts) { o.journal = false })
		// Without a journal in the request the built-in pane is not journalled
		// yet, so PipePaneAppend opens one here on both backends.
		same(t, e, "PipePaneAppend(new file)", e.m.PipePaneAppend(q.id, fresh), error(nil))
		if err := e.m.SendLiteral(q.id, "z"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, waitLong, "fresh journal to exist", func() (bool, string) { _, err := os.Stat(fresh); return err == nil, "" })
		fi, err := os.Stat(fresh)
		if err != nil {
			t.Fatal(err)
		}
		differ(t, e, "journal-mode", "permissions of a journal PipePaneAppend created", fi.Mode().Perm() == 0o600, false, true)
	})
}

// TestJournalInRequest — NewWindowReq.Journal on each backend.
//
// Contract: a backend that reports AtomicJournal honours req.Journal; one
// that does not ignores it (the caller must use PipePaneAppend) — see
// deviation atomic-journal.
func TestJournalInRequest(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p := e.create(t, "plain", fixture("print", hexArg("NO-PIPE\r\n")), func(o *createOpts) { o.journal = false })
		e.waitScreen(t, p, "NO-PIPE")
		j := filepath.Join(e.dir, "req.log")
		id, err := e.m.NewWindow(mux.NewWindowReq{
			Name: "req", Dir: e.dir, Argv: fixture("print", hexArg("IN-REQUEST\r\n")),
			Env:     map[string]string{pidDirVar: e.pidDir},
			EnvFile: filepath.Join(e.dir, ".req-env"),
			Journal: j,
		})
		if err != nil {
			t.Fatal(err)
		}
		// Settled once the program's output has reached the screen: the
		// built-in server writes the journal before the screen, and tmux
		// (with no pipe attached) never writes it at all.
		e.waitScreen(t, &pane{id: id}, "IN-REQUEST")
		data, _ := os.ReadFile(j)
		differ(t, e, "atomic-journal", "req.Journal honoured without PipePaneAppend", strings.Contains(string(data), "IN-REQUEST"), false, true)
	})
}
