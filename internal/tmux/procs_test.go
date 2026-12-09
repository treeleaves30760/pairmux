package tmux

import (
	"errors"
	"fmt"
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

func TestParseKillPanes(t *testing.T) {
	pids, win, pinned := parseKillPanes("123 @7\n\nx @7\n0 @7\n-3 @7\n789 @7\n")
	if want := []int{123, 789}; !reflect.DeepEqual(pids, want) || win != "@7" || pinned {
		t.Errorf("parseKillPanes = %v %q %v", pids, win, pinned)
	}
	if _, win, pinned := parseKillPanes("41 @2 140x200\n"); win != "@2" || !pinned {
		t.Errorf("pinned window: %q %v", win, pinned)
	}
}

type fakeProcs struct {
	asked   [][]int
	hungUp  [][]int
	removed []string
	trace   *[]string
}

func (f *fakeProcs) removeSocket(path string, serverPID int) {
	f.removed = append(f.removed, fmt.Sprintf("%s@%d", path, serverPID))
	*f.trace = append(*f.trace, "removeSocket")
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

func TestParseServerPanes(t *testing.T) {
	spid, pids, sock := parseServerPanes("900 41 /tmp/tmux-501/my sock\n900 42 /tmp/tmux-501/my sock\nbad line\n\n")
	if spid != 900 || !reflect.DeepEqual(pids, []int{41, 42}) || sock != "/tmp/tmux-501/my sock" {
		t.Errorf("parseServerPanes = %d %v %q", spid, pids, sock)
	}
	if spid, pids, sock := parseServerPanes(""); spid != 0 || pids != nil || sock != "" {
		t.Errorf("empty = %d %v %q", spid, pids, sock)
	}
}

// The groups are found before tmux kills the panes and signalled after, and
// only when the kill succeeded; KillServer then removes the socket.
func TestKillSignalsPaneGroups(t *testing.T) {
	for _, tt := range []struct {
		name    string
		call    func(c *Client) error
		listOut string
		list    []string
		kill    []string
		removed []string
	}{
		{"KillWindowOf", func(c *Client) error { return c.KillWindowOf("%4") }, "41 @4\n42 @4\n",
			[]string{"tmux", "-L", "pairmux", "list-panes", "-t", "%4", "-F", "#{pane_pid} #{window_id} #{@pairmux_size}"},
			[]string{"tmux", "-L", "pairmux", "kill-window", "-t", "%4"}, nil},
		{"KillServer", func(c *Client) error { return c.KillServer() }, "900 41 /s/pairmux\n900 42 /s/pairmux\n",
			[]string{"tmux", "-L", "pairmux", "list-panes", "-a", "-F", "#{pid} #{pane_pid} #{socket_path}"},
			[]string{"tmux", "-L", "pairmux", "kill-server"}, []string{"/s/pairmux@900"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var trace []string
			r := &recRunner{outs: []string{tt.listOut, ""}}
			f := &fakeProcs{trace: &trace}
			c := newClient(r)
			c.procs = f
			if err := tt.call(c); err != nil {
				t.Fatal(err)
			}
			if len(r.calls) != 2 || !reflect.DeepEqual(r.calls[0], tt.list) || !reflect.DeepEqual(r.calls[1], tt.kill) {
				t.Fatalf("calls %q", r.calls)
			}
			if !reflect.DeepEqual(f.asked, [][]int{{41, 42}}) || !reflect.DeepEqual(f.hungUp, [][]int{{41, 42}}) {
				t.Errorf("asked %v, hung up %v", f.asked, f.hungUp)
			}
			if !reflect.DeepEqual(f.removed, tt.removed) {
				t.Errorf("removed %v, want %v", f.removed, tt.removed)
			}
			if want := []string{"groups", "hangUp"}; len(trace) < 2 || !reflect.DeepEqual(trace[:2], want) {
				t.Errorf("order %v", trace)
			}

			trace = nil
			r = &recRunner{outs: []string{tt.listOut}, errs: []error{nil, errors.New("can't find window")}}
			f = &fakeProcs{trace: &trace}
			c = newClient(r)
			c.procs = f
			if err := tt.call(c); err == nil {
				t.Fatal("kill error not returned")
			}
			if len(f.hungUp) != 0 || len(f.removed) != 0 {
				t.Errorf("signalled %v, removed %v after a failed kill", f.hungUp, f.removed)
			}
		})
	}
}
