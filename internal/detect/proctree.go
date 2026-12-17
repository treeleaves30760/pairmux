package detect

import (
	"bytes"
	"cmp"
	"slices"
	"time"
)

// Proc is one live process in a pane's process tree.
type Proc struct {
	Pid     int
	Name    string // the executable's short name; "" where it cannot be read reliably
	Started time.Time
}

// DescendantsSince returns the live processes descended from root that
// started at or after since, oldest first. ok is false when the process
// table could not be read (an unsupported platform, a layout that failed its
// check, a sandbox): the caller must then decide without this evidence.
func DescendantsSince(root int, since time.Time) (procs []Proc, ok bool) {
	if root <= 0 {
		return nil, true
	}
	return descendantsSince(root, since)
}

type procRecord struct {
	pid     int
	parent  int
	started time.Time
	name    string
	zombie  bool
}

// descendantsFromTable walks the parent pointers in records and returns live
// (non-zombie) descendants of root started at or after since, oldest first.
// Missing root yields nil; parent cycles cannot loop; root itself is excluded;
// a recorded parent that started after its child is a reused pid, not a parent.
func descendantsFromTable(records []procRecord, root int, since time.Time) []Proc {
	if root <= 0 || len(records) == 0 {
		return nil
	}
	byPid := make(map[int]procRecord, len(records))
	for _, r := range records {
		if r.pid > 0 {
			byPid[r.pid] = r
		}
	}
	if _, exists := byPid[root]; !exists {
		return nil
	}

	// Tri-state memoization: 1=visiting (breaks cycles), 2=no, 3=yes.
	const (
		visiting = 1
		notDesc  = 2
		isDesc   = 3
	)
	state := make(map[int]uint8, len(byPid))
	state[root] = isDesc

	var check func(pid int) bool
	check = func(pid int) bool {
		switch state[pid] {
		case isDesc:
			return true
		case visiting, notDesc:
			return false
		}
		rec, ok := byPid[pid]
		if !ok || rec.parent <= 0 {
			state[pid] = notDesc
			return false
		}
		// A parent younger than its child is not its parent: the real one
		// exited and its pid was given to another process. Windows keeps the
		// dead parent's pid in the record, so this happens there.
		if parent, ok := byPid[rec.parent]; ok && !rec.started.IsZero() && parent.started.After(rec.started) {
			state[pid] = notDesc
			return false
		}
		state[pid] = visiting
		if check(rec.parent) {
			state[pid] = isDesc
			return true
		}
		state[pid] = notDesc
		return false
	}

	var out []Proc
	for _, r := range records {
		if r.pid <= 0 || r.pid == root || r.zombie {
			continue
		}
		if r.started.Before(since) {
			continue
		}
		if check(r.pid) {
			out = append(out, Proc{Pid: r.pid, Name: r.name, Started: r.started})
		}
	}
	slices.SortFunc(out, func(a, b Proc) int {
		if c := a.Started.Compare(b.Started); c != 0 {
			return c
		}
		return cmp.Compare(a.Pid, b.Pid)
	})
	return out
}

// Linux /proc parsers live here (untagged) so they are tested on every platform.

// userHZ is Linux's USER_HZ (clock ticks per second in /proc/<pid>/stat
// starttime). It is fixed at 100 in the kernel ABI on every architecture
// pairmux builds for.
const userHZ = 100

// parseProcBootTime extracts the boot timestamp from /proc/stat's "btime" line.
func parseProcBootTime(data []byte) (time.Time, bool) {
	for len(data) > 0 {
		var line []byte
		if nl := bytes.IndexByte(data, '\n'); nl >= 0 {
			line, data = data[:nl], data[nl+1:]
		} else {
			line, data = data, nil
		}
		rest, ok := bytes.CutPrefix(line, []byte("btime "))
		if !ok {
			continue
		}
		sec, ok := atoiBytes(bytes.TrimSpace(rest))
		if !ok || sec == 0 {
			return time.Time{}, false
		}
		return time.Unix(int64(sec), 0).UTC(), true
	}
	return time.Time{}, false
}

// parseProcRecord parses pid, comm, state, ppid and starttime from one
// /proc/<pid>/stat line using bootTime. Field 2 (comm) is bounded by the
// first '(' and the LAST ')' because process names may contain spaces and ')'.
func parseProcRecord(data []byte, bootTime time.Time) (procRecord, bool) {
	open := bytes.IndexByte(data, '(')
	close := bytes.LastIndexByte(data, ')')
	if open <= 0 || close <= open || close+2 >= len(data) {
		return procRecord{}, false
	}
	pid, ok := atoiBytes(bytes.TrimSpace(data[:open]))
	if !ok || pid == 0 {
		return procRecord{}, false
	}
	fields := bytes.Fields(data[close+1:])
	// After comm: index 0 = state (field 3), 1 = ppid (field 4), ..., 19 = starttime (field 22).
	const (
		stateIdx = 0
		ppidIdx  = 1
		startIdx = 19
	)
	if len(fields) <= startIdx || len(fields[stateIdx]) != 1 {
		return procRecord{}, false
	}
	ppid, ok := atoiBytes(fields[ppidIdx])
	if !ok {
		return procRecord{}, false
	}
	ticks, ok := atoiBytes(fields[startIdx])
	if !ok {
		return procRecord{}, false
	}
	sec := ticks / userHZ
	nsec := (ticks % userHZ) * (1_000_000_000 / userHZ)
	return procRecord{
		pid:     int(pid),
		parent:  int(ppid),
		started: bootTime.Add(time.Duration(sec)*time.Second + time.Duration(nsec)),
		name:    string(data[open+1 : close]),
		zombie:  fields[stateIdx][0] == 'Z',
	}, true
}

// filetimeToTime converts a Windows FILETIME (100ns ticks since 1601-01-01 UTC)
// to time.Time.
func filetimeToTime(ft uint64) time.Time {
	const filetimeEpochDiff = 116444736000000000
	if ft < filetimeEpochDiff {
		return time.Time{}
	}
	ticks := ft - filetimeEpochDiff
	return time.Unix(int64(ticks/1e7), int64((ticks%1e7)*100)).UTC()
}
