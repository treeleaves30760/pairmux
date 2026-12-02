package cli

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
)

func TestKillFlagsError(t *testing.T) {
	cases := []struct {
		all, server bool
		pos         int
		want        string // substring; "" = valid
	}{
		{false, false, 1, ""},
		{true, false, 0, ""},
		{true, true, 0, ""},
		{true, false, 1, "either --all or a name"},
		{true, true, 1, "either --all or a name"},
		{false, true, 1, "never with a name"},
		{false, true, 0, "--server needs --all"},
		{false, false, 0, ""}, // no name: cmdKill's own usage error
	}
	for _, tc := range cases {
		got := killFlagsError(tc.all, tc.server, tc.pos)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("killFlagsError(all=%v, server=%v, pos=%d) = %q, want %q", tc.all, tc.server, tc.pos, got, tc.want)
		}
	}
}

// killFake records the kill calls of kill --all --server.
type killFake struct {
	fakeBuiltin
	backend    string
	running    bool
	killServer error
	unmanaged  []string
	calls      []string
}

func (f *killFake) Backend() string  { return f.backend }
func (f *killFake) HasSession() bool { return f.running }
func (f *killFake) KillWindowOf(id string) error {
	f.calls = append(f.calls, "kill-window "+id)
	return nil
}
func (f *killFake) KillServer() error {
	f.calls = append(f.calls, "kill-server")
	return f.killServer
}

// killFakeTmux adds the tmux backend's UnmanagedWindows.
type killFakeTmux struct{ *killFake }

func (f killFakeTmux) UnmanagedWindows() ([]string, error) { return f.unmanaged, nil }

func killCtx(t *testing.T, buf *bytes.Buffer, m mux.Mux) *Ctx {
	return &Ctx{Mux: m, JSON: true, StateDir: t.TempDir(), Stdout: buf}
}

func twoPanes() []mux.PaneInfo {
	return []mux.PaneInfo{{PaneID: "%1", Window: "web", Name: "web"}, {PaneID: "%0", Window: "api", Name: "api"}}
}

func TestKillServerFlagUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"--server"}, {"build", "--server"}, {"--all", "--server", "build"}} {
		var buf bytes.Buffer
		f := &killFake{fakeBuiltin: fakeBuiltin{panes: twoPanes()}, backend: mux.BackendBuiltin, running: true}
		if rc := killCtx(t, &buf, f).cmdKill(args); rc != 2 {
			t.Fatalf("%v: rc = %d, want 2: %s", args, rc, buf.String())
		}
		e := decode(t, &buf)
		if e.Error == nil || e.Error.Code != output.CodeBadArgs || len(e.Next) == 0 {
			t.Fatalf("%v: envelope = %+v", args, e)
		}
		if len(f.calls) != 0 {
			t.Fatalf("%v: a usage error killed: %v", args, f.calls)
		}
	}
}

func TestKillAllServerEnvelope(t *testing.T) {
	var buf bytes.Buffer
	f := &killFake{fakeBuiltin: fakeBuiltin{panes: twoPanes()}, backend: mux.BackendBuiltin, running: true}
	if rc := killCtx(t, &buf, f).cmdKill([]string{"--all", "--server"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	e := decode(t, &buf)
	if !e.OK || e.Status != "killed" || e.Server != "stopped" || e.Output != "api\nweb" {
		t.Fatalf("envelope = %+v", e)
	}
	if len(e.Next) < 2 || !strings.Contains(e.Next[0], "stopped") || !strings.Contains(e.Next[0], "no process, socket, lock or log") ||
		!strings.Contains(e.Next[1], "journals retained") {
		t.Fatalf("next = %q", e.Next)
	}
	if got := strings.Join(f.calls, ","); got != "kill-window %1,kill-window %0,kill-server" {
		t.Fatalf("calls = %s (the server must be stopped after the terminals)", got)
	}
}

// TestKillAllWithoutServerLeavesTheServer: plain --all is unchanged.
func TestKillAllWithoutServerLeavesTheServer(t *testing.T) {
	var buf bytes.Buffer
	f := &killFake{fakeBuiltin: fakeBuiltin{panes: twoPanes()}, backend: mux.BackendBuiltin, running: true}
	if rc := killCtx(t, &buf, f).cmdKill([]string{"--all"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	e := decode(t, &buf)
	if e.Server != "" || strings.Contains(strings.Join(f.calls, ","), "kill-server") || strings.Contains(buf.String(), `"server"`) {
		t.Fatalf("envelope = %+v, calls = %v", e, f.calls)
	}
}

func TestKillAllServerNoServerIsSuccess(t *testing.T) {
	var buf bytes.Buffer
	f := &killFake{backend: mux.BackendBuiltin, killServer: muxd.ErrNoServer}
	if rc := killCtx(t, &buf, f).cmdKill([]string{"--all", "--server"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	e := decode(t, &buf)
	if !e.OK || e.Server != "not_running" || e.Output != "" || !strings.Contains(e.Next[0], "no server was running") {
		t.Fatalf("envelope = %+v", e)
	}
}

// TestKillAllServerGoneByItself: tmux exits once its session's last window
// is gone; a server that was running counts as stopped.
func TestKillAllServerGoneByItself(t *testing.T) {
	var buf bytes.Buffer
	f := &killFake{fakeBuiltin: fakeBuiltin{panes: twoPanes()}, backend: mux.BackendTmux, running: true,
		killServer: errors.New("exit status 1: no server running on /tmp/tmux-501/x")}
	if rc := killCtx(t, &buf, killFakeTmux{f}).cmdKill([]string{"--all", "--server"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	if e := decode(t, &buf); e.Server != "stopped" {
		t.Fatalf("envelope = %+v", e)
	}
}

func TestKillAllServerFailure(t *testing.T) {
	var buf bytes.Buffer
	f := &killFake{fakeBuiltin: fakeBuiltin{panes: twoPanes()}, backend: mux.BackendBuiltin, running: true,
		killServer: errors.New("built-in multiplexer: server for \"x\" (pid 7) still running 10s after kill-server")}
	if rc := killCtx(t, &buf, f).cmdKill([]string{"--all", "--server"}); rc != 1 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	e := decode(t, &buf)
	if e.Error == nil || e.Error.Code != output.CodeTmux || !strings.Contains(e.Error.Message, "terminals killed (api, web)") ||
		!strings.Contains(e.Error.Message, "still running") {
		t.Fatalf("envelope = %+v", e)
	}
}

// TestKillAllServerRefusesForeignWindows: a tmux server holding windows
// pairmux does not manage is not stopped, and nothing is killed.
func TestKillAllServerRefusesForeignWindows(t *testing.T) {
	var buf bytes.Buffer
	f := &killFake{fakeBuiltin: fakeBuiltin{panes: twoPanes()}, backend: mux.BackendTmux, running: true,
		unmanaged: []string{"pairmux:3 (vim)", "work:0 (zsh)"}}
	if rc := killCtx(t, &buf, killFakeTmux{f}).cmdKill([]string{"--all", "--server"}); rc != 1 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	e := decode(t, &buf)
	if e.Error == nil || e.Error.Code != output.CodeBusy || !strings.Contains(e.Error.Message, "2 window(s) pairmux does not manage (pairmux:3 (vim), work:0 (zsh))") ||
		!strings.Contains(e.Error.Message, "nothing was killed") || len(e.Next) != 1 || !strings.HasPrefix(e.Next[0], "pairmux kill --all ") {
		t.Fatalf("envelope = %+v", e)
	}
	if len(f.calls) != 0 {
		t.Fatalf("refused, yet called: %v", f.calls)
	}
}

func TestKillServerHumanText(t *testing.T) {
	var buf bytes.Buffer
	f := &killFake{fakeBuiltin: fakeBuiltin{panes: twoPanes()}, backend: mux.BackendBuiltin, running: true}
	c := killCtx(t, &buf, f)
	c.JSON = false
	if rc := c.cmdKill([]string{"--all", "--server"}); rc != 0 {
		t.Fatalf("rc = %d: %s", rc, buf.String())
	}
	out := buf.String()
	if !strings.HasPrefix(out, "killed  server=stopped\n") || !strings.Contains(out, `server of endpoint "pmx-fake" stopped`) {
		t.Fatalf("human output = %q", out)
	}
}

// TestKillAllServerFilesLeft: a server that is gone but left a file another
// process kept open (Windows) is a success, with the leftover reported.
func TestKillAllServerFilesLeft(t *testing.T) {
	left := fmt.Errorf(`built-in multiplexer: "x": %w after 10s: remove C:\run\x.lock: in use`, muxd.ErrEndpointFilesLeft)
	for _, tc := range []struct {
		name    string
		running bool
		err     error
		server  string
	}{
		{"stopped", true, left, "stopped"},
		{"no server", false, fmt.Errorf("%w; %w", muxd.ErrNoServer, left), "not_running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			f := &killFake{backend: mux.BackendBuiltin, running: tc.running, killServer: tc.err}
			if rc := killCtx(t, &buf, f).cmdKill([]string{"--all", "--server"}); rc != 0 {
				t.Fatalf("rc = %d: %s", rc, buf.String())
			}
			e := decode(t, &buf)
			if !e.OK || e.Server != tc.server || !strings.Contains(e.Next[0], "could not be removed") ||
				!strings.Contains(e.Next[0], `x.lock`) || strings.Contains(e.Next[0], "no process, socket, lock or log left") {
				t.Fatalf("envelope = %+v", e)
			}
		})
	}
}
