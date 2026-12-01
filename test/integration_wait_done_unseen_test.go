//go:build integration

// wait --done after `run` returned running or awaiting-input: the completion
// the caller was told to wait for may land before the wait starts. Nothing
// records it — settlement is lazy — so the wait must recognise a completion no
// caller has been told about yet, while still ignoring one that a previous
// wait already reported. Shares the harness with the other files.
package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// secretPrompt is the reported command: a password prompt that, once
// answered, finishes within milliseconds.
const secretPrompt = `sh -c 'printf "Password: "; stty -echo; IFS= read -r s; stty echo; printf "\nok\n"'`

// waitDoneTimed runs wait --done and reports how long it took.
func waitDoneTimed(t *testing.T, e tenv, name, timeout string) (output.Envelope, int, time.Duration) {
	t.Helper()
	start := time.Now()
	env, code := pmx(t, e, "wait", name, "--done", "--timeout", timeout)
	took := time.Since(start)
	t.Logf("wait %s --done --timeout %s -> status=%q exit=%v output=%q after %s",
		name, timeout, env.Status, fmtExit(env.ExitCode), env.Output, took.Round(time.Millisecond))
	return env, code, took
}

func fmtExit(ec *int) string {
	if ec == nil {
		return "nil"
	}
	return strconv.Itoa(*ec)
}

// cmdEnds returns the cmd_end events recorded for command id.
func cmdEnds(t *testing.T, e tenv, name string, id int) []core.Event {
	t.Helper()
	var out []core.Event
	for _, ev := range readEvents(t, e, name) {
		if ev.Type == core.EvCmdEnd && ev.CmdID == id {
			out = append(out, ev)
		}
	}
	return out
}

// lastCmdID is the id of the most recent cmd_start.
func lastCmdID(t *testing.T, e tenv, name string) int {
	t.Helper()
	id := -1
	for _, ev := range readEvents(t, e, name) {
		if ev.Type == core.EvCmdStart {
			id = ev.CmdID
		}
	}
	if id < 0 {
		t.Fatalf("no cmd_start in %s's index", name)
	}
	return id
}

func wantPromptDone(t *testing.T, env output.Envelope, code int, took time.Duration, limit time.Duration) {
	t.Helper()
	if code != 0 || env.Status != "done" {
		t.Fatalf("wait --done: code=%d env=%+v after %s, want done", code, env, took)
	}
	if took > limit {
		t.Fatalf("wait --done took %s, want < %s: the completion was already there", took, limit)
	}
	if env.ExitCode == nil || *env.ExitCode != 0 {
		t.Fatalf("exit_code = %v, want 0", env.ExitCode)
	}
}

// TestWaitDoneSeesACompletionThatLandedBeforeIt is case (a), the sequence an
// agent follows after answering a prompt: run returns awaiting-input, send
// answers it, the command finishes within milliseconds, and only then does the
// agent run the wait it was told to. It used to sit out its whole deadline.
func TestWaitDoneSeesACompletionThatLandedBeforeIt(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	if env, _ := pmx(t, e, "run", "t1", secretPrompt, "--timeout", "3s"); env.Status != "awaiting-input" {
		t.Fatalf("run: %+v, want awaiting-input", env)
	}
	id := lastCmdID(t, e, "t1")
	if env, _ := pmx(t, e, "send", "t1", "--text", "x", "--enter"); env.Status != "sent" {
		t.Fatalf("send: %+v", env)
	}
	time.Sleep(1500 * time.Millisecond) // the command is long finished; nothing recorded it

	waitStart := time.Now()
	env, code, took := waitDoneTimed(t, e, "t1", "10s")
	waitEnd := time.Now()
	wantPromptDone(t, env, code, took, 4*time.Second)
	if !strings.Contains(env.Output, "ok") {
		t.Fatalf("output = %q, want the command's output", env.Output)
	}
	// The wait that reported the completion records it, so the index carries
	// an end for the command instead of leaving it to the next run. export
	// reads both fields: ts is when the wait observed the completion, offset
	// is where the completion mark starts in raw.log.
	ends := cmdEnds(t, e, "t1", id)
	if len(ends) != 1 {
		t.Fatalf("cmd_end events for #%d = %d, want exactly 1", id, len(ends))
	}
	if ts := ends[0].TS; ts.Before(waitStart) || ts.After(waitEnd) {
		t.Fatalf("cmd_end ts %s is outside the wait [%s, %s]", ts, waitStart, waitEnd)
	}
	raw, err := os.ReadFile(filepath.Join(terminalStatePath(e, "t1"), "raw.log"))
	if err != nil {
		t.Fatal(err)
	}
	if off := ends[0].Offset; off < 0 || off >= int64(len(raw)) || !strings.HasPrefix(string(raw[off:]), "\x1b]133;D") {
		t.Fatalf("cmd_end offset %d does not point at the completion mark (raw.log is %d bytes)", off, len(raw))
	}
	// Reported once is reported: a second subscriber is waiting for the next
	// command, not this one.
	env, _, _ = waitDoneTimed(t, e, "t1", "2s")
	if env.Status != "timeout" {
		t.Fatalf("second wait --done: %+v, want timeout — that completion was already reported", env)
	}
}

// TestWaitDoneAfterAnAnswerFollowsTheCommand is case (b): the answer is sent
// and the wait starts while the command is still working.
func TestWaitDoneAfterAnAnswerFollowsTheCommand(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	cmd := `sh -c 'printf "Password: "; stty -echo; IFS= read -r s; stty echo; printf "\n"; sleep 2; echo ok'`
	if env, _ := pmx(t, e, "run", "t1", cmd, "--timeout", "3s"); env.Status != "awaiting-input" {
		t.Fatalf("run: %+v, want awaiting-input", env)
	}
	answered := time.Now()
	pmx(t, e, "send", "t1", "--text", "x", "--enter")

	env, code, _ := waitDoneTimed(t, e, "t1", "15s")
	wantPromptDone(t, env, code, 0, 15*time.Second)
	if since := time.Since(answered); since < 2*time.Second || since > 8*time.Second {
		t.Fatalf("wait returned %s after the answer, want ~2s (when the command finished)", since)
	}
	if !strings.Contains(env.Output, "ok") {
		t.Fatalf("output = %q, want the command's output", env.Output)
	}
}

// TestWaitDoneAfterRunningSeesALaterCompletion is the plain case, no prompt:
// run times out into running, the agent does nothing for a while, then waits.
func TestWaitDoneAfterRunningSeesALaterCompletion(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	if env, _ := pmx(t, e, "run", "t1", "sleep 1; echo slept; (exit 5)", "--timeout", "100ms"); env.Status != "running" {
		t.Fatalf("run: %+v, want running", env)
	}
	time.Sleep(2 * time.Second)

	env, code, took := waitDoneTimed(t, e, "t1", "5s")
	if code != 0 || env.Status != "done" || took > 3*time.Second {
		t.Fatalf("wait --done: code=%d env=%+v after %s, want done at once", code, env, took)
	}
	if env.ExitCode == nil || *env.ExitCode != 5 {
		t.Fatalf("exit_code = %v, want 5", env.ExitCode)
	}
	if !strings.Contains(env.Output, "slept") {
		t.Fatalf("output = %q, want the command's output", env.Output)
	}
	// duration_ms would be measured to now, not to when it finished: omit it.
	if env.DurationMS != nil {
		t.Fatalf("duration_ms = %d for a completion that predates the wait; want none", *env.DurationMS)
	}
}

// TestWaitDoneDoesNotRedeliverAReportedCompletion is the anti-pattern the
// in-flight rule exists for: a command whose completion one wait already
// reported must not wake the next subscriber, which is waiting for the next
// command. Both the completion reported by a wait that was blocked on it and
// one reported by a run are covered.
func TestWaitDoneDoesNotRedeliverAReportedCompletion(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	if env, _ := pmx(t, e, "run", "t1", "sleep 1; echo late", "--timeout", "100ms"); env.Status != "running" {
		t.Fatalf("run: %+v, want running", env)
	}
	if env, _, _ := waitDoneTimed(t, e, "t1", "10s"); env.Status != "done" {
		t.Fatalf("first wait --done: %+v, want done", env)
	}
	time.Sleep(500 * time.Millisecond)
	if env, _, _ := waitDoneTimed(t, e, "t1", "2s"); env.Status != "timeout" {
		t.Fatalf("second wait --done: %+v, want timeout — that completion was already reported", env)
	}

	if env, _ := pmx(t, e, "run", "t1", "echo settled", "--timeout", "10s"); env.Status != "done" {
		t.Fatalf("run: %+v err=%+v, want done", env, env.Error)
	}
	if env, _, _ := waitDoneTimed(t, e, "t1", "2s"); env.Status != "timeout" {
		t.Fatalf("wait --done after a done run: %+v, want timeout", env)
	}
}

// TestWaitDoneBroadcastsAReportedRunningCommand: several subscribers armed on
// the command run reported as running are all woken by its one completion,
// and it is recorded once, not once per subscriber.
func TestWaitDoneBroadcastsAReportedRunningCommand(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	if env, _ := pmx(t, e, "run", "t1", "sleep 2; echo shared; (exit 4)", "--timeout", "100ms"); env.Status != "running" {
		t.Fatalf("run: %+v, want running", env)
	}
	id := lastCmdID(t, e, "t1")
	var subs []func() (output.Envelope, int)
	for i := 0; i < 4; i++ {
		subs = append(subs, pmxAsync(t, e, "wait", "t1", "--done", "--timeout", "20s"))
	}
	for i, collect := range subs {
		env, code := collect()
		if code != 0 || env.Status != "done" || env.ExitCode == nil || *env.ExitCode != 4 {
			t.Fatalf("subscriber %d: code=%d env=%+v, want done exit 4", i, code, env)
		}
		if !strings.Contains(env.Output, "shared") {
			t.Fatalf("subscriber %d output = %q", i, env.Output)
		}
	}
	if ends := cmdEnds(t, e, "t1", id); len(ends) != 1 {
		t.Fatalf("cmd_end events for #%d = %d, want exactly 1", id, len(ends))
	}
}

// TestWaitAfterAGatedRunIgnoresTheCommandBeforeIt: run reported the first
// command running, it finished unreported, and the agent then asked to run a
// second one, which the approval policy held back. The agent has moved on — a
// run would have recorded the first command's end itself, had the gate not
// stopped it first — so neither --done nor the --human wait the agent is told
// to run may hand back the first command's completion as if it were news.
func TestWaitAfterAGatedRunIgnoresTheCommandBeforeIt(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx(t, e, "new", "--name", "t1")

	if env, _ := pmx(t, e, "run", "t1", "sleep 1; echo first", "--timeout", "100ms"); env.Status != "running" {
		t.Fatalf("run: %+v, want running", env)
	}
	time.Sleep(2 * time.Second)
	if env, _ := pmx(t, e, "run", "t1", "echo approve-me"); env.Status != "pending-approval" {
		t.Fatalf("gated run: %+v, want pending-approval", env)
	}

	if env, _, _ := waitDoneTimed(t, e, "t1", "2s"); env.Status != "timeout" {
		t.Fatalf("wait --done while a run awaits approval: %+v, want timeout", env)
	}
	start := time.Now()
	env, _ := pmx(t, e, "wait", "t1", "--human", "--timeout", "2s")
	t.Logf("wait --human -> status=%q output=%q after %s", env.Status, env.Output, time.Since(start).Round(time.Millisecond))
	if env.Status != "timeout" {
		t.Fatalf("wait --human while a run awaits approval: %+v, want timeout (no decision yet)", env)
	}
}

// TestWaitDoneSeesAnApprovedRunThatAlreadyFinished: an approved run is an
// ordinary command (cmd_start at approval), so a wait --done started after it
// finished still reports it — the race wait --human's follow-through exists to
// avoid does not lose the result any more.
func TestWaitDoneSeesAnApprovedRunThatAlreadyFinished(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx(t, e, "new", "--name", "t1")

	env, _ := pmx(t, e, "run", "t1", "echo approve-me; echo result-$((40+2))")
	if env.Status != "pending-approval" || env.Approval == nil {
		t.Fatalf("gated run: %+v", env)
	}
	if ok := pmxAtTerminal(t, e, "approve", "t1", "--id", env.Approval.ID); ok.Status != "approved" {
		t.Fatalf("approve: %+v", ok)
	}
	time.Sleep(1500 * time.Millisecond) // finished long before the wait starts

	got, code, took := waitDoneTimed(t, e, "t1", "10s")
	if code != 0 || got.Status != "done" || took > 4*time.Second || !strings.Contains(got.Output, "result-42") {
		t.Fatalf("wait --done after an approved run finished: code=%d env=%+v after %s", code, got, took)
	}
}
