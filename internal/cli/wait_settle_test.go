package cli

import (
	"reflect"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

func settleJournal(t *testing.T, evs ...core.Event) *journal.Journal {
	t.Helper()
	j, err := journal.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if err := j.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	return j
}

func cmdEndsFor(t *testing.T, j *journal.Journal, id int) []core.Event {
	t.Helper()
	evs, err := j.Events()
	if err != nil {
		t.Fatal(err)
	}
	var out []core.Event
	for _, ev := range evs {
		if ev.Type == core.EvCmdEnd && ev.CmdID == id {
			out = append(out, ev)
		}
	}
	return out
}

// The reported completion is recorded once, with its exit code and mark
// offset, however many subscribers report it — and the command is no longer
// pending, which is what keeps the next --done from being woken by it.
func TestSettleReportedRecordsOnce(t *testing.T) {
	base := time.Now().Add(-time.Minute).UTC()
	j := settleJournal(t, core.Event{Type: core.EvCmdStart, CmdID: 3, Offset: 10, Text: "make", TS: base})
	res := detect.RunResult{Outcome: detect.OutcomeDone, ExitCode: 2, MarkStart: 42}

	settleReported(j, 3, res)
	settleReported(j, 3, res) // a second subscriber woken by the same mark

	ends := cmdEndsFor(t, j, 3)
	if len(ends) != 1 {
		t.Fatalf("cmd_end events = %d, want 1", len(ends))
	}
	if ends[0].ExitCode == nil || *ends[0].ExitCode != 2 || ends[0].Offset != 42 {
		t.Fatalf("cmd_end = %+v, want exit 2 at offset 42", ends[0])
	}
	if _, pending, _ := j.PendingCmd(); pending {
		t.Fatal("command still pending after its completion was reported")
	}
}

// A different pending command (the next run has started) or a held write lock
// (run is settling it itself) leaves the index alone.
func TestSettleReportedLeavesOthersAlone(t *testing.T) {
	res := detect.RunResult{Outcome: detect.OutcomeDone, MarkStart: 5}

	j := settleJournal(t,
		core.Event{Type: core.EvCmdStart, CmdID: 1, Offset: 0},
		core.Event{Type: core.EvCmdEnd, CmdID: 1, Offset: 4},
		core.Event{Type: core.EvCmdStart, CmdID: 2, Offset: 6},
	)
	settleReported(j, 1, res)
	if got := len(cmdEndsFor(t, j, 1)); got != 1 {
		t.Fatalf("already-settled command recorded again: %d ends", got)
	}
	if got := len(cmdEndsFor(t, j, 2)); got != 0 {
		t.Fatalf("a different pending command was settled: %d ends", got)
	}

	release, err := j.AcquireWriteLock()
	if err != nil {
		t.Fatal(err)
	}
	settleReported(j, 2, res)
	release()
	if got := len(cmdEndsFor(t, j, 2)); got != 0 {
		t.Fatalf("settled while another writer held the lock: %d ends", got)
	}
}

// The fresh cmd_end closes notes left before it, so they come back to be
// delivered in the envelope that reports the completion.
func TestSettleReportedReturnsTheNotesItCloses(t *testing.T) {
	base := time.Now().Add(-time.Minute).UTC()
	j := settleJournal(t,
		core.Event{Type: core.EvCmdStart, CmdID: 1, TS: base},
		core.Event{Type: core.EvNote, Text: "use staging", TS: base.Add(time.Second)},
	)
	notes, err := settleReported(j, 1, detect.RunResult{Outcome: detect.OutcomeDone})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(notes, []string{"use staging"}) {
		t.Fatalf("notes = %v, want the note the settlement closes", notes)
	}
	if left := readUnseenNotes(j); len(left) != 0 {
		t.Fatalf("unseen notes after settlement = %v, want none", left)
	}
}

func TestHeldAfterEvents(t *testing.T) {
	start := core.Event{Type: core.EvCmdStart, CmdID: 2}
	held := core.Event{Type: core.EvApproval}
	for _, tc := range []struct {
		name string
		evs  []core.Event
		want bool
	}{
		{"nothing after", []core.Event{start}, false},
		{"held after", []core.Event{start, {Type: core.EvSent}, held}, true},
		{"held before only", []core.Event{held, start}, false},
		{"other command", []core.Event{{Type: core.EvCmdStart, CmdID: 1}, held}, false},
	} {
		if got := heldAfterEvents(tc.evs, 2); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
