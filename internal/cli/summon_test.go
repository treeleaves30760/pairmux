package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/push"
	"github.com/treeleaves30760/pairmux/internal/state"
	"github.com/treeleaves30760/pairmux/internal/tmux"
)

func TestHumanAddressFromTheTop(t *testing.T) {
	root := t.TempDir()
	mkLayerTerm(t, root, core.DefaultSocket, "worker")
	workerLayer := state.ChildSocket(core.DefaultSocket, "worker")
	mkLayerTerm(t, root, workerLayer, "tests")
	deepLayer := state.ChildSocket(workerLayer, "tests")

	tests := []struct {
		socket, leaf, path, attach string
	}{
		{core.DefaultSocket, "worker", "worker", "pairmux attach worker"},
		// A sub-agent waiting on its own terminal names it as the human reaches it.
		{workerLayer, "tests", "worker/tests", "pairmux attach worker/tests"},
		{deepLayer, "unit", "worker/tests/unit", "pairmux attach worker/tests/unit"},
		// Not below the default endpoint: address it by socket.
		{"custom", "build", "build", "pairmux --socket custom attach build"},
	}
	for _, tt := range tests {
		c := &Ctx{Mux: tmux.New(tt.socket), StateDir: root}
		path, attach := c.humanAddress(tt.leaf)
		if path != tt.path || attach != tt.attach {
			t.Fatalf("humanAddress on %s: %q, %q; want %q, %q", tt.socket, path, attach, tt.path, tt.attach)
		}
	}
}

// stubSummons replaces the notifier, the push configuration and the push
// deadline for one test.
func stubSummons(t *testing.T, cfg push.Config, desktopErr error) *[]string {
	t.Helper()
	var desktop []string
	oldD, oldL, oldT := desktopNotify, loadPush, pushTimeout
	desktopNotify = func(title, body string) error { desktop = append(desktop, body); return desktopErr }
	loadPush = func() push.Config { return cfg }
	pushTimeout = 2 * time.Second
	t.Cleanup(func() { desktopNotify, loadPush, pushTimeout = oldD, oldL, oldT })
	return &desktop
}

func webhookTarget(t *testing.T, url string) push.Target {
	t.Helper()
	tg, err := push.ParseTarget("webhook+" + url)
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func waitTargetAt(t *testing.T, root, socket, name string) *waitTarget {
	mkLayerTerm(t, root, socket, name)
	dir := filepath.Join(state.SocketDirFor(root, mux.BackendTmux, socket), name)
	return &waitTarget{name: name, term: &state.Terminal{Name: name, Dir: dir,
		Meta: core.Meta{Name: name, Cwd: filepath.Join(root, "src", "shop-api")}}}
}

func TestSummonHumanPushesAndRateLimits(t *testing.T) {
	bodies := make(chan []byte, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies <- b
	}))
	defer srv.Close()
	root := t.TempDir()
	mkLayerTerm(t, root, core.DefaultSocket, "worker")
	layer := state.ChildSocket(core.DefaultSocket, "worker")
	wt := waitTargetAt(t, root, layer, "tests")
	desktop := stubSummons(t, push.Config{Source: push.SourceFile,
		Targets: []push.Target{webhookTarget(t, srv.URL+"/SECRET-PATH")}}, nil)

	c := &Ctx{Mux: tmux.New(layer), StateDir: root}
	s := c.summonHuman([]*waitTarget{wt})
	s.result = <-s.done // let the push finish before reading the outcome
	got := s.deliveries()
	want := []output.Delivery{{Target: "desktop", Status: "sent"}, {Target: "webhook " + srv.URL, Status: "sent"}}
	if !equalDeliveries(got, want) {
		t.Fatalf("deliveries = %+v", got)
	}
	if len(*desktop) != 1 || (*desktop)[0] != "terminal worker/tests needs your attention" {
		t.Fatalf("desktop = %q", *desktop)
	}
	var payload map[string]any
	if err := json.Unmarshal(<-bodies, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["title"] != "pairmux: worker/tests (shop-api) needs you" ||
		!strings.Contains(payload["message"].(string), "Attach: pairmux attach worker/tests") {
		t.Fatalf("payload = %v", payload)
	}

	// A second summons inside the window is not pushed; the desktop still is.
	s = c.summonHuman([]*waitTarget{wt})
	got = s.deliveries()
	if len(got) != 2 || got[0].Status != "sent" || got[1].Status != "skipped" ||
		!strings.HasPrefix(got[1].Detail, "already notified") {
		t.Fatalf("rate-limited deliveries = %+v", got)
	}
	select {
	case b := <-bodies:
		t.Fatalf("rate-limited summons pushed: %s", b)
	case <-time.After(100 * time.Millisecond):
	}

	// Once the window has passed, it pushes again.
	push.MarkSent(wt.term.Dir, time.Now().Add(-2*push.RateWindow))
	s = c.summonHuman([]*waitTarget{wt})
	s.result = <-s.done
	if got := s.deliveries(); got[1].Status != "sent" {
		t.Fatalf("after the window: %+v", got)
	}
}

// TestSummonHumanNeverBlocks: a target that does not answer leaves the wait
// free to end, and is then reported as cancelled, not as delivered.
func TestSummonHumanNeverBlocks(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	root := t.TempDir()
	wt := waitTargetAt(t, root, core.DefaultSocket, "build")
	stubSummons(t, push.Config{Source: push.SourceEnv, Targets: []push.Target{webhookTarget(t, srv.URL+"/h")}},
		errors.New("notify-send not found"))

	c := &Ctx{Mux: tmux.New(core.DefaultSocket), StateDir: root}
	start := time.Now()
	s := c.summonHuman([]*waitTarget{wt})
	got := s.deliveries()
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("summons blocked for %s", time.Since(start))
	}
	want := []output.Delivery{
		{Target: "desktop", Status: "failed", Detail: "notify-send not found"},
		{Target: "webhook " + srv.URL, Status: "cancelled", Detail: "the wait ended first"},
	}
	if !equalDeliveries(got, want) {
		t.Fatalf("deliveries = %+v", got)
	}
}

func TestSummonHumanReportsConfigProblems(t *testing.T) {
	root := t.TempDir()
	wt := waitTargetAt(t, root, core.DefaultSocket, "build")
	stubSummons(t, push.Config{Source: push.SourceFile, Problems: []string{"line 2: bad notify target: empty"}}, nil)
	c := &Ctx{Mux: tmux.New(core.DefaultSocket), StateDir: root}
	got := c.summonHuman([]*waitTarget{wt}).deliveries()
	want := []output.Delivery{{Target: "desktop", Status: "sent"},
		{Target: "config", Status: "failed", Detail: "line 2: bad notify target: empty"}}
	if !equalDeliveries(got, want) {
		t.Fatalf("deliveries = %+v", got)
	}
}

func equalDeliveries(a, b []output.Delivery) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// clearAgentMarkers makes this test process look like a human's shell, however
// the test runner itself was started.
func clearAgentMarkers(t *testing.T) {
	t.Helper()
	for _, k := range append([]string{ScopeEnv, NameEnv}, agentShellEnv...) {
		t.Setenv(k, "")
	}
}

func TestNotifyCommandNeverPrintsCredentials(t *testing.T) {
	clearAgentMarkers(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(push.EnvTargets, "")
	t.Setenv(push.EnvCmd, "")
	hits := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.URL.Path
	}))
	defer srv.Close()
	oldD, oldIn := desktopNotify, notifyStdin
	desktopNotify = func(string, string) error { return nil }
	t.Cleanup(func() { desktopNotify, notifyStdin = oldD, oldIn })

	var buf bytes.Buffer
	c := &Ctx{Mux: tmux.New("pmx-unit-nonexistent"), JSON: true, StateDir: t.TempDir(), Stdout: &buf}
	// add reads the target from stdin when none is given.
	notifyStdin = strings.NewReader("webhook+" + srv.URL + "/SECRET-TOKEN\n")
	if rc := c.cmdNotify([]string{"add"}); rc != 0 {
		t.Fatalf("add rc=%d: %s", rc, buf.String())
	}
	if rc := c.cmdNotify(nil); rc != 0 {
		t.Fatalf("status rc=%d: %s", rc, buf.String())
	}
	if rc := c.cmdNotify([]string{"test"}); rc != 0 {
		t.Fatalf("test rc=%d: %s", rc, buf.String())
	}
	if p := <-hits; p != "/SECRET-TOKEN" {
		t.Fatalf("test notification went to %q", p)
	}
	out := buf.String()
	if strings.Contains(out, "SECRET") {
		t.Fatalf("notify printed a credential:\n%s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var last output.Envelope
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	if last.Status != "sent" || len(last.Notified) != 2 || last.Notified[1].Target != "webhook "+srv.URL ||
		last.Notified[1].Status != "sent" {
		t.Fatalf("notify test envelope = %+v", last)
	}

	buf.Reset()
	if rc := c.cmdNotify([]string{"add", "https://example.com/a", "extra"}); rc != 2 {
		t.Fatalf("two targets: rc=%d", rc)
	}
	buf.Reset()
	if rc := c.cmdNotify([]string{"bogus"}); rc != 2 {
		t.Fatalf("unknown action: rc=%d", rc)
	}
}

// TestNotifyAddIsHumanOnly: an agent may read (redacted) and test the
// configuration, never extend it — a target it chose could be its own webhook
// or a cmd line run later in other sessions.
func TestNotifyAddIsHumanOnly(t *testing.T) {
	markers := append([]string{ScopeEnv, NameEnv}, agentShellEnv...)
	if len(markers) < 5 {
		t.Fatalf("markers = %v", markers)
	}
	oldIn := notifyStdin
	t.Cleanup(func() { notifyStdin = oldIn })
	for _, marker := range markers {
		t.Run(marker, func(t *testing.T) {
			clearAgentMarkers(t)
			t.Setenv(marker, "1")
			conf := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", conf)
			var buf bytes.Buffer
			c := &Ctx{Mux: tmux.New("pmx-unit-nonexistent"), JSON: true, StateDir: t.TempDir(), Stdout: &buf}
			notifyStdin = strings.NewReader("cmd touch /tmp/should-not-exist\n")
			if rc := c.cmdNotify([]string{"add"}); rc != 1 {
				t.Fatalf("add under %s: rc=%d %s", marker, rc, buf.String())
			}
			var env output.Envelope
			if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if env.Error == nil || env.Error.Code != output.CodeHumanOnly || !strings.Contains(env.Error.Message, marker) ||
				!strings.Contains(env.Error.Hint, "ask the human") {
				t.Fatalf("refusal = %+v", env.Error)
			}
			if _, err := os.Stat(filepath.Join(conf, "pairmux", "notify.conf")); err == nil {
				t.Fatal("the refused add wrote the config file")
			}
			// Reading and testing stay open to agents.
			buf.Reset()
			if rc := c.cmdNotify(nil); rc != 0 {
				t.Fatalf("status under %s: rc=%d", marker, rc)
			}
		})
	}
	t.Run("human", func(t *testing.T) {
		clearAgentMarkers(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		var buf bytes.Buffer
		c := &Ctx{Mux: tmux.New("pmx-unit-nonexistent"), JSON: true, StateDir: t.TempDir(), Stdout: &buf}
		notifyStdin = strings.NewReader("https://ntfy.sh/topic\n") // a pipe, not a tty: still allowed
		if rc := c.cmdNotify([]string{"add"}); rc != 0 {
			t.Fatalf("human add: rc=%d %s", rc, buf.String())
		}
	})
}

// TestNoteNotifyMixups: note and notify are one letter apart, and each points
// at the other when the words make the mistake plain.
func TestNoteNotifyMixups(t *testing.T) {
	root := t.TempDir()
	socket := "pmx-unit-mixup"
	mkLayerTerm(t, root, socket, "deploy")
	mkLayerTerm(t, root, socket, "test") // a real terminal named like an action
	run := func(args ...string) (int, output.Envelope) {
		var buf bytes.Buffer
		c := &Ctx{Mux: tmux.New(socket), JSON: true, StateDir: root, Stdout: &buf}
		var rc int
		if args[0] == "note" {
			rc = c.cmdNote(args[1:])
		} else {
			rc = c.cmdNotify(args[1:])
		}
		var env output.Envelope
		if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
			t.Fatalf("%v: %v: %s", args, err, buf.String())
		}
		return rc, env
	}
	hint := func(env output.Envelope) string {
		if env.Error == nil {
			return ""
		}
		return env.Error.Hint
	}

	want := `"deploy" is not a notify action — to leave a message for the agent in terminal deploy use: pairmux note deploy "<text>"`
	if rc, env := run("notify", "deploy"); rc != 2 || hint(env) != want {
		t.Fatalf("notify deploy: rc=%d hint=%q", rc, hint(env))
	}
	if rc, env := run("notify", "ghost", "fixed", "it"); rc != 2 || !strings.Contains(hint(env), "pairmux note ghost") {
		t.Fatalf("notify ghost fixed it: rc=%d hint=%q", rc, hint(env))
	}
	if rc, env := run("notify", "ghost"); rc != 2 || hint(env) != `unknown notify action "ghost" — status, add or test` {
		t.Fatalf("notify ghost: rc=%d hint=%q", rc, hint(env))
	}

	if rc, env := run("note", "add", "https://ntfy.sh/x"); rc != 1 || env.Error.Code != output.CodeNoTerminal ||
		!strings.Contains(hint(env), "pairmux notify add") {
		t.Fatalf("note add: rc=%d env=%+v", rc, env.Error)
	}
	if rc, env := run("note", "status"); rc != 2 || !strings.Contains(hint(env), "pairmux notify status") {
		t.Fatalf("note status: rc=%d hint=%q", rc, hint(env))
	}
	// A terminal that really is called test keeps note's ordinary behaviour.
	if rc, env := run("note", "test"); rc != 2 || strings.Contains(hint(env), "notify") {
		t.Fatalf("note test (existing): rc=%d hint=%q", rc, hint(env))
	}
}

func TestAgentContextOrder(t *testing.T) {
	clearAgentMarkers(t)
	if m, ok := agentContext(); ok || m != "" {
		t.Fatalf("no markers: %q, %v", m, ok)
	}
	t.Setenv(agentShellEnv[0], "1")
	t.Setenv(NameEnv, "worker")
	if m, ok := agentContext(); !ok || m != NameEnv {
		t.Fatalf("NameEnv before agent shells: %q, %v", m, ok)
	}
	t.Setenv(ScopeEnv, "pairmux-worker")
	if m, _ := agentContext(); m != ScopeEnv {
		t.Fatalf("ScopeEnv first: %q", m)
	}
}
