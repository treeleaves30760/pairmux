package export

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// Approval requests and decisions show as markers in both formats, at their
// own times, with the held command redacted like a command line.
func TestApprovalMarkers(t *testing.T) {
	const held = `curl -H "Authorization: Bearer sekritTOKENvalue123456" https://api.example.com`
	const bearer = "sekritTOKENvalue123456"
	ec := 0
	var raw []byte
	add := func(s string) int64 { raw = append(raw, s...); return int64(len(raw)) }
	add("$ ")
	o1 := int64(len(raw))
	add(held + "\r\n{\"ok\":true}\r\n$ ")
	end := int64(len(raw))
	f := fixture{raw: raw, events: []core.Event{
		{TS: at(0), Type: core.EvCreated},
		{TS: at(1), Type: core.EvApproval, Text: "requested run: " + held + " (rule policy:3)"},
		{TS: at(5), Type: core.EvApproval, Text: "requested run: rm -rf build (rule policy:4)"},
		{TS: at(6), Type: core.EvNote, Decision: "denied", Text: "denied: rm -rf build — not today"},
		{TS: at(7), Type: core.EvApproval, Text: "requested run: git push -f (rule policy:5)"},
		{TS: at(8), Type: core.EvNote, Decision: "withdrawn", Text: "withdrawn by an agent ($CLAUDECODE): git push -f — no reason given"},
		{TS: at(9), Type: core.EvAuthorization, Decision: "approved", Text: held},
		{TS: at(10), Type: core.EvCmdStart, CmdID: 1, Offset: o1, Text: held},
		{TS: at(10.001), Type: core.EvNote, Decision: "approved", CmdID: 1, Text: "approved by a human: " + held + " — running as command 1"},
		{TS: at(10.5), Type: core.EvCmdEnd, CmdID: 1, Offset: end - 2, ExitCode: &ec},
		{TS: at(11), Type: core.EventType("from_the_future"), Text: "whatever " + bearer},
	}}
	in := f.input(t)
	for _, format := range []string{FormatCast, FormatHTML} {
		out, st := run(t, in, Options{Format: format, To: -1, IdleLimit: 2 * time.Second})
		if bytes.Contains(out, []byte(bearer)) {
			t.Errorf("%s: held command's token leaked", format)
		}
		for _, want := range []string{"held for approval: requested run: curl", "denied: rm -rf build", "withdrawn by an agent", "authorization: curl", "approved by a human: curl"} {
			if !bytes.Contains(out, []byte(want)) {
				t.Errorf("%s: missing marker %q", format, want)
			}
		}
		if bytes.Contains(out, []byte("from_the_future")) || bytes.Contains(out, []byte("whatever")) {
			t.Errorf("%s: unknown event type shown", format)
		}
		if st.Markers != 8 { // 3 requests, 1 authorization, 3 decision notes, 1 command
			t.Errorf("%s: %d markers", format, st.Markers)
		}
		if format == FormatCast {
			_, evs := validateCast(t, out)
			req := eventAt(t, evs, "m", "held for approval: requested run: curl")
			denied := eventAt(t, evs, "m", "denied: rm")
			auth := eventAt(t, evs, "m", "authorization: curl")
			cmd := eventAt(t, evs, "m", "$ curl")
			approved := eventAt(t, evs, "m", "approved by a human")
			echo := eventAt(t, evs, "o", "{")
			if !(req < denied && denied < auth && auth < cmd && cmd <= approved && approved <= echo) {
				t.Errorf("order: request %.3f denied %.3f cmd %.3f approved %.3f output %.3f", req, denied, cmd, approved, echo)
			}
		}
	}
}

// Files in the terminal directory other than the journal (peek baselines,
// a pending approval, the push stamp) are never read into an export.
func TestExportIgnoresOtherTerminalFiles(t *testing.T) {
	dir := t.TempDir()
	in := fixture{raw: []byte("visible output\r\n")}.inputAt(t, dir)
	_ = os.MkdirAll(filepath.Join(dir, "peek"), 0o700)
	for name, content := range map[string]string{
		"peek/agent-1.screen": "BASELINE-SCREEN-SECRET",
		"approval.json":       `{"command":"APPROVAL-FILE-SECRET"}`,
		"push.stamp":          "PUSH-STAMP-SECRET",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, format := range []string{FormatCast, FormatHTML} {
		out, _ := run(t, in, Options{Format: format, To: -1})
		if bytes.Contains(out, []byte("SECRET")) || !bytes.Contains(out, []byte("visible output")) {
			t.Errorf("%s read a file other than the journal", format)
		}
	}
}

// Windows-shaped identities, on every OS.
func TestWindowsIdentityMasking(t *testing.T) {
	id := Identity{Home: `C:\Users\Alice`, User: bareUser(`CORP\Alice`), Host: "ALICE-LAPTOP"}
	in := "PS C:\\Users\\Alice\\src> dir c:/users/alice/x C:/Users/Alice\r\n" +
		"Directory: c:\\users\\alice\\docs  owner CORP\\Alice on ALICE-LAPTOP\r\n" +
		"msys /c/Users/alice/y\r\n"
	out, r := redactChunks(t, RedactOptions{Identity: id}, []byte(in))
	if strings.Contains(strings.ToLower(out), "alice") {
		t.Fatalf("identity leaked: %q", out)
	}
	if r.Counts["identity-home"] < 4 {
		t.Errorf("home matches %v", r.Counts)
	}
	if strings.Count(out, "\n") != 3 || len(out) != len(in) {
		t.Error("layout changed")
	}
	if bareUser("alice") != "alice" || bareUser(`D\bob`) != "bob" {
		t.Error("bareUser")
	}
}
