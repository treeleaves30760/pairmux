package tmux

import (
	"errors"
	"reflect"
	"testing"
)

func TestSelectGroups(t *testing.T) {
	// pid -> [pgid, sid]; missing pids fail as ESRCH would.
	procs := map[int][2]int{
		100: {100, 100}, // a live pane program: its own session and group leader
		200: {200, 200},
		300: {300, 77},  // reused pid: a group leader in another session
		400: {77, 77},   // reused pid: not a group leader
		500: {500, 500}, // the caller's own group
		1:   {1, 1},
	}
	q := procQuery{
		self: 500,
		getpgid: func(pid int) (int, error) {
			if p, ok := procs[pid]; ok {
				return p[0], nil
			}
			return 0, errors.New("no such process")
		},
		getsid: func(pid int) (int, error) {
			if p, ok := procs[pid]; ok {
				return p[1], nil
			}
			return 0, errors.New("no such process")
		},
	}
	got := selectGroups([]int{100, 0, -5, 1, 200, 300, 400, 500, 600, 100}, q)
	if want := []int{100, 200}; !reflect.DeepEqual(got, want) {
		t.Errorf("selectGroups = %v, want %v", got, want)
	}
}

func TestParsePIDs(t *testing.T) {
	if got, want := parsePIDs("123\n456\n\nx\n0\n-3\n789"), []int{123, 456, 789}; !reflect.DeepEqual(got, want) {
		t.Errorf("parsePIDs = %v, want %v", got, want)
	}
}

type fakeProcs struct {
	asked  [][]int
	hungUp [][]int
	trace  *[]string
}

func (f *fakeProcs) groups(pids []int) []int {
	f.asked = append(f.asked, pids)
	*f.trace = append(*f.trace, "groups")
	return pids
}

func (f *fakeProcs) hangUp(groups []int) {
	f.hungUp = append(f.hungUp, groups)
	*f.trace = append(*f.trace, "hangUp")
}

// The groups are found before tmux kills the panes and signalled after, and
// only when the kill succeeded.
func TestKillSignalsPaneGroups(t *testing.T) {
	for _, tt := range []struct {
		name string
		call func(c *Client) error
		list []string
		kill []string
	}{
		{"KillWindowOf", func(c *Client) error { return c.KillWindowOf("%4") },
			[]string{"tmux", "-L", "pairmux", "list-panes", "-t", "%4", "-F", "#{pane_pid}"},
			[]string{"tmux", "-L", "pairmux", "kill-window", "-t", "%4"}},
		{"KillServer", func(c *Client) error { return c.KillServer() },
			[]string{"tmux", "-L", "pairmux", "list-panes", "-a", "-F", "#{pane_pid}"},
			[]string{"tmux", "-L", "pairmux", "kill-server"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var trace []string
			r := &recRunner{outs: []string{"41\n42\n", ""}}
			f := &fakeProcs{trace: &trace}
			c := newClient(r)
			c.procs = f
			if err := tt.call(c); err != nil {
				t.Fatal(err)
			}
			if len(r.calls) < 2 || !reflect.DeepEqual(r.calls[0], tt.list) || !reflect.DeepEqual(r.calls[1], tt.kill) {
				t.Fatalf("calls %q", r.calls)
			}
			if !reflect.DeepEqual(f.asked, [][]int{{41, 42}}) || !reflect.DeepEqual(f.hungUp, [][]int{{41, 42}}) {
				t.Errorf("asked %v, hung up %v", f.asked, f.hungUp)
			}

			trace = nil
			r = &recRunner{outs: []string{"41\n"}, errs: []error{nil, errors.New("can't find window")}}
			f = &fakeProcs{trace: &trace}
			c = newClient(r)
			c.procs = f
			if err := tt.call(c); err == nil {
				t.Fatal("kill error not returned")
			}
			if len(f.hungUp) != 0 {
				t.Errorf("signalled %v after a failed kill", f.hungUp)
			}
		})
	}
}
