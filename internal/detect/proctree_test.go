package detect

import (
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestDescendantsFromTable(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	t.Run("direct, grandchild, ordering, root excluded, zombies excluded, cutoff", func(t *testing.T) {
		records := []procRecord{
			{pid: 100, parent: 1, started: t0, name: "agy"},
			{pid: 101, parent: 100, started: t0.Add(-5 * time.Second), name: "old-helper"},
			{pid: 102, parent: 100, started: t0.Add(10 * time.Second), name: "zsh"},
			{pid: 103, parent: 102, started: t0.Add(12 * time.Second), name: "sleep"},
			{pid: 104, parent: 100, started: t0.Add(11 * time.Second), name: "dead", zombie: true},
			{pid: 105, parent: 104, started: t0.Add(15 * time.Second), name: "orphan-under-zombie"},
			{pid: 200, parent: 1, started: t0.Add(20 * time.Second), name: "unrelated"},
		}
		got := descendantsFromTable(records, 100, t0.Add(5*time.Second))
		if len(got) != 3 || got[0].Pid != 102 || got[1].Pid != 103 || got[2].Pid != 105 {
			t.Fatalf("got = %+v, want pids [102, 103, 105] oldest first", got)
		}
		if got[0].Name != "zsh" || got[1].Name != "sleep" {
			t.Fatalf("names = %+v", got)
		}
	})

	t.Run("parent cycles do not loop", func(t *testing.T) {
		records := []procRecord{
			{pid: 10, parent: 1, started: t0, name: "root"},
			{pid: 20, parent: 21, started: t0.Add(time.Second), name: "a"},
			{pid: 21, parent: 20, started: t0.Add(time.Second), name: "b"},
			{pid: 22, parent: 22, started: t0.Add(time.Second), name: "self"},
			{pid: 30, parent: 10, started: t0.Add(time.Second), name: "child"},
		}
		got := descendantsFromTable(records, 10, t0)
		if len(got) != 1 || got[0].Pid != 30 {
			t.Fatalf("got = %+v, want [30]", got)
		}
	})

	t.Run("a parent younger than its child is a reused pid", func(t *testing.T) {
		records := []procRecord{
			{pid: 10, parent: 1, started: t0, name: "root"},
			// 40's real parent exited; pid 30 was then given to a new child of root.
			{pid: 30, parent: 10, started: t0.Add(20 * time.Second), name: "new-owner-of-30"},
			{pid: 40, parent: 30, started: t0.Add(5 * time.Second), name: "orphan"},
			{pid: 41, parent: 30, started: t0.Add(25 * time.Second), name: "real-child"},
		}
		got := descendantsFromTable(records, 10, t0)
		if len(got) != 2 || got[0].Pid != 30 || got[1].Pid != 41 {
			t.Fatalf("got = %+v, want [30, 41]", got)
		}
	})

	t.Run("missing root returns nil", func(t *testing.T) {
		records := []procRecord{
			{pid: 20, parent: 10, started: t0.Add(time.Second), name: "child"},
		}
		if got := descendantsFromTable(records, 10, t0); len(got) != 0 {
			t.Fatalf("missing root returned %+v", got)
		}
	})
}

func TestParseProcBootTimeAndRecord(t *testing.T) {
	stat := []byte("cpu  1 2 3\nintr 0\nbtime 1700000000\nprocesses 42\n")
	bt, ok := parseProcBootTime(stat)
	if !ok || bt.Unix() != 1700000000 {
		t.Fatalf("bootTime = (%v, %v)", bt, ok)
	}
	if _, ok := parseProcBootTime([]byte("cpu 1 2 3\n")); ok {
		t.Fatal("missing btime succeeded")
	}

	// Field 2 has spaces and parentheses; field 3 = S, field 4 = 88711, field 22 = 12345 ticks (123.45s).
	line := []byte("94424 (tmux: (server)) S 88711 94417 94417 0 -1 4194304 1 0 0 0 0 0 0 0 20 0 1 0 12345 0 0\n")
	rec, ok := parseProcRecord(line, bt)
	if !ok {
		t.Fatal("parseProcRecord failed")
	}
	wantStart := bt.Add(123*time.Second + 450*time.Millisecond)
	if rec.pid != 94424 || rec.parent != 88711 || rec.name != "tmux: (server)" || rec.zombie || !rec.started.Equal(wantStart) {
		t.Fatalf("rec = %+v, want pid=94424 ppid=88711 started=%v", rec, wantStart)
	}

	zline := []byte("99 (defunct) Z 10 10 10 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500 0 0\n")
	zrec, ok := parseProcRecord(zline, bt)
	if !ok || !zrec.zombie {
		t.Fatalf("zombie = (%+v, %v)", zrec, ok)
	}
}

func TestFiletimeToTime(t *testing.T) {
	// 2026-12-18T00:00:00Z
	want := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	ft := uint64(want.Unix())*1e7 + 116444736000000000
	if got := filetimeToTime(ft); !got.Equal(want) {
		t.Fatalf("filetimeToTime = %v, want %v", got, want)
	}
	if got := filetimeToTime(0); !got.IsZero() {
		t.Fatalf("zero filetime = %v", got)
	}
}

const descendantHelperEnv = "PAIRMUX_TEST_DESCENDANT_SLEEP"

func TestDescendantsSinceHelper(t *testing.T) {
	if os.Getenv(descendantHelperEnv) != "1" {
		return
	}
	time.Sleep(30 * time.Second)
}

func TestDescendantsSinceLive(t *testing.T) {
	before := time.Now().Add(-time.Second)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDescendantsSinceHelper$")
	cmd.Env = append(os.Environ(), descendantHelperEnv+"=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	childPid := cmd.Process.Pid
	procs, ok := DescendantsSince(os.Getpid(), before)
	if !ok {
		switch runtime.GOOS {
		case "linux", "darwin", "windows":
			t.Fatalf("DescendantsSince returned ok=false on %s", runtime.GOOS)
		default:
			t.Skipf("unsupported platform %s", runtime.GOOS)
		}
	}
	found := false
	for _, p := range procs {
		if p.Pid == childPid {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("child pid %d not in DescendantsSince(%d, %v): %+v", childPid, os.Getpid(), before, procs)
	}

	future, ok := DescendantsSince(os.Getpid(), time.Now().Add(time.Hour))
	if !ok {
		t.Fatal("future DescendantsSince returned ok=false")
	}
	for _, p := range future {
		if p.Pid == childPid {
			t.Fatalf("child pid %d unexpectedly returned for future since: %+v", childPid, future)
		}
	}
}
