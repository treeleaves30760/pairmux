//go:build integration && unix

package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestRunWaitsForAShellThatHasNotAnsweredYet pins the cause of a
// TestTUIFitsAFullScreenProgram flake: `run sh "stty size"` came back
// awaiting-input with no output on a loaded CI runner. run types its command
// and polls at once; when the shell has not been scheduled yet, the journal
// still ends at its idle prompt, which bash's line editor holds in raw mode,
// parked and long quiet — and that prompt was reported as the command's
// question. Freezing the shell makes the slow shell certain instead of rare.
func TestRunWaitsForAShellThatHasNotAnsweredYet(t *testing.T) {
	e := newEnv(t, bashShell)
	if env, code := pmx(t, e, "new", "--name", "sh"); code != 0 {
		t.Fatalf("new: %+v", env)
	}
	dumpJournalOnFailure(t, e, "sh")
	dir := terminalStatePath(e, "sh")

	// An idle shell: its prompt has been on screen longer than any quiet
	// threshold (set back rather than slept out; the idle shell writes nothing).
	old := time.Now().Add(-30 * time.Second)
	if err := os.Chtimes(filepath.Join(dir, "raw.log"), old, old); err != nil {
		t.Fatal(err)
	}

	pids := ttyProcesses(t, dir)
	for _, pid := range pids {
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			t.Fatalf("stop %d: %v", pid, err)
		}
	}
	resumed := false
	resume := func() {
		if !resumed {
			resumed = true
			for _, pid := range pids {
				_ = syscall.Kill(pid, syscall.SIGCONT)
			}
		}
	}
	t.Cleanup(resume)
	// tmux resumes a pane process that stops (it sends SIGCONT), so there the
	// shell cannot be held back and the case cannot be set up.
	time.Sleep(200 * time.Millisecond)
	if !allStopped(t, pids) {
		t.Skip("the backend resumed the stopped shell (tmux continues stopped panes); the built-in backend runs this case")
	}

	collect := pmxAsync(t, e, "run", "sh", "echo answered-$((6*7))")
	// While the shell is frozen nothing it could answer reaches the journal,
	// so every poll run makes in this window sees only the idle prompt.
	time.Sleep(1500 * time.Millisecond)
	resume()
	env, code := collect()
	if code != 0 || env.Status != "done" || !strings.Contains(env.Output, "answered-42") {
		b, _ := json.Marshal(env)
		t.Fatalf("run against a shell that had not answered yet: exit %d, %s", code, b)
	}
}

// allStopped reports whether every pid is in the stopped state.
func allStopped(t *testing.T, pids []int) bool {
	t.Helper()
	for _, pid := range pids {
		out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(out)), "T") {
			return false
		}
	}
	return true
}

// ttyProcesses lists the processes on the terminal's pane tty: the idle shell.
func ttyProcesses(t *testing.T, dir string) []int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Tty string `json:"tty"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Tty == "" {
		t.Fatalf("no tty in meta.json: %v %s", err, raw)
	}
	out, err := exec.Command("ps", "-t", strings.TrimPrefix(meta.Tty, "/dev/"), "-o", "pid=").Output()
	if err != nil {
		t.Fatalf("ps -t %s: %v", meta.Tty, err)
	}
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if pid, err := strconv.Atoi(f); err == nil {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 {
		t.Fatalf("no process on %s", meta.Tty)
	}
	return pids
}
