//go:build integration

package integration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWaitStableHumanFollowsApprovedRun: --stable alongside --human on a
// command held by the approval policy. While the request is pending the
// screen is still by construction, and once approved the wait follows the run
// — so neither the hold nor the run's own pause may end the wait as "stable":
// the agent gets the approved command's result, as with --human alone.
func TestWaitStableHumanFollowsApprovedRun(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx(t, e, "new", "--name", "t1")

	const cmd = "echo approve-me; sleep 2; echo finished-$((40+2))"
	env, _ := pmx(t, e, "run", "t1", cmd)
	if env.Status != "pending-approval" || env.Approval == nil {
		t.Fatalf("gated run: %+v", env)
	}
	collect := pmxAsync(t, e, "wait", "t1", "--human", "--stable", "600", "--timeout", "30s")
	time.Sleep(1500 * time.Millisecond) // longer than the window: a held screen must not count

	approved := pmxAtTerminal(t, e, "approve", "t1", "--id", env.Approval.ID)
	if !approved.OK || approved.Status != "approved" {
		t.Fatalf("approve: %+v", approved)
	}
	woke, _ := collect()
	if woke.Status != "done" || !strings.Contains(woke.Output, "finished-42") {
		t.Fatalf("wait --human --stable after approve = %+v, want the run's done", woke)
	}
}

// TestWaitStableNotify: the summons fires for a --stable wait and its
// delivery report rides on the stable result; the retry hint of a timed-out
// one keeps --stable, its masks and --notify.
func TestWaitStableNotify(t *testing.T) {
	e := newEnv(t, bashShell)
	hits := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits <- struct{}{} }))
	defer srv.Close()
	conf := filepath.Join(e.home, ".config", "pairmux", "notify.conf")
	if err := os.MkdirAll(filepath.Dir(conf), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("webhook+"+srv.URL+"/hook\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := startFakeTUI(t, e, "tui", "hello")

	env, code := pmx(t, e, "wait", f.name, "--stable", "600", "--notify", "--timeout", "15s")
	if code != 0 || env.Status != "stable" {
		t.Fatalf("wait --stable --notify: code=%d %+v", code, env)
	}
	var sent bool
	for _, d := range env.Notified {
		if d.Target == "webhook "+srv.URL && d.Status == "sent" {
			sent = true
		}
	}
	if !sent {
		t.Fatalf("notified = %+v, want the webhook sent on the stable result", env.Notified)
	}
	select {
	case <-hits:
	case <-time.After(5 * time.Second):
		t.Fatal("the webhook was never called")
	}

	f.set(t, "busy")
	f.waitScreen(t, e, "working")
	env, _ = pmx(t, e, "wait", f.name, "--stable", "600", "--ignore-rows", "-1", "--pattern", "never-printed", "--notify", "--timeout", "1s")
	if env.Status != "timeout" ||
		!strings.Contains(strings.Join(env.Next, "\n"), "pairmux wait tui --pattern never-printed --notify --stable 600 --ignore-rows -1 --timeout 2s") {
		t.Fatalf("retry hint: %+v", env)
	}
}
