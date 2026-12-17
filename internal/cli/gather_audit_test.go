package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// Only pane a has a broken index. Record Enter independently of the fake
// agent's own journal write, which would also fail there.
type auditDelivery struct {
	*deliveryPanes
	dialog   bool
	enteredA bool
}

func (m *auditDelivery) SendPaste(id, text string) (bool, error) {
	return m.dialog && id == "%a", m.SendLiteral(id, text)
}

func (m *auditDelivery) SendKeys(id string, keys ...string) error {
	if id == "%a" {
		m.enteredA = true
	}
	return m.deliveryPanes.SendKeys(id, keys...)
}

func TestGatherPasteJournalFailure(t *testing.T) {
	for _, verb := range []string{"tell", "ask"} {
		t.Run(verb, func(t *testing.T) {
			c, buf, panes := deliveryCtx(t)
			m := &auditDelivery{deliveryPanes: panes}
			c.Mux = m
			breakIndex(t, &journal.Journal{Dir: c.terminalDir("a")})
			rc := c.dispatch([]string{verb, "a,b", "message"})
			e := decode(t, buf)
			want := "delivered"
			if verb == "ask" {
				want = "turn-end"
			}
			checkRows(t, e, "a=error b="+want)
			r := e.Results[0]
			if rc != 1 || m.enteredA || len(m.messages["%a"]) != 1 || r.Error == nil || r.Error.Code != output.CodeInternal || !strings.Contains(r.Error.Message, "Enter") || !strings.Contains(strings.Join(r.Next, " "), "peek a --screen") {
				t.Fatalf("rc=%d Enter=%v %s", rc, m.enteredA, buf)
			}
		})
	}
}

func TestGatherPasteWarning(t *testing.T) {
	c, buf, panes := deliveryCtx(t)
	m := &auditDelivery{deliveryPanes: panes, dialog: true}
	c.Mux = m
	breakIndex(t, &journal.Journal{Dir: c.terminalDir("a")})
	rc := c.cmdTell([]string{"a,b", "message", "--timeout", "0s"}, true)
	e := decode(t, buf)
	checkRows(t, e, "a=pasted b=turn-end")
	if rc != 0 || m.enteredA || !strings.Contains(strings.Join(e.Results[0].Next, " "), "could not record unsubmitted paste for a") || strings.Contains(strings.Join(e.Results[1].Next, " "), "journal:") {
		t.Fatalf("rc=%d Enter=%v %s", rc, m.enteredA, buf)
	}
}

func holdForGather(t *testing.T, c *Ctx, name string) {
	t.Helper()
	if err := approval.Save(c.terminalDir(name), &approval.Request{ID: "original-" + name, Kind: approval.KindSend, Command: "held", Enter: true, PaneID: "%" + name, RequestedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func TestGatherExistingApproval(t *testing.T) {
	for _, verb := range []string{"tell", "ask"} {
		t.Run(verb, func(t *testing.T) {
			c, buf, panes := deliveryCtx(t)
			holdForGather(t, c, "a")
			rc := c.dispatch([]string{verb, "a,b", "new message"})
			e := decode(t, buf)
			want := "delivered"
			if verb == "ask" {
				want = "turn-end"
			}
			checkRows(t, e, "a=pending-approval b="+want)
			r := e.Results[0]
			if rc != 1 || e.Status != "error" || e.Error == nil || e.Error.Code != output.CodeBusy || r.Error == nil || r.Error.Code != output.CodeBusy || r.Approval == nil || r.Approval.ID != "original-a" || !strings.Contains(strings.Join(r.Next, " "), "wait a --human") || len(panes.messages["%a"]) != 0 || len(panes.messages["%b"]) != 1 {
				t.Fatalf("rc=%d messages=%v %s", rc, panes.messages, buf)
			}
		})
	}
}

func TestGatherDeliveryWarnings(t *testing.T) {
	c, buf := gatherCtx(t, "a", "b")
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnEnd, Text: "answer"})
	rows := []output.Envelope{}
	for _, name := range []string{"a", "b", "gone"} {
		rows = append(rows, output.Envelope{Terminal: name, Status: "sent", Next: []string{"still awaiting confirmation", journalWarning(name, "input marker", os.ErrClosed)}})
	}
	c.gather([]string{"a", "b", "gone"}, rows, true, 0)
	e := decode(t, buf)
	checkRows(t, e, "a=turn-end b=waiting gone=dead")
	if strings.Contains(strings.Join(e.Results[0].Next, " "), "still awaiting confirmation") {
		t.Error("a completed answer still asks for delivery confirmation")
	}
	for _, r := range e.Results {
		if !strings.Contains(strings.Join(r.Next, " "), "input marker for "+r.Terminal+":") {
			t.Errorf("lost delivery warning: %+v", r)
		}
	}
}

func TestGatherCompletionJournalWarning(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		heldTerm(t, root, name, finishedWithC, true)
	}
	c, buf := heldCtx(t, root, "a", "b")
	if err := os.Mkdir(filepath.Join(c.terminalDir("a"), "write.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	rc := c.cmdWait([]string{"a,b", "--done", "--all", "--timeout", "0s"})
	e := decode(t, buf)
	checkRows(t, e, "a=done b=done")
	if rc != 0 || !strings.Contains(strings.Join(e.Results[0].Next, " "), "could not record command completion for a") || strings.Contains(strings.Join(e.Results[1].Next, " "), "journal:") {
		t.Fatalf("rc=%d %s", rc, buf)
	}
}

func TestGatherTurnPendingApproval(t *testing.T) {
	c, buf := gatherCtx(t, "a", "b", "c", "d")
	termAt(t, c.StateDir, "c", "", "plain", false)
	c.aliases = map[string]string{"a": "team/a", "b": "team/b", "c": "team/c", "d": "team/d"}
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnEnd, Text: "stale answer"})
	gatherEvents(t, c, "b", core.Event{Type: core.EvTurnEnd, Text: "answer"})
	holdForGather(t, c, "a")
	holdForGather(t, c, "c")
	rc := c.cmdWait([]string{"a,b,c,d", "--turn", "--all", "--timeout", "0s"})
	e := decode(t, buf)
	checkRows(t, e, "team/a=pending-approval team/b=turn-end team/c=pending-approval team/d=waiting")
	if rc != 0 || e.Status != "pending-approval" || e.Terminal != "team/a" || e.Approval == nil || e.Approval.ID != "original-a" || e.Results[1].Output != "answer" || !strings.Contains(strings.Join(e.Next, " "), "wait team/d --turn") {
		t.Fatalf("rc=%d %s", rc, buf)
	}
	for _, i := range []int{0, 2} {
		r := e.Results[i]
		if r.Error != nil || r.Approval == nil || !r.Approval.Submits || r.Output != "" || !strings.Contains(strings.Join(r.Next, " "), "wait "+r.Terminal+" --human") {
			t.Errorf("held row: %+v", r)
		}
	}
}

func TestGatherApprovalAtPrompt(t *testing.T) {
	c, buf, panes := deliveryCtx(t)
	holdForGather(t, c, "a")
	gatherEvents(t, c, "a", core.Event{Type: core.EvTurnBlocked, Text: "permission"})
	c.JSON = false
	rc := c.cmdTell([]string{"a,b", "brief"}, false)
	if rc != 1 || len(panes.messages["%a"]) != 0 || !strings.Contains(buf.String(), "pending-approval  terminal=a  E_BUSY") || !strings.Contains(buf.String(), "wait a --human") || !strings.Contains(buf.String(), "delivered  terminal=b") {
		t.Fatalf("rc=%d %s", rc, buf)
	}
}

func TestGatherCompletionReadOnlyIndex(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		heldTerm(t, root, name, finishedWithC, true)
	}
	c, buf := heldCtx(t, root, "a", "b")
	index := filepath.Join(c.terminalDir("a"), "index.jsonl")
	if err := os.Chmod(index, 0o400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(index, 0o600)
	if f, err := os.OpenFile(index, os.O_RDWR|os.O_APPEND, 0); err == nil {
		f.Close()
		t.Skip("process can write a read-only file")
	}
	j := &journal.Journal{Dir: c.terminalDir("b")}
	release, err := j.AcquireWriteLock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	rc := c.cmdWait([]string{"a,b", "--done", "--all", "--timeout", "0s"})
	e := decode(t, buf)
	checkRows(t, e, "a=done b=done")
	if rc != 0 || !strings.Contains(strings.Join(e.Results[0].Next, " "), "could not record command completion for a") || strings.Contains(strings.Join(e.Results[1].Next, " "), "journal:") {
		t.Fatalf("rc=%d %s", rc, buf)
	}
}
