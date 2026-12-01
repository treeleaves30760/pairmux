//go:build darwin || linux

package tmux

import (
	"fmt"
	"os/exec"
	"reflect"
	"syscall"
	"testing"
	"time"
)

// fakeKill models process groups. leader[g] is how many polls group g's
// leader keeps running (-1: forever; absent: already gone); members[g] how
// many polls the rest of the group survives after SIGHUP (-1: until SIGKILL;
// absent: no other members).
type fakeKill struct {
	leader  map[int]int
	members map[int]int
	sent    []string
}

func (f *fakeKill) kill(pid int, sig syscall.Signal) error {
	if pid > 0 { // the leader alone
		if sig != 0 {
			panic(fmt.Sprintf("signalled leader %d with %d", pid, sig))
		}
		left, ok := f.leader[pid]
		if !ok || left == 0 {
			delete(f.leader, pid)
			return syscall.ESRCH
		}
		if left > 0 {
			f.leader[pid] = left - 1
		}
		return nil
	}
	g := -pid
	if _, running := f.leader[g]; running {
		panic(fmt.Sprintf("signalled group %d while its leader runs", g))
	}
	f.sent = append(f.sent, fmt.Sprintf("%d:%d", g, int(sig)))
	left, ok := f.members[g]
	if !ok {
		return syscall.ESRCH
	}
	switch sig {
	case syscall.SIGKILL:
		delete(f.members, g)
	case 0:
		if left == 0 {
			delete(f.members, g)
			return syscall.ESRCH
		}
		if left > 0 {
			f.members[g] = left - 1
		}
	}
	return nil
}

func TestHangUpGroups(t *testing.T) {
	hup, cont, kill := int(syscall.SIGHUP), int(syscall.SIGCONT), int(syscall.SIGKILL)
	f := &fakeKill{
		leader:  map[int]int{20: 3, 50: -1, 60: -1},
		members: map[int]int{10: 0, 20: 2, 30: -1, 50: -1},
	}
	start := time.Now()
	hangUpGroups([]int{10, 20, 30, 40, 1, 0, -3, 50}, 50*time.Millisecond, time.Millisecond, f.kill)
	if time.Since(start) > 2*time.Second {
		t.Fatal("hangUpGroups did not respect its grace")
	}
	// 0, 1 and -3 are never signalled; 40 had nothing left (no SIGCONT);
	// 10 and 20 (once its leader exited) leave on SIGHUP; 30 outlives it and
	// gets SIGKILL; 50's leader never exits, so its group is not signalled.
	want := map[string]bool{
		fmt.Sprintf("10:%d", hup): true, fmt.Sprintf("10:%d", cont): true,
		fmt.Sprintf("20:%d", hup): true, fmt.Sprintf("20:%d", cont): true,
		fmt.Sprintf("30:%d", hup): true, fmt.Sprintf("30:%d", cont): true,
		fmt.Sprintf("40:%d", hup):  true,
		fmt.Sprintf("30:%d", kill): true,
	}
	got := map[string]bool{}
	for _, s := range f.sent {
		var g, sig int
		fmt.Sscanf(s, "%d:%d", &g, &sig)
		if g <= 1 {
			t.Errorf("signalled group %d", g)
		}
		if sig != 0 {
			got[s] = true
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("signals %v, want %v", got, want)
	}
	// After a group is seen gone it is not signalled again.
	for i, s := range f.sent {
		if s == "10:0" {
			for _, later := range f.sent[i+1:] {
				if later[:3] == "10:" {
					t.Errorf("group 10 signalled (%s) after it was gone", later)
				}
			}
			break
		}
	}
}

// A real process group whose leader has been hung up: a member that ignores
// SIGHUP is SIGKILLed after the grace once the leader has exited; a group
// that does not ignore it is gone well before; a leader still running
// (ignoring SIGHUP, or busy in an exit handler) is left alone with its group.
func TestHangUpGroupsReal(t *testing.T) {
	for _, tt := range []struct {
		name   string
		script string
		min    time.Duration
		gone   bool
	}{
		{"dies on SIGHUP", "sleep 30 & wait", 0, true},
		{"child ignores SIGHUP", "(trap '' HUP; exec sleep 30) & wait", 300 * time.Millisecond, true},
		{"leader ignores SIGHUP", "trap '' HUP; sleep 30 & wait", 300 * time.Millisecond, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pid := startGroup(t, tt.script)
			// What tmux's closing of the pty does: the kernel hangs up the
			// session leader alone.
			_ = syscall.Kill(pid, syscall.SIGHUP)
			start := time.Now()
			hangUpGroups([]int{pid}, 300*time.Millisecond, 5*time.Millisecond, syscall.Kill)
			took := time.Since(start)
			if took < tt.min || took > 5*time.Second {
				t.Errorf("took %v, want at least %v", took, tt.min)
			}
			if tt.gone {
				waitGroupGone(t, pid)
			} else if syscall.Kill(pid, 0) != nil {
				t.Error("SIGKILLed a group whose leader was still running")
			}
		})
	}
}

// startGroup runs sh -c script as the leader of a new process group (with a
// child in it) and reaps it in the background.
func startGroup(t *testing.T, script string) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	time.Sleep(100 * time.Millisecond) // let sh start its child and set its trap
	return pid
}

func waitGroupGone(t *testing.T, pgid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(-pgid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process group %d still has members", pgid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
