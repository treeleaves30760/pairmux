package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// Hooked terminals with real journals and no processes or sockets.
func gatherCtx(t *testing.T, names ...string) (*Ctx, *bytes.Buffer) {
	t.Helper()
	withPolicy(t, "")
	c, buf := heldCtx(t, t.TempDir(), names...)
	for _, name := range names {
		j, err := journal.Open(c.terminalDir(name))
		if err != nil {
			t.Fatal(err)
		}
		if err := j.WriteMeta(core.Meta{Name: name, Socket: c.Mux.SocketName(), Mode: core.ModeSentinel,
			PaneID: "%" + name, Agent: agents.Claude, AgentHooks: hooksActive}); err != nil {
			t.Fatal(err)
		}
	}
	return c, buf
}

func gatherEvents(t *testing.T, c *Ctx, name string, events ...core.Event) {
	t.Helper()
	j := &journal.Journal{Dir: c.terminalDir(name)}
	for _, ev := range events {
		if err := j.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
}

func checkRows(t *testing.T, e output.Envelope, want string) {
	t.Helper()
	var got []string
	for _, r := range e.Results {
		got = append(got, r.Terminal+"="+r.Status)
	}
	if strings.Join(got, " ") != want {
		t.Fatalf("rows = %v, want %s (status %s, next %q)", got, want, e.Status, e.Next)
	}
}

func TestGatherAlreadyAnsweredInNameOrder(t *testing.T) {
	c, buf := gatherCtx(t, "a", "b")
	gatherEvents(t, c, "a", evs(core.EvSent, core.EvTurnStart, core.EvTurnEnd)...)
	if err := recordTurn(c.terminalDir("b"), agents.Claude, agents.Signal{
		Kind: agents.TurnEnd, Message: strings.Repeat("b", turnOutputMax+100),
	}); err != nil {
		t.Fatal(err)
	}
	// Reading a turn doesn't answer it. Only another send does.
	for range 2 {
		buf.Reset()
		if rc := c.cmdWait([]string{"b,a", "a", "b", "--turn", "--all", "--timeout", "0s"}); rc != 0 {
			t.Fatal(buf.String())
		}
		e := decode(t, buf)
		checkRows(t, e, "b=turn-end a=turn-end")
		a, b := e.Results[1], e.Results[0]
		if !e.OK || e.Status != "gathered" || e.Terminal != "" || len(e.Next) != 0 ||
			a.DurationMS == nil || *a.DurationMS != 1000 || a.Output != "turn_end" ||
			b.Truncated == nil || b.Truncated.GetFull == "" || b.Truncated.OmittedBytes <= 0 {
			t.Errorf("unexpected gather: status %s, duration %v, truncation %+v", e.Status, a.DurationMS, b.Truncated)
		}
	}
}

func TestGatherStopsButFinishesTheSweep(t *testing.T) {
	for _, status := range []string{"blocked", "turn-failed", "dead", "timeout"} {
		t.Run(status, func(t *testing.T) {
			c, buf := gatherCtx(t, "first", "in", "out", "also")
			c.aliases = map[string]string{"first": "team/first", "in": "team/in", "out": "team/out", "also": "team/also"}
			gatherEvents(t, c, "in", core.Event{Type: core.EvTurnEnd, Text: "ready"})
			gatherEvents(t, c, "out", evs(core.EvTurnEnd, core.EvSent)...)
			wantFirst, wantName, retry, timeout := status, "team/first", "team/out,team/also", "2s"
			switch status {
			case "blocked":
				gatherEvents(t, c, "first", core.Event{Type: core.EvTurnBlocked, Text: "May I?"})
			case "turn-failed":
				gatherEvents(t, c, "first", core.Event{Type: core.EvTurnEnd, Reason: "interrupted"})
			case "dead":
				c.Mux.(*fakeBuiltin).panes[0].Dead = true
			case "timeout":
				timeout, wantFirst, wantName, retry = "10ms", "waiting", "", "team/first,"+retry
			}
			if rc := c.cmdWait([]string{"first,in", "out,also", "--turn", "--all", "--timeout", timeout}); rc != 0 {
				t.Fatal(buf.String())
			}
			e := decode(t, buf)
			checkRows(t, e, "team/first="+wantFirst+" team/in=turn-end team/out=waiting team/also=waiting")
			if !e.OK || e.Status != status || e.Terminal != wantName || e.Results[1].Output != "ready" ||
				!strings.Contains(strings.Join(e.Next, "|"), "pairmux wait "+retry+" --turn --all --timeout") {
				t.Fatalf("unexpected result: %+v", e)
			}
			if status == "blocked" && (e.Results[0].Output != "May I?" ||
				!strings.Contains(strings.Join(e.Results[0].Next, "|"), "peek team/first --screen")) {
				t.Errorf("lost prompt or path: %+v", e.Results[0])
			}
			if status == "timeout" && !strings.HasSuffix(e.Next[0], "20ms") {
				t.Errorf("wrong retry deadline: %q", e.Next)
			}
		})
	}
}

type gatherLister struct {
	*fakeBuiltin
	calls     int
	onRefresh func()
}

func (m *gatherLister) ListManaged() ([]mux.PaneInfo, error) {
	m.calls++
	if m.calls > 1 {
		m.onRefresh()
		return m.panes[1:], nil
	}
	return m.panes, nil
}

func TestGatherOneLivenessPollPerLayer(t *testing.T) {
	names := strings.Fields("a b c d e f g h i j")
	c, buf := gatherCtx(t, names...)
	m := &gatherLister{fakeBuiltin: c.Mux.(*fakeBuiltin)}
	c.Mux = m
	m.onRefresh = func() {
		// Simulate an answer arriving as another terminal disappears.
		j := &journal.Journal{Dir: c.terminalDir("b")}
		release, err := j.AcquireWriteLock()
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		gatherEvents(t, c, "b", core.Event{Type: core.EvTurnEnd, Text: "during wait"})
	}
	if rc := c.cmdWait(append(names, "--turn", "--all", "--timeout", "5s")); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	checkRows(t, e, "a=dead b=turn-end c=waiting d=waiting e=waiting f=waiting g=waiting h=waiting i=waiting j=waiting")
	if e.Status != "dead" || e.Terminal != "a" || m.calls != 2 {
		t.Fatalf("status %s on %s after %d listings", e.Status, e.Terminal, m.calls)
	}
}

func TestGatherDoneRetainsEachCompletion(t *testing.T) {
	root := t.TempDir()
	heldTerm(t, root, "one", finishedNoC, true)
	heldTerm(t, root, "two", strings.Replace(finishedWithC, "D;0", "D;3", 1), true)
	heldTerm(t, root, "three", idlePrompt, false)
	c, buf := heldCtx(t, root, "one", "two", "three")
	gatherEvents(t, c, "two", core.Event{Type: core.EvNote, Text: "check stderr"})
	if rc := c.cmdWait([]string{"one,two,three", "--done", "--all", "--timeout", "0s"}); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	checkRows(t, e, "one=done two=done three=waiting")
	if e.Status != "timeout" || len(e.Next) != 1 || e.Next[0] != "pairmux wait three --done --timeout 0s" ||
		!strings.Contains(e.Results[0].Output, "late") || e.Results[1].ExitCode == nil || *e.Results[1].ExitCode != 3 ||
		strings.Join(e.Results[1].Notes, "") != "check stderr" {
		t.Fatalf("unexpected result: %+v", e)
	}
	for _, n := range []string{"one", "two"} {
		if _, pending, err := (&journal.Journal{Dir: c.terminalDir(n)}).PendingCmd(); pending || err != nil {
			t.Errorf("%s: pending %t, err %v", n, pending, err)
		}
	}
}

func TestGatherRequiresOneConditionAndLayer(t *testing.T) {
	for _, args := range []string{
		"a --all --turn", "a,a --all --done", "a,b --all", "a,b --all --turn --done",
		"a,b --all --turn --notify", "a,b --all --done --human", "a,b --all --turn --note",
		"a,b --all --turn --idle 5", "a,b --all --stable 10", "a,b --all --pattern foo",
		"branch/a,b --all --turn", "a,branch/b --all --turn", "a,../peer --all --turn",
	} {
		t.Run(args, func(t *testing.T) {
			c, buf := gatherCtx(t, "a", "b")
			rc := c.cmdWait(append(strings.Fields(args), "--timeout", "0s"))
			if e := decode(t, buf); rc == 0 || e.Error == nil || e.Error.Code != output.CodeBadArgs || e.Error.Hint == "" {
				t.Fatalf("rc=%d %+v", rc, e)
			}
		})
	}
	for _, args := range []string{"wait peer,owner --all --turn", "ask peer,owner hello", "tell peer,owner hello"} {
		c, buf := scopedCtx(t, t.TempDir(), "top", "top", "worker")
		rc, refused := c.enforceScope(strings.Fields(args))
		if e := decode(t, buf); !refused || rc != 1 || e.Error == nil || e.Error.Code != output.CodeScope {
			t.Fatalf("%s: rc=%d %+v", args, rc, e)
		}
	}
}

// Each pane records its own received messages and answers on Enter.
type deliveryPanes struct {
	*fakeBuiltin
	mu       sync.Mutex
	messages map[string][]string
	ctx      *Ctx
}

func (p *deliveryPanes) SendLiteral(id, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messages[id] = append(p.messages[id], text)
	return nil
}

func (p *deliveryPanes) SendKeys(id string, keys ...string) error {
	name := strings.TrimPrefix(id, "%")
	j := &journal.Journal{Dir: p.ctx.terminalDir(name)}
	return j.AppendEvent(core.Event{Type: core.EvTurnEnd, Text: "reply from " + name})
}

func deliveryCtx(t *testing.T) (*Ctx, *bytes.Buffer, *deliveryPanes) {
	t.Helper()
	c, buf := gatherCtx(t, "a", "b")
	m := &deliveryPanes{fakeBuiltin: c.Mux.(*fakeBuiltin), ctx: c, messages: map[string][]string{}}
	c.Mux = m
	return c, buf, m
}

func TestTellSeveralAndAsk(t *testing.T) {
	c, buf, panes := deliveryCtx(t)
	path := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(path, []byte("shared\nbrief"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rc := c.cmdTell([]string{"b,a,b", "--file", path}, false); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	checkRows(t, e, "b=delivered a=delivered")
	if e.Status != "delivered" || !strings.Contains(strings.Join(e.Next, "|"), "wait b,a --turn --all") {
		t.Fatal(buf.String())
	}
	buf.Reset()
	if rc := c.cmdTell([]string{"a", "b", "--timeout", "0s", "--", "two", "words", "--steer"}, true); rc != 0 {
		t.Fatal(buf.String())
	}
	e = decode(t, buf)
	checkRows(t, e, "a=turn-end b=turn-end")
	if e.Status != "gathered" || e.Results[0].Output != "reply from a" || e.Results[1].Output != "reply from b" {
		t.Fatal(buf.String())
	}
	for _, n := range []string{"a", "b"} {
		msg := panes.messages["%"+n]
		if len(msg) != 2 || msg[0] != tellBrief(n)+"shared\nbrief" || msg[1] != "two words --steer" {
			t.Errorf("messages on %s: %q", n, msg)
		}
	}
	// A word that could be another name is still part of a single message.
	buf.Reset()
	if rc := c.cmdTell([]string{"a", "b", "and", "friends"}, true); rc != 0 {
		t.Fatal(buf.String())
	}
	if e := decode(t, buf); len(e.Results) != 0 || e.Output != "reply from a" ||
		panes.messages["%a"][2] != "b and friends" || len(panes.messages["%b"]) != 2 {
		t.Fatalf("single ask: %+v, %v", e, panes.messages)
	}
}

func TestTellSeveralBusyAndMissing(t *testing.T) {
	c, buf, panes := deliveryCtx(t)
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnBlocked, Text: "permission"})
	rc := c.cmdTell([]string{"a,missing,b", "--timeout", "0s", "--no-brief", "brief"}, true)
	e := decode(t, buf)
	checkRows(t, e, "a=error missing=error b=turn-end")
	if rc != 1 || e.OK || e.Error == nil || e.Error.Code != output.CodeBusy ||
		e.Results[1].Error.Code != output.CodeNoTerminal || e.Results[2].Output != "reply from b" ||
		len(panes.messages["%a"]) != 0 || strings.Join(panes.messages["%b"], "") != "brief" {
		t.Fatalf("rc=%d %+v, messages %v", rc, e, panes.messages)
	}
	buf.Reset()
	if rc := c.cmdTell([]string{"a", "b", "--steer", "--", "new task"}, false); rc != 0 {
		t.Fatal(buf.String())
	}
	checkRows(t, decode(t, buf), "a=sent b=sent")
	if panes.messages["%a"][0] != tellBrief("a")+"new task" || panes.messages["%b"][1] != "new task" {
		t.Errorf("briefs: %v", panes.messages)
	}
}

func TestTellSeveralPolicyAndFreeze(t *testing.T) {
	c, buf, panes := deliveryCtx(t)
	withPolicy(t, testPolicy)
	rc := c.cmdTell([]string{"a,b", "sudo test"}, false)
	e := decode(t, buf)
	checkRows(t, e, "a=error b=error")
	if rc != 1 || e.OK || e.Error.Code != output.CodePolicy || e.Results[1].Approval == nil || len(panes.messages) != 0 {
		t.Fatal(buf.String())
	}
	buf.Reset()
	rc = c.cmdTell([]string{"a", "git push --force"}, false)
	if e := decode(t, buf); rc != 0 || e.Status != "pending-approval" {
		t.Fatal(buf.String())
	}
	buf.Reset()
	rc = c.cmdTell([]string{"a,b", "--steer", "safe"}, false)
	e = decode(t, buf)
	checkRows(t, e, "a=pending-approval b=sent")
	if rc != 1 || e.Error.Code != output.CodeBusy || len(panes.messages["%a"]) > 0 || len(panes.messages["%b"]) != 1 {
		t.Fatal(buf.String())
	}

	c, buf, panes = deliveryCtx(t)
	withPolicy(t, testPolicy)
	rc = c.cmdTell([]string{"a,b", "git push --force", "--timeout", "0s"}, true)
	e = decode(t, buf)
	checkRows(t, e, "a=pending-approval b=pending-approval")
	if rc != 0 || !e.OK || e.Status != "pending-approval" || e.Terminal != "a" ||
		e.Approval == nil || e.Approval.ID == "" || e.Approval.ID != e.Results[0].Approval.ID ||
		e.Results[0].Approval.ID == e.Results[1].Approval.ID || len(panes.messages) != 0 {
		t.Fatal(buf.String())
	}
}

func TestGatherText(t *testing.T) {
	c, buf := gatherCtx(t, "a", "b", "c")
	c.JSON = false
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnEnd, Text: "answer\x1b[2J"})
	gatherEvents(t, c, "b", core.Event{Type: core.EvTurnBlocked, Text: "May I?"})
	if rc := c.cmdWait([]string{"a,b,c", "--all", "--turn", "--timeout", "1s"}); rc != 0 {
		t.Fatal(buf.String())
	}
	got := buf.String()
	for _, want := range []string{"turn-end  terminal=a", "answer", "May I?", "pairmux peek b --screen",
		"waiting  terminal=c", "pairmux wait c --turn --timeout 1s"} {
		if strings.Count(got, want) != 1 {
			t.Errorf("want %q once in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") || strings.Contains(got, "pairmux ask a") {
		t.Errorf("unsafe or redundant text:\n%s", got)
	}
}

func TestTellSeveralStdinAndPaths(t *testing.T) {
	c, buf, panes := deliveryCtx(t)
	c.aliases = map[string]string{"a": "team/a", "b": "team/b"}
	old := tellStdin
	t.Cleanup(func() { tellStdin = old })
	tellStdin = strings.NewReader("one\r\nmessage")
	if rc := c.cmdTell([]string{"a,b", "--file", "-"}, false); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	checkRows(t, e, "team/a=delivered team/b=delivered")
	if !strings.Contains(strings.Join(e.Next, "|"), "wait team/a,team/b --turn --all") ||
		panes.messages["%a"][0] != tellBrief("team/a")+"one\nmessage" || panes.messages["%b"][0] != tellBrief("team/b")+"one\nmessage" {
		t.Fatalf("reply %s, pastes %v", buf.String(), panes.messages)
	}
}

func TestTellSeveralRejectsAmbiguousOrMixedTargetsBeforeSending(t *testing.T) {
	for _, args := range [][]string{{"a,", "b", "message"}, {"a,group/b", "message"}, {"group/a,b", "message"}, {"a,b", "--file", "-", "--", "message"}} {
		c, buf, panes := deliveryCtx(t)
		rc := c.cmdTell(args, false)
		if e := decode(t, buf); rc == 0 || e.Error == nil || e.Error.Code != output.CodeBadArgs || len(panes.messages) != 0 {
			t.Fatalf("%v: rc=%d %+v, pastes %v", args, rc, e, panes.messages)
		}
	}
}

func TestGatherMixedHookCoverage(t *testing.T) {
	c, buf := gatherCtx(t, "a", "b")
	termAt(t, c.StateDir, "b", "", "plain", false)
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnEnd, Text: "from hook"})
	c.Mux = &gatherScreen{fakeBuiltin: c.Mux.(*fakeBuiltin)}
	c.asking = true
	if rc := c.cmdWait([]string{"a,b", "--turn", "--all", "--timeout", "6s"}); rc != 0 {
		t.Fatal(buf.String())
	}
	e := decode(t, buf)
	checkRows(t, e, "a=turn-end b=stable")
	if e.Status != "gathered" || e.Results[1].Output != "plain screen" ||
		!strings.Contains(strings.Join(e.Results[1].Next, "|"), "reports no turns") {
		t.Fatal(buf.String())
	}
}

type gatherScreen struct{ *fakeBuiltin }

func (m *gatherScreen) CapturePane(id string, history int) (string, error) {
	return "plain screen\n", nil
}

// A worker can disappear, journal and all, while another is still taking
// the brief. We know it existed because we already delivered to it.
func TestGatherDisappearedAfterDelivery(t *testing.T) {
	c, buf := gatherCtx(t, "in", "out")
	gatherEvents(t, c, "in", core.Event{Type: core.EvTurnEnd, Text: "ready"})
	rows := []output.Envelope{
		{Terminal: "gone", Status: "delivered"},
		{Terminal: "in", Status: "delivered"},
		{Terminal: "out", Status: "sent"},
		{Terminal: "busy", Status: "error", Error: &output.ErrInfo{Code: output.CodeBusy}},
	}
	rc := c.gather([]string{"gone", "in", "out", "busy"}, rows, true, 0)
	e := decode(t, buf)
	checkRows(t, e, "gone=dead in=turn-end out=waiting busy=error")
	if rc != 1 || e.OK || e.Error == nil || e.Error.Code != output.CodeBusy || e.Status != "dead" ||
		e.Terminal != "gone" || e.Results[1].Output != "ready" ||
		!strings.Contains(strings.Join(e.Next, "|"), "pairmux wait out --turn --timeout 0s") {
		t.Fatalf("rc=%d %+v", rc, e)
	}
}

func TestGatherDoneAll(t *testing.T) {
	root := t.TempDir()
	heldTerm(t, root, "one", finishedNoC, true)
	heldTerm(t, root, "two", finishedWithC, true)
	c, buf := heldCtx(t, root, "one", "two")
	rc := c.cmdWait([]string{"two", "one", "--all", "--done", "--timeout", "0s"})
	e := decode(t, buf)
	checkRows(t, e, "two=done one=done")
	if rc != 0 || !e.OK || e.Status != "gathered" || len(e.Next) != 0 {
		t.Fatalf("rc=%d %+v", rc, e)
	}
}

type gatherFaultMux struct {
	*fakeBuiltin
	failList, calls int
}

func (m *gatherFaultMux) ListManaged() ([]mux.PaneInfo, error) {
	m.calls++
	if m.calls == m.failList {
		return nil, errors.New("temporary listing failure")
	}
	return m.panes, nil
}

func (m *gatherFaultMux) CapturePane(string, int) (string, error) {
	return "", errors.New("temporary capture failure")
}

func TestGatherRetainsRowsOnWaitError(t *testing.T) {
	for _, step := range []string{"initial list", "arm", "refresh", "poll"} {
		t.Run(step, func(t *testing.T) {
			c, buf := gatherCtx(t, "a", "b", "c")
			m := &gatherFaultMux{fakeBuiltin: c.Mux.(*fakeBuiltin)}
			c.Mux = m
			gatherEvents(t, c, "a", core.Event{Type: core.EvTurnEnd, Text: "ready"})
			want, terminal, code, retry := "a=turn-end b=waiting c=waiting", "", output.CodeTmux, "b,c"
			switch step {
			case "initial list":
				m.failList = 1
				want, retry = "a=delivered b=sent c=delivered", "a,b,c"
			case "arm":
				terminal, code = "b", output.CodeInternal
				dir := c.terminalDir("b")
				if err := os.Rename(dir, dir+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dir, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			case "refresh":
				m.failList = 2
			case "poll":
				terminal = "b"
				termAt(t, c.StateDir, "b", "", "screen", false)
			}
			rows := []output.Envelope{
				{Terminal: "a", Status: "delivered"},
				{Terminal: "b", Status: "sent"},
				{Terminal: "c", Status: "delivered"},
			}
			rc := c.gather([]string{"a", "b", "c"}, rows, true, 3*time.Second)
			e := decode(t, buf)
			checkRows(t, e, want)
			if rc != 1 || e.OK || e.Status != "error" || e.Terminal != terminal || e.Error == nil ||
				e.Error.Code != code || len(e.Next) != 1 || e.Next[0] != "pairmux wait "+retry+" --turn --all --timeout 3s" {
				t.Fatalf("rc=%d %s", rc, buf)
			}
			if step != "initial list" && e.Results[0].Output != "ready" {
				t.Fatalf("lost answer: %s", buf)
			}
			for _, r := range e.Results {
				if (r.Error != nil) != (r.Terminal == terminal) || r.Error != nil && r.Error.Code != code {
					t.Fatalf("misattributed error: %+v", r)
				}
			}
		})
	}
}

func TestGatherSettlesReportedShellOnRefreshError(t *testing.T) {
	root := t.TempDir()
	heldTerm(t, root, "one", finishedWithC, true)
	heldTerm(t, root, "two", idlePrompt, false)
	c, buf := heldCtx(t, root, "one", "two")
	c.Mux = &gatherFaultMux{fakeBuiltin: c.Mux.(*fakeBuiltin), failList: 2}
	rc := c.cmdWait([]string{"one,two", "--done", "--all", "--timeout", "4s"})
	e := decode(t, buf)
	checkRows(t, e, "one=done two=waiting")
	if rc != 1 || e.Status != "error" || !strings.Contains(e.Results[0].Output, "late") ||
		strings.Join(e.Next, "|") != "pairmux wait two --done --timeout 4s" {
		t.Fatalf("rc=%d %s", rc, buf)
	}
	if _, pending, err := (&journal.Journal{Dir: c.terminalDir("one")}).PendingCmd(); pending || err != nil {
		t.Fatalf("reported command still pending: %t, err %v", pending, err)
	}
}

func TestTellFileRejectsPositionalMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(path, []byte("one brief"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ask := range []bool{false, true} {
		for _, word := range []string{"b", "missing"} {
			c, buf, panes := deliveryCtx(t)
			rc := c.cmdTell([]string{"a", word, "--file", path}, ask)
			e := decode(t, buf)
			if rc != 1 || e.Error == nil || e.Error.Code != output.CodeBadArgs ||
				e.Error.Message != "give the message as arguments or with --file, not both" || len(panes.messages) != 0 {
				t.Errorf("ask=%t word=%s rc=%d pastes=%d %s", ask, word, rc, len(panes.messages), buf)
			}
		}
	}
	c, buf, panes := deliveryCtx(t)
	if rc := c.cmdTell([]string{"a", "b", "--file", path, "--"}, false); rc != 0 || len(panes.messages) != 2 {
		t.Fatalf("explicitly closed name list: %s", buf)
	}
}

func TestAskFailedDeliveryAndTimeout(t *testing.T) {
	c, buf := gatherCtx(t, "b")
	rc := c.cmdTell([]string{"missing,b", "--steer", "--timeout", "0s", "hello"}, true)
	e := decode(t, buf)
	checkRows(t, e, "missing=error b=waiting")
	if rc != 1 || e.OK || e.Status != "timeout" || e.Error == nil || e.Error.Code != output.CodeNoTerminal ||
		len(e.Next) != 2 || e.Next[0] != e.Results[0].Error.Hint || e.Next[1] != "pairmux wait b --turn --timeout 0s" {
		t.Fatalf("rc=%d %s", rc, buf)
	}
}

func TestSingleAskForwardsOnlyExplicitTimeout(t *testing.T) {
	for _, timeout := range []string{"", "90s"} {
		c, buf, _ := deliveryCtx(t)
		var wait flagSpec
		parsedSpec = func(spec flagSpec) {
			if spec.bools["turn"] != nil {
				wait = spec
			}
		}
		t.Cleanup(func() { parsedSpec = nil })
		args := []string{"a", "hello"}
		if timeout != "" {
			args = append(args, "--timeout", timeout)
		}
		rc := c.cmdTell(args, true)
		parsedSpec = nil
		e := decode(t, buf)
		if rc != 0 || e.Status != "turn-end" || len(e.Results) != 0 || !wait.seen["turn"] ||
			wait.seen["timeout"] != (timeout != "") || *wait.vals["timeout"] != timeout {
			t.Errorf("timeout=%q wait flags=%v rc=%d %s", timeout, wait.seen, rc, buf)
		}
	}
}
