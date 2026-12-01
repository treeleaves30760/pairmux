package tmux

import (
	"strconv"
	"strings"
	"time"
)

// Ending a pane's processes on tmux (KillWindowOf, KillServer).
//
// tmux ends a pane by closing its pty, and the kernel hangs up only the
// session leader — the pane's program. The rest of its process group is
// reached only by a second step, the session leader's exit, which signals the
// terminal's foreground group. On macOS that step did not happen when the
// leader was the last process holding the terminal open (observed on macOS
// with tmux 3.7b: a child whose stdio is /dev/null — os/exec's default, a
// daemon, anything started with pipes — survived kill-window and kill-server,
// reparented to launchd, whatever language the pane's program was written in;
// a child that kept the terminal as its stdio got the SIGHUP). On Linux the
// kernel signals the group on the leader's exit either way, but a member that
// ignores SIGHUP survives there as well.
//
// The built-in backend signals the program's whole process group itself:
// SIGHUP and SIGCONT, then SIGKILL for whatever is left after a grace period
// (internal/pty). The tmux backend now completes tmux's hang-up from the
// calling process: it finds each pane's process group before tmux kills the
// pane (afterwards the leader is gone and the group can no longer be
// identified), lets tmux kill it, waits (bounded by groupGrace) for the
// program to exit, then sends the rest of its group SIGHUP and SIGCONT, and
// SIGKILL to what is left groupGrace later — what the kernel does on Linux,
// plus the SIGKILL. The program itself is not signalled again: a second
// SIGHUP would kill a shell running its exit trap (bash writing history). So
// one difference remains, by choice: a program still running after the grace
// is left to finish, with its group, as tmux has always left it, where the
// built-in backend kills it (deviation kill-busy-program). Members the
// program moved to another process group (an interactive shell's jobs) are
// outside this on both backends; the shell's own SIGHUP handling reaches
// them. KillWindowOf and KillServer return once this is done: normally in
// milliseconds, at most twice groupGrace.
//
// Residual risk: a group id is signalled only after it was verified as the
// pane's (selectGroups) and only while it still has members, but between the
// verification and the signals the group could empty and its id be taken by
// a new, unrelated group — which needs the pid space to wrap around to that
// exact id within milliseconds (or within the grace, for the SIGKILL, with the
// group polled every 10ms). The built-in backend has the same window.

// groupGrace is how long a hung-up pane program has to exit, and then how
// long the rest of its group has after SIGHUP before SIGKILL: the built-in
// backend's grace (internal/pty killGrace).
const groupGrace = 2 * time.Second

// paneProcs is the OS side of ending a pane's processes; nil (unit tests)
// signals nothing.
type paneProcs interface {
	// groups returns the process groups of the panes whose programs have the
	// given pids that are safe to signal (see selectGroups).
	groups(pids []int) []int
	// hangUp signals each group as the built-in backend does and returns once
	// they are all gone or have been sent SIGKILL.
	hangUp(groups []int)
	// removeSocket removes a killed server's socket file (removeDeadSocket).
	removeSocket(path string, serverPID int)
}

// procQuery is what selectGroups needs from the OS.
type procQuery struct {
	self    int // the caller's own process group
	getpgid func(pid int) (int, error)
	getsid  func(pid int) (int, error)
}

// selectGroups keeps the process group of each pane pid that is certainly
// that pane's: tmux starts every pane's program as the leader of a new
// session and process group (forkpty), and a session leader cannot change
// its group, so a live pane program has pid == pgid == sid. A pid failing that
// is not the pane's program any more — it exited (its leader is gone), or the
// pid now belongs to an unrelated process — and is skipped. Group 0 and 1,
// and the caller's own group, are never returned.
func selectGroups(pids []int, q procQuery) []int {
	var out []int
	seen := map[int]bool{}
	for _, pid := range pids {
		if pid <= 1 || seen[pid] || pid == q.self {
			continue
		}
		pgid, err := q.getpgid(pid)
		if err != nil || pgid != pid {
			continue
		}
		sid, err := q.getsid(pid)
		if err != nil || sid != pid {
			continue
		}
		seen[pid] = true
		out = append(out, pgid)
	}
	return out
}

// parsePIDs reads one pid per line (a list-panes -F '#{pane_pid}' answer).
func parsePIDs(out string) []int {
	var pids []int
	for _, f := range strings.Fields(out) {
		if pid, err := strconv.Atoi(f); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids
}

// serverPanesFormat is what KillServer reads before it kills: the server's
// pid and socket path (on every line) and each pane's pid.
const serverPanesFormat = "#{pid} #{pane_pid} #{socket_path}"

// parseServerPanes parses a list-panes -a -F serverPanesFormat answer. The
// socket path is the rest of the line, so it may contain spaces.
func parseServerPanes(out string) (serverPID int, panePIDs []int, socket string) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, " ", 3)
		if len(f) != 3 {
			continue
		}
		spid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || f[2] == "" {
			continue
		}
		if serverPID == 0 {
			serverPID, socket = spid, f[2]
		}
		if ppid > 0 {
			panePIDs = append(panePIDs, ppid)
		}
	}
	return serverPID, panePIDs, socket
}

// paneGroups lists the process groups of the panes list-panes args selects,
// before they are killed. Errors are ignored: the kill that follows reports
// them.
func (c *Client) paneGroups(args ...string) []int {
	if c.procs == nil {
		return nil
	}
	out, err := c.run(append(append([]string{"list-panes"}, args...), "-F", "#{pane_pid}")...)
	if err != nil {
		return nil
	}
	return c.procs.groups(parsePIDs(out))
}

func (c *Client) hangUp(groups []int) {
	if c.procs != nil && len(groups) > 0 {
		c.procs.hangUp(groups)
	}
}
