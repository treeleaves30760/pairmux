//go:build darwin || linux

package tmux

import (
	"errors"
	"syscall"
	"time"
)

type osProcs struct{}

func (osProcs) groups(pids []int) []int {
	return selectGroups(pids, procQuery{self: syscall.Getpgrp(), getpgid: syscall.Getpgid, getsid: getsid})
}

func (osProcs) hangUp(groups []int) {
	hangUpGroups(groups, groupGrace, 10*time.Millisecond, syscall.Kill)
}

// hangUpGroups finishes what the kernel's hang-up of a pane started, the way
// it does on Linux: once a group's leader — the pane's program, which tmux's
// hang-up has already signalled — has exited, the rest of its group gets
// SIGHUP and SIGCONT (so a stopped member can act on it), and whatever is
// still in the group grace later gets SIGKILL.
//
// The leader itself is never signalled again: a second SIGHUP would kill a
// shell that is running its exit trap (bash writing history). A leader still
// running after grace is handling its hang-up, or ignoring it, and is left,
// with its group, as tmux has always left it; the built-in backend would
// SIGKILL it (deviation kill-busy-program in test/conformance).
//
// A group is polled with signal 0 and dropped as soon as it is gone, so a
// group id is never signalled after it stopped existing (which is what would
// let it be reused).
func hangUpGroups(groups []int, grace, poll time.Duration, kill func(pid int, sig syscall.Signal) error) {
	var waiting, orphaned []int
	for _, g := range groups {
		if g > 1 {
			waiting = append(waiting, g)
		}
	}
	deadline := time.Now().Add(grace)
	for len(waiting) > 0 {
		next := waiting[:0]
		for _, g := range waiting {
			if kill(g, 0) == nil {
				next = append(next, g) // the program is still exiting
			} else {
				orphaned = append(orphaned, g)
			}
		}
		waiting = next
		if len(waiting) == 0 || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(poll)
	}

	live := orphaned[:0]
	for _, g := range orphaned {
		if err := kill(-g, syscall.SIGHUP); errors.Is(err, syscall.ESRCH) {
			continue // nothing outlived the program
		}
		_ = kill(-g, syscall.SIGCONT)
		live = append(live, g)
	}
	deadline = time.Now().Add(grace)
	for len(live) > 0 {
		next := live[:0]
		for _, g := range live {
			if kill(-g, 0) == nil {
				next = append(next, g)
			}
		}
		live = next
		if len(live) == 0 || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(poll)
	}
	for _, g := range live {
		_ = kill(-g, syscall.SIGKILL)
	}
}
