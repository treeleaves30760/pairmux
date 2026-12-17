package cli

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// Readers must agree on both sides of the action, even within a single tick.
func TestNoteLogOrder(t *testing.T) {
	tick := time.Unix(10, 0).UTC()
	note := core.Event{TS: tick, Type: core.EvNote, Text: "same tick"}
	earlier := core.Event{TS: tick.Add(-time.Second), Type: core.EvNote, Text: "clock stepped back"}
	for _, kind := range []core.EventType{core.EvCmdEnd, core.EvSent, core.EvApproval} {
		action := core.Event{TS: tick, Type: kind}
		for _, tc := range []struct {
			name string
			evs  []core.Event
			want []string
		}{
			{"before", []core.Event{note, action}, nil},
			{"after", []core.Event{action, note}, []string{note.Text}},
			{"backwards", []core.Event{action, earlier}, []string{earlier.Text}},
			{"both sides", []core.Event{note, action, note, earlier}, []string{note.Text, earlier.Text}},
		} {
			t.Run(string(kind)+"/"+tc.name, func(t *testing.T) {
				if got := unseenNotes(tc.evs); !slices.Equal(got, tc.want) {
					t.Errorf("unseen notes = %q, want %q", got, tc.want)
				}
				got, ok := latestUnseenNoteEvent(tc.evs)
				if n := len(tc.want); ok != (n > 0) || (ok && got.Text != tc.want[n-1]) {
					t.Errorf("latest = (%q, %v), unseen notes should be %q", got.Text, ok, tc.want)
				}
			})
		}
	}
}

// A --human wait started after delivery must still find the decision or
// warning. Both run failure stages record the same abort before the warning.
func TestApprovalNotesAtSameTick(t *testing.T) {
	tick := time.Unix(10, 0).UTC()
	abort := -1
	for _, tc := range []struct {
		name string
		evs  []core.Event
		want string
	}{
		{"send", []core.Event{
			{TS: tick, Type: core.EvApproval},
			{TS: tick, Type: core.EvAuthorization, Decision: "approved"},
			{TS: tick, Type: core.EvSent, Text: "text+enter"},
			{TS: tick, Type: core.EvNote, Decision: "approved", Text: "approved by a human: the input was sent: echo hello"},
		}, "approved"},
		{"aborted run", []core.Event{
			{TS: tick, Type: core.EvApproval},
			{TS: tick, Type: core.EvAuthorization, Decision: "approved"},
			{TS: tick, Type: core.EvCmdStart, CmdID: 1, Text: "echo hello"},
			{TS: tick, Type: core.EvCmdEnd, CmdID: 1, ExitCode: &abort},
			{TS: tick, Type: core.EvNote, Text: "approved request held: delivery failed part-way. Input may have reached the terminal. Do not retry. pairmux peek t --screen"},
		}, "human-done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.evs[len(tc.evs)-1]
			if got := unseenNotes(tc.evs); !slices.Equal(got, []string{want.Text}) {
				t.Errorf("unseen notes = %q, want %q", got, want.Text)
			}
			note, ok := latestUnseenNoteEvent(tc.evs)
			if !ok || note != want {
				t.Fatalf("wait missed the note: (%+v, %v)", note, ok)
			}
			target := &waitTarget{name: "t"}
			if e, done := target.onNote(tc.evs, note, true); !done || e.Status != tc.want || e.Output != want.Text {
				t.Fatalf("wait returned %+v, done=%v", e, done)
			}
		})
	}
}

func TestNoteViewsAtSameTick(t *testing.T) {
	c, buf := gatherCtx(t, "t")
	tick := time.Unix(10, 0).UTC()
	gatherEvents(t, c, "t",
		core.Event{TS: tick, Type: core.EvNote, Text: "old"},
		core.Event{TS: tick, Type: core.EvSent},
		core.Event{TS: tick, Type: core.EvNote, Text: "new"},
	)
	j := &journal.Journal{Dir: c.terminalDir("t")}
	if _, got := notesBaseline(j); !slices.Equal(got, []string{"new"}) {
		t.Errorf("settlement baseline = %q", got)
	}
	if c.cmdWait([]string{"t", "--human", "--timeout", "0s"}) != 0 || decode(t, buf).Output != "new" {
		t.Errorf("wait: %s", buf)
	}
	buf.Reset()
	if c.cmdPeek([]string{"t"}) != 0 || !slices.Equal(decode(t, buf).Notes, []string{"new"}) {
		t.Errorf("peek: %s", buf)
	}
	buf.Reset()
	if c.cmdLs(nil) != 0 {
		t.Fatal(buf.String())
	}
	if rows := decode(t, buf).Terminals; len(rows) != 1 || rows[0].Notes != 1 {
		t.Errorf("ls: %s", buf)
	}
	n := node("t", 0, true, false)
	n.Term.Dir = j.Dir
	text := strings.Join(activityLines(n), "\n")
	if strings.Count(text, "not seen") != 1 || !strings.Contains(text, "note: new   (not seen") {
		t.Errorf("activity: %s", text)
	}
}
