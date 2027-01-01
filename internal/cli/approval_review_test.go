package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

func TestApprovalNextCmdIDFailure(t *testing.T) {
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	req := &approval.Request{ID: "held", Kind: approval.KindRun, Command: "echo hi", PaneID: "%0"}
	if err := approval.Save(j.Dir, req); err != nil {
		t.Fatal(err)
	}
	if _, failed := c.recordDecision(j, core.Event{Type: core.EvAuthorization, Decision: "approved"}); failed {
		t.Fatal(buf.String())
	}
	// Lose access to the index after authorization, before allocating an ID.
	breakIndex(t, j)
	term := &state.Terminal{Name: "t", PaneID: req.PaneID, Mode: core.ModeHooks, Dir: j.Dir}
	_, _, _, err := c.dispatchCommand(term, j, req.Command)
	var se *runSendError
	if !errors.As(err, &se) || se.Stage != runSendRecord {
		t.Fatalf("command ID error classified as %v", err)
	}
	c.approvalDeliveryError("t", j, req, err)
	e := decode(t, &buf)
	got, err := approval.Load(j.Dir)
	if err != nil || got == nil || got.ID != req.ID || p.touched() || e.Error == nil || e.Error.Code != output.CodeInternal || strings.Contains(buf.String(), "part-way") {
		t.Fatalf("restored=%+v, err=%v, input=%v, reply=%s", got, err, p.touched(), buf.String())
	}
}

// An agent that waits for the decision on its own request has to find the note
// of a delivery that failed, as it finds a denial.
func TestFailedDeliveryNamesItsRequest(t *testing.T) {
	var buf bytes.Buffer
	c, _, j := auditTerminal(t, &buf)
	req := &approval.Request{ID: "held", Kind: approval.KindSend, Command: "hi", PaneID: "%0"}
	c.approvalDeliveryError("t", j, req, errors.New("the pane went away"))
	evs, err := j.Events()
	if err != nil {
		t.Fatal(err)
	}
	note, ok := latestUnseenNoteEvent(evs)
	if !ok {
		t.Fatalf("no note in %+v", evs)
	}
	e := noteEnvelope(&waitTarget{name: "t"}, note, false)
	if e.Status != "note" || e.Approval == nil || e.Approval.ID != "held" {
		t.Errorf("the note of the failed delivery: %+v", e)
	}
}

func TestRunApprovalFormatCharacters(t *testing.T) {
	const raw = "echo \u202eX\u2066Y\u200b\ufeff\U000e0061"
	const shown = `echo \u202eX\u2066Y\u200b\ufeff\U000e0061`
	var buf bytes.Buffer
	c, p, j := auditTerminal(t, &buf)
	req := &approval.Request{ID: "held", Kind: approval.KindRun, Command: raw, PaneID: "%0"}
	if err := approval.Save(j.Dir, req); err != nil {
		t.Fatal(err)
	}
	check := func(label, s string) {
		t.Helper()
		if !strings.Contains(s, shown) || strings.Contains(s, raw) {
			t.Errorf("%s preview: %q", label, s)
		}
	}
	n := node("t", 0, true, false)
	n.Approval = pendingInfo(j.Dir)
	a := &tuiApp{w: 120, h: 40}
	a.openApproval(&n)
	check("dialog", strings.Join(a.confirm.body, ""))
	check("hint", a.hintFor(n)[0].text)
	if c.cmdLs(nil) != 0 {
		t.Fatal(buf.String())
	}
	rows := decode(t, &buf).Terminals
	if len(rows) != 1 || rows[0].Approval == nil || rows[0].Approval.Command != raw {
		t.Fatalf("raw JSON: %+v", rows)
	}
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
	if c.cmdApprove([]string{"t"}) != 0 || len(p.literal) != 1 || p.literal[0] != raw {
		t.Fatalf("replay changed: %q %s", p.literal, buf.String())
	}
	check("approved", buf.String())
	events, err := j.Events()
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Type == core.EvAuthorization || ev.Type == core.EvNote {
			check(string(ev.Type), ev.Text)
		}
	}
	const emoji = "👩\u200d💻"
	if output.Printable(emoji) != emoji || output.PrintableLine(emoji) != emoji {
		t.Fatal("regular terminal text was changed")
	}
}

func TestApprovalDialogFitsScreen(t *testing.T) {
	n := node("t", 0, true, false)
	n.Approval = &output.Approval{Kind: "send", Input: strings.Repeat("x", 18*70) + " --enter (submits)", Submits: true,
		Rule: "^deploy", Action: "ask", Reason: "production", Source: "file:3", Requester: "agent", RequestedAt: time.Now().Format(time.RFC3339)}
	var buf bytes.Buffer
	a := &tuiApp{c: newTestCtx(nil, true), noColor: true, w: 80, h: 24, out: &buf}
	a.openApproval(&n)
	for _, size := range [][2]int{{80, 24}, {40, 10}, {100, 40}} {
		a.w, a.h = size[0], size[1]
		buf.Reset()
		a.draw()
		s := buf.String()
		for _, want := range []string{"submits", "ask ^deploy", "production", "approve", "deny"} {
			if !strings.Contains(s, want) {
				t.Errorf("%dx%d missing %q", a.w, a.h, want)
			}
		}
		if a.h < 40 {
			if !strings.Contains(s, "truncated") || !strings.Contains(s, "ls --plain --tree") {
				t.Errorf("%dx%d missing truncation notice", a.w, a.h)
			}
		} else if strings.Contains(s, "truncated") {
			t.Error("preview stayed truncated after resize")
		}
		if len(a.hits) < 2 || a.hits[0].y >= a.h || a.hits[1].y >= a.h {
			t.Errorf("%dx%d missing buttons: %+v", a.w, a.h, a.hits)
		}
	}
}

func TestApprovalDialogLongRule(t *testing.T) {
	body := approvalBody(output.Approval{
		Kind: "send", Input: "text " + strings.Repeat("long", 4000),
		Rule: "deploy" + strings.Repeat("a", 400), Action: "ask",
		Reason: "check" + strings.Repeat("b", 500),
	}, "t", 40, 10)
	if len(body) > 7 {
		t.Fatalf("too many rows: %q", body)
	}
	for _, line := range body {
		if strWidth(line) > 32 {
			t.Errorf("overwide row: %q", line)
		}
	}
	for _, want := range []string{"no submit", "truncated", "ls --plain --tree", "ask deploy", "check", "--json ls --tree", "y approve", "n deny"} {
		if !strings.Contains(strings.Join(body, "\n"), want) {
			t.Errorf("missing %q: %q", want, body)
		}
	}
}
