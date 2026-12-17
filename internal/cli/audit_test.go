package cli

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// auditPane captures every attempted delivery, including the first byte.
type auditPane struct {
	*fakeBuiltin
	literal, keys []string
	raw           []byte
	beforeInput   func()
	deliveryErr   error
	keyErr        error
}

func (p *auditPane) SendLiteral(_, text string) error {
	if p.beforeInput != nil {
		p.beforeInput()
	}
	p.literal = append(p.literal, text)
	return p.deliveryErr
}

func (p *auditPane) SendKeys(_ string, keys ...string) error {
	p.keys = append(p.keys, keys...)
	return p.keyErr
}

func (p *auditPane) SendBytes(_ string, b []byte) error {
	if p.beforeInput != nil {
		p.beforeInput()
	}
	p.raw = append(p.raw, b...)
	return p.deliveryErr
}

func (p *auditPane) touched() bool {
	return len(p.literal)+len(p.keys)+len(p.raw) > 0
}

func auditTerminal(t *testing.T, buf *bytes.Buffer) (*Ctx, *auditPane, *journal.Journal) {
	t.Helper()
	clearAgentEnv(t)
	old := approverStdinIsPerson
	t.Cleanup(func() { approverStdinIsPerson = old })
	approverStdinIsPerson = func() bool { return true }
	c := builtinCtx(t, buf, "t")
	p := &auditPane{fakeBuiltin: c.Mux.(*fakeBuiltin)}
	c.Mux = p
	j, err := journal.Open(c.terminalDir("t"))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(core.Meta{Name: "t", PaneID: "%0", Socket: p.SocketName(), Mode: core.ModeHooks, Shell: "/bin/bash"}); err != nil {
		t.Fatal(err)
	}
	return c, p, j
}

// A directory in place of the index makes appends fail even as root.
func breakIndex(t *testing.T, j *journal.Journal) {
	t.Helper()
	index := filepath.Join(j.Dir, "index.jsonl")
	if err := os.Rename(index, index+".before"); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(index, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalJournalFailure(t *testing.T) {
	for _, tc := range []struct{ verb, kind string }{
		{"request", "run"}, {"approve", "run"}, {"approve", "send"}, {"deny", "run"}, {"withdraw", "send"},
	} {
		t.Run(tc.verb+"-"+tc.kind, func(t *testing.T) {
			withPolicy(t, testPolicy)
			var buf bytes.Buffer
			c, p, j := auditTerminal(t, &buf)
			breakIndex(t, j)
			if tc.verb != "request" {
				if err := approval.Save(j.Dir, &approval.Request{ID: "held", Kind: tc.kind, Command: "rm -rf", PaneID: "%0", Enter: true}); err != nil {
					t.Fatal(err)
				}
			}
			var rc int
			switch tc.verb {
			case "request":
				rc = c.cmdRun([]string{"t", "rm -rf"})
			case "approve":
				rc = c.cmdApprove([]string{"t"})
			default:
				if tc.verb == "withdraw" {
					t.Setenv("CLAUDECODE", "1")
				}
				rc = c.cmdDeny([]string{"t", "no"})
			}
			e := decode(t, &buf)
			if rc != 1 || e.Error == nil || e.Error.Code != output.CodeInternal || !strings.Contains(e.Error.Message, "journal") || len(e.Next) == 0 {
				t.Errorf("journal failure: rc=%d %+v", rc, e)
			}
			if p.touched() || approval.Pending(j.Dir) != (tc.verb != "request") {
				t.Errorf("typed=%v, pending=%v", p.touched(), approval.Pending(j.Dir))
			}
		})
	}
}

func TestApprovalRecordedBeforeTyping(t *testing.T) {
	for _, kind := range []string{approval.KindRun, approval.KindSend} {
		t.Run(kind, func(t *testing.T) {
			var buf bytes.Buffer
			c, p, j := auditTerminal(t, &buf)
			if err := approval.Save(j.Dir, &approval.Request{ID: "held", Kind: kind, Command: "echo hello", PaneID: "%0", Enter: true, RequestedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			p.beforeInput = func() {
				evs, err := j.Events()
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range evs {
					if ev.Decision == "approved" && strings.Contains(ev.Text, "echo hello") {
						return
					}
				}
				t.Errorf("no approval at first input: %+v", evs)
			}
			if rc := c.cmdApprove([]string{"t"}); rc != 0 || !p.touched() || approval.Pending(j.Dir) {
				t.Fatalf("approve: %s", buf.String())
			}
			evs, _ := j.Events()
			note, ok := latestUnseenNoteEvent(evs)
			if !ok || note.Decision != "approved" || (kind == approval.KindRun && note.CmdID != 1) {
				t.Fatalf("wait lost the decision: %+v", evs)
			}
		})
	}
}

func TestJournalFailureAfterInput(t *testing.T) {
	for _, args := range [][]string{
		{"send", "t", "--text", "hi"}, {"kill", "t"}, {"kill", "--all"}, {"kill", "--all", "--server"},
		{"tell", "t", "hello"}, {"ask", "t", "hello", "--timeout", "1ms"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			withPolicy(t, "")
			var buf bytes.Buffer
			c, p, j := auditTerminal(t, &buf)
			breakIndex(t, j)
			rc := c.dispatch(args)
			e := decode(t, &buf)
			if args[0] == "tell" || args[0] == "ask" {
				if rc != 1 || e.Error == nil || e.Error.Code != output.CodeInternal || len(p.keys) != 0 || !strings.Contains(e.Error.Message, "Enter") {
					t.Fatalf("must stop before Enter: keys=%v %+v", p.keys, e)
				}
			} else if rc != 0 || !e.OK || !strings.Contains(strings.Join(e.Next, " "), "journal:") {
				t.Fatalf("missing journal warning: %+v", e)
			}
		})
	}
}

func TestSendHexPolicy(t *testing.T) {
	for _, tc := range []struct{ name, input, status string }{
		{"submit", "rm -rf\r", "pending-approval"},
		{"no-submit", "rm -rf", "pending-approval"},
		{"second-line", "safe\r\nrm -rf\n", "pending-approval"},
		{"deny-wins", "rm -rf\rsudo\n", "error"},
		{"allow-first", "safe\rsudo\r", "error"},
		{"mixed", "\xff\x00rm -rf\r", "pending-approval"},
		{"unicode", "清除\n", "pending-approval"},
		{"raw", "\x02\x1b\xff", "sent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withPolicy(t, "allow safe\nask ^rm -rf$\ndeny ^sudo$\nask 清除\n")
			var buf bytes.Buffer
			c, p, j := auditTerminal(t, &buf)
			h := hex.EncodeToString([]byte(tc.input))
			rc := c.cmdSend([]string{"t", "--hex", h[:2], h[2:]})
			e := decode(t, &buf)
			if e.Status != tc.status || (rc != 0) != (tc.status == "error") {
				t.Fatalf("send %x: rc=%d %+v", tc.input, rc, e)
			}
			if tc.status != "sent" && p.touched() {
				t.Fatal("input reached the pane before a decision")
			}
			switch tc.status {
			case "error":
				if e.Error == nil || e.Error.Code != output.CodePolicy || approval.Pending(j.Dir) {
					t.Fatalf("deny: %+v", e)
				}
				return
			case "pending-approval":
				if e.Approval == nil || e.Approval.Kind != "send" || (tc.name == "submit" && e.Approval.Command != "rm -rf") {
					t.Fatalf("approval: %+v", e.Approval)
				}
				buf.Reset()
				if rc := c.cmdApprove([]string{"t", "--id", e.Approval.ID}); rc != 0 {
					t.Fatalf("approve: %s", buf.String())
				}
				evs, _ := j.Events()
				if len(evs) < 2 || evs[len(evs)-2].Type != core.EvSent || evs[len(evs)-2].Text != "hex" {
					t.Fatalf("wrong send record: %+v", evs)
				}
			}
			if string(p.raw) != tc.input || len(p.keys)+len(p.literal) != 0 {
				t.Fatalf("got raw=%x keys=%v text=%q", p.raw, p.keys, p.literal)
			}
		})
	}
}

func TestApprovalAfterTornAppend(t *testing.T) {
	withPolicy(t, testPolicy)
	var buf bytes.Buffer
	c, _, j := auditTerminal(t, &buf)
	if err := os.WriteFile(filepath.Join(j.Dir, "index.jsonl"), []byte("{\"ts\":"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rc := c.cmdRun([]string{"t", "rm -rf"}); rc != 0 {
		t.Fatal(buf.String())
	}
	evs, err := j.Events()
	if err != nil || len(evs) != 1 || evs[0].Type != core.EvApproval {
		t.Fatalf("request lost after a partial write: %+v %v", evs, err)
	}
}

func TestSendHexWithoutPolicy(t *testing.T) {
	t.Setenv("PAIRMUX_POLICY", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	const raw = "rm -rf\r\x00\xff"
	if rc := c.cmdSend([]string{"t", "--hex", hex.EncodeToString([]byte(raw))}); rc != 0 || string(p.raw) != raw {
		t.Fatalf("unexpected delivery: %x %s", p.raw, buf.String())
	}
	if _, err := os.Stat(filepath.Join(j.Dir, "approval.lock")); !os.IsNotExist(err) {
		t.Fatalf("no-policy send took an approval lock: %v", err)
	}
	evs, err := j.Events()
	if err != nil || len(evs) != 1 || evs[0].Text != "hex" {
		t.Fatalf("unexpected record: %+v %v", evs, err)
	}
}

func TestApprovalDeliveryWarning(t *testing.T) {
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	if err := approval.Save(j.Dir, &approval.Request{ID: "held", Kind: approval.KindSend, Command: "hi", PaneID: "%0"}); err != nil {
		t.Fatal(err)
	}
	p.beforeInput = func() { breakIndex(t, j) }
	rc := c.cmdApprove([]string{"t"})
	e := decode(t, &buf)
	next := strings.Join(e.Next, " ")
	if rc != 0 || e.Status != "approved" || !p.touched() || approval.Pending(j.Dir) ||
		!strings.Contains(next, "input marker") || !strings.Contains(next, "delivery note") {
		t.Fatalf("late failure: %+v", e)
	}
}

func TestRunCompletionJournalWarning(t *testing.T) {
	withPolicy(t, "")
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	p.beforeInput = func() {
		breakIndex(t, j)
		if err := os.WriteFile(j.RawPath(), []byte(osc133C+"ok\r\n"+osc133D), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rc := c.cmdRun([]string{"t", "echo ok", "--timeout", "1s"})
	e := decode(t, &buf)
	if rc != 0 || e.Status != "done" || e.ExitCode == nil || *e.ExitCode != 0 || !strings.Contains(strings.Join(e.Next, " "), "command completion") {
		t.Fatalf("lost result or warning: %+v", e)
	}
}

func TestApprovalRestoreFailure(t *testing.T) {
	for _, kind := range []string{approval.KindRun, approval.KindSend} {
		t.Run(kind, func(t *testing.T) {
			var buf bytes.Buffer
			c, p, j := auditTerminal(t, &buf)
			req := &approval.Request{ID: "held", Kind: kind, Command: "hi", PaneID: "%0"}
			var cause error = &runSendError{Stage: runSendRecord, Err: os.ErrClosed}
			if kind == approval.KindSend {
				req.Bytes = []byte("hi")
				cause = mux.ErrSendBytesUnsupported
			}
			rc := c.approvalDeliveryError("t", j, req, cause)
			if rc != 1 || !approval.Pending(j.Dir) || p.touched() {
				t.Fatalf("did not restore before input: %s", buf.String())
			}
			if err := approval.Clear(j.Dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(j.Dir, "approval.json"), 0o700); err != nil {
				t.Fatal(err)
			}
			buf.Reset()
			rc = c.approvalDeliveryError("t", j, req, cause)
			e := decode(t, &buf)
			if rc != 1 || e.Error == nil || e.Error.Code != output.CodeInternal || !strings.Contains(e.Error.Message, "restore") || !strings.Contains(e.Error.Message, cause.Error()) {
				t.Fatalf("restore failure missing from reply: %+v", e.Error)
			}
		})
	}
}

func TestApprovalLockIOFailure(t *testing.T) {
	withPolicy(t, testPolicy)
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	if err := os.Mkdir(filepath.Join(j.Dir, "approval.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"run", "t", "rm -rf"}, {"approve", "t"}, {"deny", "t"}} {
		buf.Reset()
		rc := c.dispatch(args)
		e := decode(t, &buf)
		if rc != 1 || e.Error == nil || e.Error.Code != output.CodeInternal || p.touched() {
			t.Errorf("unexpected reply for %v: %+v", args, e.Error)
		}
	}
}

// Unlike a directory in place of index.jsonl, this lets settlement and the
// cmd_id lookup succeed. The decision write itself must stop the command.
func TestApproveReadOnlyIndex(t *testing.T) {
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	if err := approval.Save(j.Dir, &approval.Request{ID: "held", Kind: approval.KindRun, Command: "echo hi", PaneID: "%0"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(j.Dir, "index.jsonl")
	if err := os.WriteFile(path, nil, 0o400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o600)
	if f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0); err == nil {
		f.Close()
		t.Skip("process can write a read-only file")
	}
	rc := c.cmdApprove([]string{"t"})
	e := decode(t, &buf)
	if rc != 1 || e.Error == nil || !strings.Contains(e.Error.Message, "cannot record approval decision") || p.touched() || !approval.Pending(j.Dir) {
		t.Fatalf("read-only decision: %+v, touched=%v pending=%v", e.Error, p.touched(), approval.Pending(j.Dir))
	}
}

func TestSendHexRespectsPendingAndBrokenPolicy(t *testing.T) {
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	withPolicy(t, "ask (\n")
	for _, code := range []string{output.CodePolicy, output.CodeBusy} {
		if code == output.CodeBusy {
			withPolicy(t, testPolicy)
			if err := approval.Save(j.Dir, &approval.Request{ID: "pending", Kind: approval.KindRun, Command: "rm -rf"}); err != nil {
				t.Fatal(err)
			}
		}
		buf.Reset()
		rc := c.cmdSend([]string{"t", "--hex", "6869"})
		e := decode(t, &buf)
		if rc != 1 || e.Error == nil || e.Error.Code != code || p.touched() {
			t.Fatalf("want %s, got %+v", code, e)
		}
	}
}

func TestApprovalPartialDelivery(t *testing.T) {
	for _, stage := range []string{"run-literal", "run-enter", "send-literal", "send-key", "send-enter", "send-hex", "failed-note"} {
		t.Run(stage, func(t *testing.T) {
			var buf bytes.Buffer
			c, p, j := auditTerminal(t, &buf)
			req := &approval.Request{ID: "held", Kind: approval.KindSend, Command: "echo hi", PaneID: "%0"}
			if strings.HasPrefix(stage, "run-") {
				req.Kind = approval.KindRun
			}
			switch stage {
			case "run-enter", "send-enter":
				req.Enter, p.keyErr = true, os.ErrClosed
			case "send-key":
				req.Keys, p.keyErr = []string{"Left"}, os.ErrClosed
			case "send-hex":
				req.Bytes, p.deliveryErr = []byte("echo hi\r"), os.ErrClosed
			case "failed-note":
				p.beforeInput = func() { breakIndex(t, j) }
				p.deliveryErr = os.ErrClosed
			default:
				p.deliveryErr = os.ErrClosed
			}
			if err := approval.Save(j.Dir, req); err != nil {
				t.Fatal(err)
			}
			rc := c.cmdApprove([]string{"t"})
			e := decode(t, &buf)
			if rc != 1 || e.Error == nil || !strings.Contains(e.Error.Hint, "peek t --screen") || approval.Pending(j.Dir) || !p.touched() {
				t.Errorf("rc=%d pending=%v err=%+v", rc, approval.Pending(j.Dir), e.Error)
			}
			if stage == "failed-note" {
				if e.Error == nil || !strings.Contains(e.Error.Message, "journal") {
					t.Errorf("lost note failure: %+v", e.Error)
				}
				return
			}
			evs, err := j.Events()
			note, ok := latestUnseenNoteEvent(evs)
			if err != nil || !ok || note.Decision != "" || !strings.Contains(note.Text, "failed part-way") || !strings.Contains(note.Text, "peek t --screen") {
				t.Fatalf("missing non-success notice: %+v %v", evs, err)
			}
			if wake := noteEnvelope(&waitTarget{name: "t"}, note, true); wake.Status != "human-done" {
				t.Fatalf("unexpected wake: %+v", wake)
			}
			buf.Reset()
			if c.cmdApprove([]string{"t"}) == 0 || len(p.literal) > 1 {
				t.Fatal("replayed a partially delivered request")
			}
		})
	}
}

func TestDenyAfterClear(t *testing.T) {
	for _, action := range []string{"denied", "withdrawn", "clear-fails"} {
		t.Run(action, func(t *testing.T) {
			var buf bytes.Buffer
			c, p, j := auditTerminal(t, &buf)
			if action == "withdrawn" {
				t.Setenv("CLAUDECODE", "1")
			}
			if action == "clear-fails" {
				path := filepath.Join(j.Dir, "approval.json")
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "keep"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			} else if err := approval.Save(j.Dir, &approval.Request{ID: "held", Kind: approval.KindRun, Command: "echo hi", PaneID: "%0"}); err != nil {
				t.Fatal(err)
			}
			rc := c.cmdDeny([]string{"t", "stop"})
			e := decode(t, &buf)
			evs, err := j.Events()
			if err != nil || len(evs) == 0 || evs[0].Type != core.EvAuthorization || p.touched() || !strings.Contains(evs[0].Text, "stop") {
				t.Fatalf("first event must not wake wait: %+v %v", evs, err)
			}
			note, woke := latestUnseenNoteEvent(evs)
			if action == "clear-fails" {
				if rc != 1 || e.Error == nil || !approval.Pending(j.Dir) || woke {
					t.Fatalf("premature wake after failed clear: %+v %+v", evs, e)
				}
			} else if rc != 0 || e.Status != action || approval.Pending(j.Dir) || !woke || note.Decision != action || evs[0].Decision != action || len(evs) != 2 {
				t.Fatalf("wrong notification: %+v %+v", evs, e)
			}
		})
	}
}

func TestPendingBlocksSubmits(t *testing.T) {
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	withPolicy(t, "ask ^$\n")
	if err := approval.Save(j.Dir, &approval.Request{ID: "held", Kind: approval.KindRun, Command: "echo hi", PaneID: "%0"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--enter"}, {"--text", "", "--enter"}, {"--key", "Enter"}, {"--key", "KPEnter"},
		{"--key", "C-m"}, {"--key", "C-j"}, {"--key", "Left", "--key", "Enter"},
	} {
		buf.Reset()
		rc := c.cmdSend(append([]string{"t"}, args...))
		e := decode(t, &buf)
		if rc != 1 || e.Error == nil || e.Error.Code != output.CodeBusy || !strings.Contains(e.Error.Hint, "wait t --human") || p.touched() {
			t.Errorf("submit %v: %+v keys=%v", args, e.Error, p.keys)
		}
	}
	buf.Reset()
	if c.cmdSend([]string{"t", "--key", "C-c"}) != 0 || len(p.keys) == 0 || p.keys[len(p.keys)-1] != "C-c" {
		t.Fatalf("interrupt blocked: %s", buf.String())
	}
	if err := approval.Clear(j.Dir); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if c.cmdSend([]string{"t", "--enter"}) != 0 || decode(t, &buf).Status != "sent" {
		t.Fatal("an unheld key was matched against the policy")
	}
}

func TestHexControlViews(t *testing.T) {
	for _, tc := range []struct{ name, input, status string }{
		{"CSI", "\x1b[Crm -rf /\r", "pending-approval"},
		{"paste", "\x1b[200~rm -rf /\x1b[201~\r", "pending-approval"},
		{"OSC-BEL", "\x1b]0;Title\x07rm -rf /", "pending-approval"},
		{"OSC-ST", "\x1b]0;Title\x1b\\rm -rf /", "pending-approval"},
		{"SS3", "\x1bOArm -rf /", "pending-approval"},
		{"ESC", "\x1b7rm -rf /", "pending-approval"},
		{"bare-ESC", "\x1brm -rf /\r", "pending-approval"},
		{"embedded-ESC", "rm -\x1brf /\r", "pending-approval"},
		{"CSI-bare-ESC", "\x1b[C\x1brm -rf /\r", "pending-approval"},
		{"C1-CSI", "\x9bCrm -rf /\r", "pending-approval"},
		{"UTF8-CSI", "\u009bCrm -rf /\r", "pending-approval"},
		{"C1-SS3", "\x8fPrm -rf /\r", "pending-approval"},
		{"UTF8-SS3", "\u008fPrm -rf /\r", "pending-approval"},
		{"C1-OSC", "\x9d0;title\x9crm -rf /\r", "pending-approval"},
		{"UTF8-OSC", "\u009d0;title\u009crm -rf /\r", "pending-approval"},
		{"UTF8-continuation", "ěCrm -rf /\r", "sent"},
		{"word-erase", "x\x17rm -rf /\r", "pending-approval"},
		{"word-erase-spaces", "清 \t\x17rm -rf /\r", "pending-approval"},
		{"word-erase-boundary", "rm x\x17-rf /\r", "pending-approval"},
		{"word-erase-line", "rm -rf /\r\x17x", "pending-approval"},
		{"stripped-only", "\x1b[Crm\b -rf /", "pending-approval"},
		{"raw-deny", "\x1b[Crm -rf /\r", "error"},
		{"edited-deny", "rm -rf /\x17", "error"},
		{"ctrl-u", "other\x15rm -rf /", "pending-approval"},
		{"ctrl-c", "other\x03rm -rf /", "pending-approval"},
		{"DEL", "a\x7frm -rf /", "pending-approval"},
		{"backspace", "清\brm -rf /", "pending-approval"},
		{"no-cross-line", "rm -rf /\r\b", "pending-approval"},
		{"plain-wins", "rm\b -rf /", "pending-approval"},
		{"plain-join", "r\x15m -rf /", "pending-approval"},
		{"both-views", "rm -rf /\x7f", "error"},
		{"plain-denial", "rm -rf x\x7f/", "error"},
		{"controls-only", "\x1b[C\x15\n\b", "sent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules := "ask ^rm -rf /$\ndeny ^rm -rf $\ndeny ^rm -rf x/$\n"
			if tc.name == "raw-deny" {
				rules += "deny ^\\[Crm -rf /$\n"
			}
			withPolicy(t, rules)
			var buf bytes.Buffer
			c, p, _ := auditTerminal(t, &buf)
			rc := c.cmdSend([]string{"t", "--hex", hex.EncodeToString([]byte(tc.input))})
			e := decode(t, &buf)
			if e.Status != tc.status || (rc != 0) != (tc.status == "error") || (tc.status != "sent" && p.touched()) {
				t.Fatalf("input %q: %d %+v", tc.input, rc, e)
			}
			if tc.status == "pending-approval" {
				buf.Reset()
				if c.cmdApprove([]string{"t"}) != 0 || string(p.raw) != tc.input {
					t.Fatalf("replay changed: %q %s", p.raw, buf.String())
				}
			}
		})
	}
}

func TestHeldSendPreview(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args, want []string
	}{
		{"hex-cr", []string{"--hex", "726d202d72660d"}, []string{"hex", `"rm -rf\r"`, "submits"}},
		{"hex", []string{"--hex", "726d202d7266"}, []string{"hex", `"rm -rf"`, "no submit"}},
		{"keys", []string{"--text", "rm -rf", "--key", "Left", "--key", "C-m", "--enter"}, []string{`"rm -rf"`, "--key Left", "--key C-m", "--enter", "submits"}},
		{"text", []string{"--text", "rm -rf", "--key", "Left"}, []string{`"rm -rf"`, "--key Left", "no submit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withPolicy(t, "ask ^rm -rf$\n")
			var buf bytes.Buffer
			c, _, j := auditTerminal(t, &buf)
			if rc := c.cmdSend(append([]string{"t"}, tc.args...)); rc != 0 {
				t.Fatal(buf.String())
			}
			e := decode(t, &buf)
			if e.Approval == nil || e.Approval.Command != "rm -rf" {
				t.Fatalf("command field changed: %+v", e)
			}
			check := func(label, s string) {
				t.Helper()
				for _, want := range tc.want {
					if !strings.Contains(s, want) {
						t.Errorf("%s missing %q: %q", label, want, s)
						break
					}
				}
			}
			check("pending reply", e.Approval.Input)
			if e.Approval.Submits != (tc.name == "hex-cr" || tc.name == "keys") || (tc.name == "keys" && (!e.Approval.Enter || strings.Join(e.Approval.Keys, " ") != "Left C-m")) {
				t.Errorf("wrong replay fields: %+v", e.Approval)
			}
			n := node("t", 0, true, false)
			n.Approval = pendingInfo(j.Dir)
			a := &tuiApp{w: 120, h: 40}
			a.openApproval(&n)
			check("dialog", strings.Join(a.confirm.body, ""))
			check("hint", a.hintFor(n)[0].text)
			buf.Reset()
			if c.cmdLs(nil) != 0 {
				t.Fatal(buf.String())
			}
			rows := decode(t, &buf).Terminals
			if len(rows) != 1 || rows[0].Approval == nil {
				t.Fatalf("ls JSON: %+v", rows)
			}
			check("ls JSON", rows[0].Approval.Input)
			buf.Reset()
			c.emitFleetChanges([]output.Event{{Type: "added", Path: "t", Terminal: &rows[0]}}, false, "", time.Second, "")
			check("events", strings.Join(decode(t, &buf).Next, " "))
			c.JSON = false
			buf.Reset()
			c.renderWatchFrame()
			check("watch", buf.String())
			buf.Reset()
			if c.cmdLs([]string{"--plain"}) != 0 {
				t.Fatal(buf.String())
			}
			check("ls", buf.String())
			buf.Reset()
			if c.cmdApprove([]string{"t"}) != 0 {
				t.Fatal(buf.String())
			}
			check("approval reply", buf.String())
			evs, _ := j.Events()
			for _, ev := range evs {
				if ev.Type == core.EvApproval || ev.Type == core.EvAuthorization || ev.Type == core.EvNote {
					check(string(ev.Type), ev.Text)
				}
			}
		})
	}
}

func TestAuthorizationReaders(t *testing.T) {
	var buf bytes.Buffer
	_, _, j := auditTerminal(t, &buf)
	t0 := time.Now()
	auth := core.Event{TS: t0.Add(time.Second), Type: core.EvAuthorization, Decision: "approved", Text: "approved by a human: echo hi"}
	evs := []core.Event{{TS: t0, Type: core.EvCmdStart, CmdID: 1}, {TS: t0, Type: core.EvTurnBlocked}, auth}
	if _, ok := latestUnseenNoteEvent(evs); ok || !lastActedOn(evs).IsZero() || lastSentIndex(evs) != -1 || heldAfterEvents(evs, 1) {
		t.Fatalf("authorization was treated as a note, action or new hold")
	}
	if _, ok := blockedNow(evs); !ok {
		t.Error("authorization unblocked a worker without input")
	}
	if err := j.AppendEventSync(auth); err != nil {
		t.Fatal(err)
	}
	n := node("t", 0, true, false)
	n.Term.Dir = j.Dir
	if got := strings.Join(activityLines(n), " "); !strings.Contains(got, "authorization") || !strings.Contains(got, "echo hi") || strings.Contains(got, "not seen") {
		t.Errorf("activity viewer: %s", got)
	}
}

func TestDenyNoteFailure(t *testing.T) {
	var buf bytes.Buffer
	_, _, j := auditTerminal(t, &buf)
	breakIndex(t, j)
	for _, decision := range []string{"denied", "withdrawn"} {
		warning := decisionNoteWarning(j, "t", core.Event{Type: core.EvNote, Decision: decision, Text: "stop"})
		if !strings.Contains(warning, "agent may not wake") || !strings.Contains(warning, "journal:") {
			t.Errorf("%s: %q", decision, warning)
		}
	}
}

func TestHexWordBoundary(t *testing.T) {
	withPolicy(t, "ask \\brm\\b\n")
	var buf bytes.Buffer
	c, p, _ := auditTerminal(t, &buf)
	if rc := c.cmdSend([]string{"t", "--hex", "1b5b43", "726d202d7266202f0d"}); rc != 0 || decode(t, &buf).Status != "pending-approval" || p.touched() {
		t.Fatalf("cursor key hid rm: %s", buf.String())
	}
}

func TestApprovalDialogClippingAndWarnings(t *testing.T) {
	a := &tuiApp{w: 50, h: 12}
	n := node("t", 0, true, false)
	n.Approval = &output.Approval{Kind: "send", Input: strings.Repeat("x", 500) + " --enter (submits)", Submits: true}
	a.openApproval(&n)
	visible := strings.Join(a.confirm.body[:5], " ")
	if !strings.Contains(visible, "submits") || !strings.Contains(visible, "ls --plain") {
		t.Errorf("clipped preview hid the submit: %s", visible)
	}
	e := output.Envelope{Status: "denied", Next: []string{"pairmux peek t", journalWarning("t", "decision delivery note (the waiting agent may not wake)", os.ErrClosed)}}
	a.decisionFlash(e, "denied — the agent was told")
	if a.flashKind != 'e' || !strings.Contains(a.flash, "may not wake") {
		t.Errorf("lost warning: %s", a.flash)
	}
}
