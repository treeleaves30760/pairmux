package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/policy"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// clearAgentEnv makes the test process look like a person's shell, whatever
// environment the test runner was started from (often an agent's own).
func clearAgentEnv(t *testing.T) {
	t.Helper()
	for _, k := range append([]string{ScopeEnv, NameEnv, OwnerSocketEnv}, agentShellEnv...) {
		if v, ok := os.LookupEnv(k); ok {
			os.Unsetenv(k)
			t.Cleanup(func() { os.Setenv(k, v) })
		}
	}
}

// withPolicy points PAIRMUX_POLICY at a file holding src.
func withPolicy(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(policy.Env, path)
	return path
}

// gateTerminal is a shell terminal's state, enough for the gate (which never
// touches the multiplexer).
func gateTerminal(t *testing.T) *state.Terminal {
	t.Helper()
	dir := t.TempDir()
	if _, err := journal.Open(dir); err != nil {
		t.Fatal(err)
	}
	return &state.Terminal{Name: "t", PaneID: "%7", Mode: core.ModeHooks, Dir: dir, Alive: true,
		Meta: core.Meta{Name: "t", PaneID: "%7", Shell: "/bin/bash", Mode: core.ModeHooks}}
}

const testPolicy = "allow rm -rf node_modules\n" +
	"deny \\bsudo\\b  #no sudo here\n" +
	"ask \\bgit\\s+push\\b.*--force  #rewrites history\n" +
	"ask \\brm\\s+-rf\\b  #recursive delete\n"

func TestGateWithoutPolicyChangesNothing(t *testing.T) {
	t.Setenv(policy.Env, "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	term := gateTerminal(t)
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	if rc, stop := c.gate("t", term, heldInput{kind: approval.KindRun, text: "rm -rf /"}); stop {
		t.Fatalf("gate stopped without a policy: rc=%d %s", rc, buf.String())
	}
	if buf.Len() != 0 {
		t.Fatalf("gate wrote %q", buf.String())
	}
	if entries, _ := os.ReadDir(term.Dir); len(entries) != 0 {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("gate created files without a policy: %v", names)
	}
}

func TestGateParksAskAndReportsIt(t *testing.T) {
	path := withPolicy(t, testPolicy)
	term := gateTerminal(t)
	j, _ := journal.Open(term.Dir)
	_ = j.AppendEvent(core.Event{Type: core.EvNote, Text: "earlier note"})

	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	rc, stop := c.gate("t", term, heldInput{kind: approval.KindRun, text: "git push origin main --force"})
	if !stop || rc != 0 {
		t.Fatalf("gate = rc %d stop %v, want a parked request (rc 0)", rc, stop)
	}
	e := decode(t, &buf)
	if !e.OK || e.Status != "pending-approval" || e.Terminal != "t" || e.Approval == nil {
		t.Fatalf("envelope = %+v", e)
	}
	a := e.Approval
	if a.ID == "" || a.Kind != "run" || a.Command != "git push origin main --force" || a.Action != "ask" ||
		a.Reason != "rewrites history" || a.Source != path+":3" || a.RequestedAt == "" || a.Requester == "" {
		t.Errorf("approval = %+v", a)
	}
	if len(e.Notes) != 1 || e.Notes[0] != "earlier note" {
		t.Errorf("notes = %v: unseen notes must go out with the reply", e.Notes)
	}
	if len(e.Next) < 2 || !strings.Contains(e.Next[0], "do NOT retry") ||
		!strings.HasPrefix(e.Next[1], "pairmux wait t --human --notify --timeout 600s ") {
		t.Errorf("next = %q", e.Next)
	}
	req, err := approval.Load(term.Dir)
	if err != nil || req == nil || req.ID != a.ID || req.PaneID != "%7" {
		t.Fatalf("stored request = %+v, %v", req, err)
	}
	evs, _ := j.Events()
	if last := evs[len(evs)-1]; last.Type != core.EvApproval {
		t.Errorf("last event = %+v, want an approval event", last)
	}
	// The approval event marks the reply's notes seen: the wait --human the
	// agent is told to run must block, not return "earlier note".
	if _, ok := latestUnseenNoteEvent(evs); ok {
		t.Error("the note delivered with the pending reply is still unseen")
	}

	// A second gated input — matching or not — is refused while one is pending.
	for _, text := range []string{"rm -rf /", "echo harmless"} {
		buf.Reset()
		rc, stop = c.gate("t", term, heldInput{kind: approval.KindRun, text: text})
		if !stop || rc != 1 {
			t.Fatalf("gate(%q) while pending = rc %d stop %v", text, rc, stop)
		}
		e = decode(t, &buf)
		if e.Error == nil || e.Error.Code != output.CodeBusy || !strings.Contains(e.Error.Hint, "wait t --human") {
			t.Errorf("while pending: %+v", e)
		}
	}
}

func TestGateDenyAllowAndNoMatch(t *testing.T) {
	withPolicy(t, testPolicy)
	term := gateTerminal(t)
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)

	rc, stop := c.gate("t", term, heldInput{kind: approval.KindSend, text: "sudo reboot"})
	if !stop || rc != 1 {
		t.Fatalf("deny: rc %d stop %v", rc, stop)
	}
	e := decode(t, &buf)
	if e.OK || e.Error == nil || e.Error.Code != output.CodePolicy || e.Approval == nil ||
		e.Approval.Action != "deny" || !strings.Contains(e.Error.Message, "no sudo here") {
		t.Fatalf("deny envelope = %+v", e)
	}
	if approval.Pending(term.Dir) {
		t.Fatal("a deny rule parked a request")
	}

	for _, text := range []string{"rm -rf node_modules", "ls -la"} {
		buf.Reset()
		if rc, stop := c.gate("t", term, heldInput{kind: approval.KindRun, text: text}); stop {
			t.Errorf("gate(%q) stopped: rc %d %s", text, rc, buf.String())
		}
	}
	if approval.Pending(term.Dir) {
		t.Fatal("allowed or unmatched input parked a request")
	}
}

func TestGateFailsClosedOnBadPolicy(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T){
		"malformed":        func(t *testing.T) { withPolicy(t, "ask (unclosed\n") },
		"explicit missing": func(t *testing.T) { t.Setenv(policy.Env, filepath.Join(t.TempDir(), "absent")) },
	} {
		t.Run(name, func(t *testing.T) {
			setup(t)
			term := gateTerminal(t)
			var buf bytes.Buffer
			c := newTestCtx(&buf, true)
			rc, stop := c.gate("t", term, heldInput{kind: approval.KindRun, text: "echo hi"})
			if !stop || rc != 1 {
				t.Fatalf("rc %d stop %v: a bad policy must refuse even harmless commands", rc, stop)
			}
			if e := decode(t, &buf); e.Error == nil || e.Error.Code != output.CodePolicy {
				t.Fatalf("envelope = %+v", e)
			}
			buf.Reset()
			if rc, refused := c.gateNewCmd("vim"); !refused || rc != 1 {
				t.Fatalf("new --cmd with a bad policy: rc %d refused %v", rc, refused)
			}
		})
	}
}

func TestGateCorruptPendingRecordBlocks(t *testing.T) {
	t.Setenv(policy.Env, "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no policy at all
	term := gateTerminal(t)
	if err := os.WriteFile(filepath.Join(term.Dir, "approval.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	rc, stop := c.gate("t", term, heldInput{kind: approval.KindRun, text: "echo hi"})
	if !stop || rc != 1 {
		t.Fatalf("rc %d stop %v: an unreadable pending request must still block", rc, stop)
	}
	if e := decode(t, &buf); e.Error == nil || e.Error.Code != output.CodeBusy {
		t.Fatalf("envelope = %+v", e)
	}
}

func TestGateNewCmd(t *testing.T) {
	withPolicy(t, testPolicy)
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	if _, refused := c.gateNewCmd("python3"); refused {
		t.Fatalf("unmatched program refused: %s", buf.String())
	}
	rc, refused := c.gateNewCmd("rm -rf /srv")
	if !refused || rc != 1 {
		t.Fatalf("ask match: rc %d refused %v", rc, refused)
	}
	e := decode(t, &buf)
	if e.Error == nil || e.Error.Code != output.CodePolicy || !strings.Contains(e.Error.Hint, "pairmux run") {
		t.Fatalf("envelope = %+v", e)
	}
}

func TestRefusedNewPreservesDeadTerminal(t *testing.T) {
	for _, action := range []string{"ask", "deny"} {
		t.Run(action, func(t *testing.T) {
			withPolicy(t, action+" refused\n")
			var buf bytes.Buffer
			c, pane, j := auditTerminal(t, &buf)
			pane.panes[0].Dead = true
			m := &killFake{fakeBuiltin: *pane.fakeBuiltin, backend: pane.Backend()}
			c.Mux = m
			prev := j.Dir + ".prev"
			if err := os.Mkdir(prev, 0o700); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{j.RawPath(): "current", filepath.Join(prev, "raw.log"): "older",
				filepath.Join(j.Dir, paneEnvFile): "leftover"}
			for path, value := range files {
				if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if rc := c.cmdNew([]string{"--name", "t", "--cmd", "refused"}); rc != 1 || decode(t, &buf).Error.Code != output.CodePolicy {
				t.Fatal(buf.String())
			}
			if len(m.calls) != 0 {
				t.Errorf("refused launch reclaimed the pane: %v", m.calls)
			}
			for path, value := range files {
				if b, err := os.ReadFile(path); err != nil || string(b) != value {
					t.Errorf("refused launch changed %s: %v", path, err)
				}
			}
		})
	}
}

func TestApproverRefusal(t *testing.T) {
	clearAgentEnv(t)
	old := approverStdinIsPerson
	t.Cleanup(func() { approverStdinIsPerson = old })
	approverStdinIsPerson = func() bool { return true }
	if why := approverRefusal(); why != "" {
		t.Fatalf("a person was refused: %s", why)
	}
	for _, k := range append([]string{ScopeEnv, NameEnv}, agentShellEnv...) {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, "1")
			if why := approverRefusal(); !strings.Contains(why, "$"+k) {
				t.Errorf("refusal with %s set = %q", k, why)
			}
		})
	}
	approverStdinIsPerson = func() bool { return false }
	if why := approverRefusal(); !strings.Contains(why, "stdin") {
		t.Errorf("refusal without a terminal = %q", why)
	}
}

func TestApproveRefusesAgents(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv("CLAUDECODE", "1")
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	if rc := c.cmdApprove([]string{"t"}); rc != 1 {
		t.Fatalf("rc = %d", rc)
	}
	e := decode(t, &buf)
	// The same wait the pending-approval reply teaches: it summons the human.
	if e.Error == nil || e.Error.Code != output.CodeHumanOnly ||
		!strings.HasPrefix(e.Error.Hint, "pairmux wait t --human --notify --timeout 600s ") {
		t.Fatalf("envelope = %+v", e)
	}
}

func TestNoteEnvelopeDecisions(t *testing.T) {
	tgt := &waitTarget{name: "t", peekHint: "pairmux peek t", term: &state.Terminal{}}
	e := noteEnvelope(tgt, core.Event{Type: core.EvNote, Decision: "denied", Text: "denied: x — no"}, true)
	if e.Status != "denied" || e.Output != "denied: x — no" || !strings.Contains(e.Next[0], "do NOT retry") {
		t.Errorf("denied = %+v", e)
	}
	e = noteEnvelope(tgt, core.Event{Type: core.EvNote, Decision: "approved", Text: "approved", CmdID: 4}, true)
	if e.Status != "approved" || e.Next[0] != "pairmux log t --cmd 4" {
		t.Errorf("approved = %+v", e)
	}
	e = noteEnvelope(tgt, core.Event{Type: core.EvNote, Text: "plain"}, true)
	if e.Status != "human-done" || e.Output != "plain" {
		t.Errorf("plain note = %+v", e)
	}
}

func TestOnNoteFollowsApprovedRun(t *testing.T) {
	dir := t.TempDir()
	j, _ := journal.Open(dir)
	tgt := &waitTarget{name: "t", peekHint: "pairmux peek t", j: j,
		term: &state.Terminal{Mode: core.ModeHooks, Meta: core.Meta{Shell: "/bin/bash"}}}
	now := time.Now()
	evs := []core.Event{
		{TS: now, Type: core.EvCmdStart, CmdID: 3, Offset: 120, Text: "git push --force"},
		{TS: now, Type: core.EvNote, Decision: "approved", CmdID: 3, Text: "approved by a human"},
	}
	if _, done := tgt.onNote(evs, evs[1], true); done {
		t.Fatal("an approved run ended the wait instead of being followed")
	}
	if tgt.completion == nil || tgt.completionFrom != 120 || tgt.completionFull != "pairmux log t --cmd 3" ||
		tgt.approved != "approved by a human" {
		t.Fatalf("follow state = %+v", tgt)
	}
	// A program terminal has no completion marks: report the decision instead.
	prog := &waitTarget{name: "p", peekHint: "pairmux peek p", j: j, term: &state.Terminal{}}
	if env, done := prog.onNote(evs, evs[1], true); !done || env.Status != "approved" {
		t.Fatalf("program terminal: done %v env %+v", done, env)
	}
}

func TestKeepFleetEventPendingApproval(t *testing.T) {
	only, canon, ok := parseStatusFilter("pending-approval,dead")
	if !ok || canon != "pending-approval,dead" {
		t.Fatalf("parse = %v %q %v", only, canon, ok)
	}
	req := &output.Approval{ID: "a1", Command: "rm -rf /"}
	cases := []struct {
		ev   output.Event
		keep bool
	}{
		{output.Event{Type: "changed", Terminal: &output.TerminalRow{Status: "idle", Approval: req}, Changes: []string{"approval"}}, true},
		{output.Event{Type: "added", Terminal: &output.TerminalRow{Status: "idle", Approval: req}}, true},
		{output.Event{Type: "changed", Terminal: &output.TerminalRow{Status: "idle", Approval: req}, Changes: []string{"notes"}}, false},
		{output.Event{Type: "changed", Terminal: &output.TerminalRow{Status: "idle"}, Changes: []string{"approval"}}, false},
		{output.Event{Type: "changed", Terminal: &output.TerminalRow{Status: "dead"}, Changes: []string{"status"}, From: "idle"}, true},
		{output.Event{Type: "removed"}, true},
	}
	for i, c := range cases {
		if got := keepFleetEvent(only, c.ev); got != c.keep {
			t.Errorf("case %d: keep = %v, want %v", i, got, c.keep)
		}
	}
	if got := rowChanges(output.TerminalRow{}, output.TerminalRow{Approval: req}); len(got) != 1 || got[0] != "approval" {
		t.Errorf("rowChanges = %v", got)
	}
	if got := rowChanges(output.TerminalRow{Approval: req}, output.TerminalRow{Approval: &output.Approval{ID: "a1"}}); len(got) != 0 {
		t.Errorf("same request id reported as a change: %v", got)
	}
}

func TestPolicyCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "policy")
	t.Setenv(policy.Env, path)
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)

	// An explicit path that does not exist yet is a refusal for run (fail
	// closed), but show says so and init creates it.
	if rc := c.cmdPolicy(nil); rc != 1 {
		t.Fatalf("show with a missing explicit policy: rc %d %s", rc, buf.String())
	}
	buf.Reset()
	if rc := c.cmdPolicy([]string{"init"}); rc != 0 {
		t.Fatalf("init: rc %d %s", rc, buf.String())
	}
	if e := decode(t, &buf); e.Status != "created" || e.Output != path {
		t.Fatalf("init = %+v", e)
	}
	if fi, err := os.Stat(path); err != nil || (fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/') {
		t.Fatalf("policy file = %v, %v", fi, err)
	}
	buf.Reset()
	if rc := c.cmdPolicy([]string{"init"}); rc != 1 {
		t.Fatalf("second init must not overwrite: rc %d", rc)
	}
	buf.Reset()
	if rc := c.cmdPolicy([]string{"check", "git push --force"}); rc != 0 {
		t.Fatalf("check: rc %d %s", rc, buf.String())
	}
	if e := decode(t, &buf); e.Status != "ask" || e.Approval == nil || !strings.HasPrefix(e.Approval.Source, path+":") {
		t.Fatalf("check = %+v", e)
	}
	buf.Reset()
	c.cmdPolicy([]string{"check", "rm -rf node_modules"})
	if e := decode(t, &buf); e.Status != "no-match" {
		t.Fatalf("check routine = %+v", e)
	}
	buf.Reset()
	if rc := c.cmdPolicy([]string{"check", "git", "push"}); rc != 1 {
		t.Fatalf("unquoted check: rc %d", rc)
	}
	buf.Reset()
	if rc := c.cmdPolicy([]string{"show"}); rc != 0 {
		t.Fatalf("show: rc %d", rc)
	}
	if e := decode(t, &buf); e.Status != "ok" || !strings.Contains(e.Output, "rule(s)") {
		t.Fatalf("show = %+v", e)
	}
}

func TestTUIApprovalDialog(t *testing.T) {
	n := node("w", 0, true, false)
	a := &tuiApp{collapsed: map[string]bool{}, nodes: []treeNode{n}, w: 120, h: 40}
	a.openApproval(&n)
	if a.mode == modeConfirm {
		t.Fatal("a terminal with nothing pending opened the dialog")
	}
	n.Approval = &output.Approval{ID: "abc", Kind: "run", Command: "rm  -rf /srv\x1b[2J", Action: "ask",
		Rule: `\brm\b`, Reason: "recursive delete", Source: "p:3", RequestedAt: time.Now().UTC().Format(time.RFC3339)}
	a.openApproval(&n)
	if a.mode != modeConfirm || a.confirm == nil || a.confirm.no == nil || a.confirm.yesText != "approve" {
		t.Fatalf("dialog = %+v", a.confirm)
	}
	body := strings.Join(a.confirm.body, "\n")
	if !strings.Contains(body, "rm  -rf /srv") || strings.Contains(body, "\x1b") ||
		!strings.Contains(body, `ask \brm\b`) || !strings.Contains(body, "recursive delete") {
		t.Fatalf("body must show the exact command, safely, with its rule:\n%s", body)
	}
	if hint := a.hintFor(n); !strings.Contains(hint[0].text, "y to approve or deny") {
		t.Errorf("hint = %+v", hint)
	}
	// n denies: it asks for a reason instead of cancelling.
	a.handleKey(tuiKey{name: "rune", r: 'n'})
	if a.mode != modeForm || a.form == nil || !strings.HasPrefix(a.form.title, "Deny") {
		t.Fatalf("n did not open the deny form: mode %v form %+v", a.mode, a.form)
	}
}

func TestDropApprovalClearsRequest(t *testing.T) {
	dir := t.TempDir()
	if err := approval.Save(dir, &approval.Request{ID: "x", Kind: approval.KindRun, Command: "c"}); err != nil {
		t.Fatal(err)
	}
	dropApproval(dir)
	if approval.Pending(dir) {
		t.Fatal("kill left the request pending")
	}
}

func TestAgentContext(t *testing.T) {
	clearAgentEnv(t)
	if k, ok := agentContext(); ok {
		t.Fatalf("clean env reported as agent via %s", k)
	}
	for _, k := range append([]string{ScopeEnv, NameEnv}, agentShellEnv...) {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, "1")
			if got, ok := agentContext(); !ok || got != k {
				t.Errorf("agentContext() = %q, %v", got, ok)
			}
		})
	}
}

func TestNoteEnvelopeWithdrawn(t *testing.T) {
	tgt := &waitTarget{name: "t", peekHint: "pairmux peek t", term: &state.Terminal{}}
	e := noteEnvelope(tgt, core.Event{Type: core.EvNote, Decision: "withdrawn", Text: "withdrawn by an agent ($CLAUDECODE): x"}, true)
	if e.Status != "withdrawn" || !strings.Contains(e.Next[0], "not refused by the human") {
		t.Errorf("withdrawn = %+v", e)
	}
}

func TestRequestedAgo(t *testing.T) {
	at := time.Now().Add(-12*time.Minute - 5*time.Second).UTC().Format(time.RFC3339)
	if got := requestedAgo(at); got != "requested 12m ago" {
		t.Errorf("requestedAgo = %q", got)
	}
	if got := requestedAgo("garbage"); got != "" {
		t.Errorf("requestedAgo(garbage) = %q", got)
	}
}

type tellReplayMux struct {
	fakeBuiltin
	pasted    []string
	keys      []string
	showPaste bool
	screen    string
}

func (m *tellReplayMux) SendPaste(_ string, text string) (bool, error) {
	m.pasted = append(m.pasted, text)
	if m.showPaste {
		m.screen = "❯ " + text + "\n"
	}
	return true, nil
}

func (m *tellReplayMux) SendKeys(_ string, keys ...string) error {
	m.keys = append(m.keys, keys...)
	return nil
}

func (m *tellReplayMux) CapturePane(string, int) (string, error) {
	return m.screen, nil
}

func TestApproveReplaysHeldTell(t *testing.T) {
	clearAgentEnv(t)
	oldTTY := approverStdinIsPerson
	t.Cleanup(func() { approverStdinIsPerson = oldTTY })
	approverStdinIsPerson = func() bool { return true }
	withPolicy(t, "ask deploy\n")

	setup := func(t *testing.T, showPaste bool) (*Ctx, *bytes.Buffer, *tellReplayMux, *journal.Journal) {
		t.Helper()
		var buf bytes.Buffer
		c := builtinCtx(t, &buf, "worker")
		m := &tellReplayMux{fakeBuiltin: *c.Mux.(*fakeBuiltin), showPaste: showPaste, screen: "❯ \n"}
		c.Mux = m
		j, err := journal.Open(c.terminalDir("worker"))
		if err != nil {
			t.Fatal(err)
		}
		if err := j.WriteMeta(core.Meta{Name: "worker", PaneID: "%0", Socket: c.Mux.SocketName(),
			Agent: "claude", AgentHooks: hooksActive}); err != nil {
			t.Fatal(err)
		}
		return c, &buf, m, j
	}

	t.Run("busy recheck then brief paste and enter", func(t *testing.T) {
		c, buf, m, j := setup(t, true)
		if rc := c.cmdTell([]string{"worker", "deploy to staging"}, false); rc != 0 {
			t.Fatalf("tell rc=%d %s", rc, buf.String())
		}
		if e := decode(t, buf); e.Status != "pending-approval" {
			t.Fatalf("tell = %+v", e)
		}
		req, err := approval.Load(j.Dir)
		if err != nil || req == nil || req.Tell == nil {
			t.Fatalf("stored request = %+v, %v", req, err)
		}
		// Agent becomes busy while approval is pending: approve must hold off.
		if err := j.AppendEvent(core.Event{Type: core.EvTurnStart}); err != nil {
			t.Fatal(err)
		}
		buf.Reset()
		if rc := c.cmdApprove([]string{"worker"}); rc != 1 {
			t.Fatalf("approve while busy rc=%d %s", rc, buf.String())
		}
		if e := decode(t, buf); e.Error == nil || e.Error.Code != output.CodeBusy || !approval.Pending(j.Dir) || len(m.pasted) != 0 {
			t.Fatalf("busy approve = %+v, pending=%v, pasted=%d", e, approval.Pending(j.Dir), len(m.pasted))
		}
		// Turn finishes: approve now replays via bracketed paste with brief + Enter.
		if err := j.AppendEvent(core.Event{Type: core.EvTurnEnd}); err != nil {
			t.Fatal(err)
		}
		buf.Reset()
		if rc := c.cmdApprove([]string{"worker"}); rc != 0 {
			t.Fatalf("approve rc=%d %s", rc, buf.String())
		}
		if e := decode(t, buf); e.Status != "approved" {
			t.Fatalf("approve = %+v", e)
		}
		if len(m.pasted) != 1 || !strings.HasPrefix(m.pasted[0], tellBrief("worker")) || !strings.HasSuffix(m.pasted[0], "deploy to staging") {
			t.Fatalf("pasted = %q", m.pasted)
		}
		if len(m.keys) != 1 || m.keys[0] != "Enter" {
			t.Fatalf("keys = %v, want [Enter]", m.keys)
		}
		evs, _ := j.Events()
		foundSent := false
		for _, ev := range evs {
			if ev.Type == core.EvSent && ev.Text == "tell+brief" {
				foundSent = true
			}
		}
		if !foundSent {
			t.Fatalf("expected EvSent tell+brief in %+v", evs)
		}
	})

	t.Run("invisible paste skips enter and warns", func(t *testing.T) {
		c, buf, m, j := setup(t, false)
		if rc := c.cmdTell([]string{"worker", "deploy to staging"}, false); rc != 0 {
			t.Fatalf("tell rc=%d %s", rc, buf.String())
		}
		buf.Reset()
		if rc := c.cmdApprove([]string{"worker"}); rc != 0 {
			t.Fatalf("approve rc=%d %s", rc, buf.String())
		}
		e := decode(t, buf)
		if len(m.pasted) != 1 || len(m.keys) != 0 {
			t.Fatalf("pasted=%d keys=%v, want 1 paste and no Enter", len(m.pasted), m.keys)
		}
		if !strings.Contains(e.Output, "Enter was NOT pressed") {
			t.Fatalf("approve output should warn about unsubmitted paste: %+v", e)
		}
		evs, _ := j.Events()
		foundUnsub := false
		for _, ev := range evs {
			if ev.Type == core.EvSent && ev.Text == "tell+brief+unsubmitted" {
				foundUnsub = true
			}
		}
		if !foundUnsub {
			t.Fatalf("expected EvSent tell+brief+unsubmitted in %+v", evs)
		}
	})
}
