package tmux

import (
	"errors"
	"reflect"
	"testing"
)

func TestSizeHook(t *testing.T) {
	for in, want := range map[string]string{"@0": "client-detached[1000]", "@5": "client-detached[1005]", "@123": "client-detached[1123]"} {
		if got, ok := sizeHook(in); !ok || got != want {
			t.Errorf("sizeHook(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "5", "%5", "@", "@x", "@-1"} {
		if got, ok := sizeHook(bad); ok {
			t.Errorf("sizeHook(%q) = %q, want refused", bad, got)
		}
	}
}

// One tmux call pins the size: resize, let the window follow clients again,
// record the size, and install the window's own detach hook entry.
func TestPinSizeArgs(t *testing.T) {
	got, err := pinSizeArgs("%9", "@5", 140, 200)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"resize-window", "-t", "%9", "-x", "140", "-y", "200", ";",
		"set-option", "-w", "-u", "-t", "%9", "window-size", ";",
		"set-option", "-w", "-t", "%9", "@pairmux_size", "140x200", ";",
		"set-hook", "-t", "pairmux", "client-detached[1005]",
		"if-shell -F '#{==:#{session_attached},0}' 'resize-window -t @5 -x 140 -y 200 ; set-option -w -u -t @5 window-size'",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pinSizeArgs\n got %q\nwant %q", got, want)
	}
	if _, err := pinSizeArgs("%9", "", 140, 200); err == nil {
		t.Fatal("a missing window id must be refused")
	}
}

func TestStaleSizeHooks(t *testing.T) {
	hooks := "client-detached[0] display hi\n" +
		"client-detached[1001] if-shell -F \"...\" \"resize-window -t @1\"\n" +
		"client-detached[1004] if-shell -F \"...\" \"resize-window -t @4\"\n" +
		"client-detached[999] something\n" +
		"client-attached[1007] x\n"
	got := staleSizeHooks(hooks, "@0\n@1\n@2\n")
	if want := []string{"client-detached[1004]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stale = %q, want %q", got, want)
	}
	if got := staleSizeHooks("", "@1\n"); got != nil {
		t.Fatalf("no hooks: %q", got)
	}
}

func TestNewWindowSized(t *testing.T) {
	r := &recRunner{outs: []string{"%9 @5\n", "", "client-detached[1002] x\n", "@0\n@5\n", ""}}
	id, err := newClient(r).NewWindow(NewWindowReq{Name: "w", Argv: []string{"claude"}, Cols: 140, Rows: 200})
	if err != nil || id != "%9" {
		t.Fatalf("NewWindow = %q, %v", id, err)
	}
	if r.calls[0][7] != "#{pane_id} #{window_id}" {
		t.Errorf("new-window format %q", r.calls[0][7])
	}
	pin, _ := pinSizeArgs("%9", "@5", 140, 200)
	want := [][]string{
		append([]string{"tmux", "-L", "pairmux"}, pin...),
		{"tmux", "-L", "pairmux", "show-hooks", "-t", "pairmux", "client-detached"},
		{"tmux", "-L", "pairmux", "list-windows", "-t", "pairmux", "-F", "#{window_id}"},
		{"tmux", "-L", "pairmux", "set-hook", "-u", "-t", "pairmux", "client-detached[1002]"},
	}
	if len(r.calls) != 5 || !reflect.DeepEqual(r.calls[1:], want) {
		t.Fatalf("calls\n %q\nwant (after new-window)\n %q", r.calls, want)
	}

	// Half a size is a caller bug, refused before anything is created.
	r = &recRunner{}
	if _, err := newClient(r).NewWindow(NewWindowReq{Name: "w", Cols: 140}); err == nil || len(r.calls) != 0 {
		t.Fatalf("half size: %v, %d calls", err, len(r.calls))
	}

	// A failed pin leaves no window behind.
	r = &recRunner{outs: []string{"%9 @5\n", "", "", ""}, errs: []error{nil, errors.New("boom")}}
	if _, err := newClient(r).NewWindow(NewWindowReq{Name: "w", Cols: 140, Rows: 200}); err == nil {
		t.Fatal("pin failure must fail NewWindow")
	}
	last := r.calls[len(r.calls)-1]
	if want := []string{"tmux", "-L", "pairmux", "kill-window", "-t", "%9"}; !reflect.DeepEqual(last, want) {
		t.Fatalf("after a failed pin: %q", r.calls)
	}
}

// Killing a window with a size of its own removes its detach hook entry in
// the same tmux call; other windows are killed as before.
func TestKillWindowOfSizeHook(t *testing.T) {
	r := &recRunner{outs: []string{"41 @5 140x200\n", ""}}
	if err := newClient(r).KillWindowOf("%9"); err != nil {
		t.Fatal(err)
	}
	want := []string{"tmux", "-L", "pairmux", "set-hook", "-u", "-t", "pairmux", "client-detached[1005]", ";", "kill-window", "-t", "%9"}
	if len(r.calls) != 2 || !reflect.DeepEqual(r.calls[1], want) {
		t.Fatalf("calls %q", r.calls)
	}
	r = &recRunner{outs: []string{"41 @5\n", ""}}
	if err := newClient(r).KillWindowOf("%9"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"tmux", "-L", "pairmux", "kill-window", "-t", "%9"}; !reflect.DeepEqual(r.calls[1], want) {
		t.Fatalf("unpinned kill %q", r.calls)
	}
	// The listing failing does not stop the kill.
	r = &recRunner{errs: []error{errors.New("no pane")}}
	if err := newClient(r).KillWindowOf("%9"); err != nil || len(r.calls) != 2 {
		t.Fatalf("kill after failed listing: %v %q", err, r.calls)
	}
}
