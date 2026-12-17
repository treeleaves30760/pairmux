package muxd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
)

func listedPane(t *testing.T, c *Client, id string) (mux.PaneInfo, bool) {
	t.Helper()
	panes, err := c.ListManaged()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range panes {
		if p.PaneID == id {
			return p, true
		}
	}
	return mux.PaneInfo{}, false
}

// A pane created with a size starts at it (the program's first look sees
// it), is listed with it and its program's pid, and returns to it — not to
// the default — after a fit and after the last human detaches.
func TestHomeSize(t *testing.T) {
	c := startServer(t)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "sized", Argv: sizeArgv(), Cols: 120, Rows: 40})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetPaneOption(id, core.PaneOptName, "sized")
	if s := screenOf(t, c, id); s.Cols != 120 || s.Rows != 40 {
		t.Fatalf("fresh sized pane = %+v", s)
	}
	if runtime.GOOS != "windows" {
		waitFor(t, "the program to start at 40x120", func() bool {
			s, _ := c.CapturePane(id, 0)
			return strings.HasPrefix(s, "size 40 120")
		})
	}
	p, ok := listedPane(t, c, id)
	if !ok || p.Pid <= 0 || p.Cols != 120 || p.Rows != 40 || p.Dead {
		t.Fatalf("listed %+v (found %v), want pid and 120x40", p, ok)
	}

	if err := c.FitPane(id, 80, 20); err != nil {
		t.Fatal(err)
	}
	if err := c.UnfitPane(id); err != nil {
		t.Fatal(err)
	}
	if s := screenOf(t, c, id); s.Cols != 120 || s.Rows != 40 {
		t.Fatalf("after unfit = %+v, want 120x40", s)
	}

	conn := attachRaw(t, c, id, 150, 45)
	if s := screenOf(t, c, id); s.Cols != 150 || s.Rows != 45 {
		t.Fatalf("attached = %+v, want the human's 150x45", s)
	}
	conn.Write(encodeFrame(frameDetach, nil))
	conn.Close()
	waitFor(t, "detach back to the pane's own size", func() bool {
		s, err := c.PaneScreen(id)
		return err == nil && s.Attached == 0 && s.Cols == 120 && s.Rows == 40
	})
	if runtime.GOOS != "windows" {
		waitFor(t, "the program to see 40x120 again", func() bool {
			s, _ := c.CapturePane(id, 0)
			return lastSizeLine(s) == "size 40 120"
		})
	}
}

// lastSizeLine is the last "size R C" line sizeArgv's program printed.
func lastSizeLine(screen string) string {
	last := ""
	for _, l := range strings.Split(screen, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "size ") {
			last = l
		}
	}
	return last
}

// The server records how a program ended, before the pane is listed dead.
func TestExitRecord(t *testing.T) {
	c := startServer(t)
	dir := t.TempDir()
	exitFile := journal.ExitPath(dir)
	id, err := c.NewWindow(mux.NewWindowReq{Name: "ends", Argv: scriptArgv("sleep 0.3; exit 3", "ping -n 2 127.0.0.1 >NUL & exit 3"), ExitFile: exitFile})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetPaneOption(id, core.PaneOptName, "ends")
	// Poll as a client would: whenever the pane is not listed alive, the
	// record must already be there.
	waitFor(t, "the pane to end", func() bool {
		p, ok := listedPane(t, c, id)
		if ok && !p.Dead {
			return false
		}
		if _, recorded := journal.ReadExit(dir); !recorded {
			t.Fatalf("pane listed=%v dead=%v with no exit record", ok, p.Dead)
		}
		return true
	})
	e, _ := journal.ReadExit(dir)
	if e.Code == nil || *e.Code != 3 || e.Signal != "" {
		t.Fatalf("exit record = %+v, want code 3", e)
	}
	if _, err := os.Stat(exitFile); err != nil {
		t.Fatal(err)
	}
}

func TestExitRecordSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows programs end with a code, never a signal")
	}
	c := startServer(t)
	dir := t.TempDir()
	id, err := c.NewWindow(mux.NewWindowReq{Name: "sig", Argv: []string{"/bin/sh", "-c", "sleep 0.2; kill -TERM $$; sleep 5"}, ExitFile: journal.ExitPath(dir)})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetPaneOption(id, core.PaneOptName, "sig")
	waitFor(t, "the exit record", func() bool { _, ok := journal.ReadExit(dir); return ok })
	if e, _ := journal.ReadExit(dir); e.Signal != "TERM" || e.Code != nil {
		t.Fatalf("exit record = %+v, want signal TERM", e)
	}
}

// A pane killed by request records nothing: that is not how its program ended
// on its own.
func TestKilledPaneRecordsNoExit(t *testing.T) {
	c := startServer(t)
	dir := t.TempDir()
	id, err := c.NewWindow(mux.NewWindowReq{Name: "killed", Argv: scriptArgv("sleep 30", "ping -n 30 127.0.0.1 >NUL"), ExitFile: journal.ExitPath(dir)})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.KillWindowOf(id); err != nil {
		t.Fatal(err)
	}
	if e, ok := journal.ReadExit(dir); ok {
		t.Fatalf("a killed pane recorded %+v", e)
	}
}

func envOf(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, kv := range strings.Split(strings.TrimRight(string(b), "\x00\n"), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

// A bare pane gets its base environment plus the request's, exactly: no TERM,
// no PAIRMUX_BUILTIN_PANE, nothing of the creator's own.
func TestBareEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /usr/bin/env -0")
	}
	c := startServer(t)
	out := filepath.Join(t.TempDir(), "env")
	base := []string{"PATH=/usr/bin:/bin", "ONLY=base", "TMUX=kept-as-given"}
	argv := []string{"/bin/sh", "-c", `/usr/bin/env -0 >"$OUT"`}
	_, err := c.NewWindow(mux.NewWindowReq{Name: "bare", Argv: argv, BaseEnv: base, Bare: true, Env: map[string]string{"OUT": out}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "env dump", func() bool { b, _ := os.ReadFile(out); return len(b) > 0 })
	got := envOf(t, out)
	delete(got, "PWD")   // set by sh itself
	delete(got, "SHLVL") // likewise
	delete(got, "_")
	want := map[string]string{"PATH": "/usr/bin:/bin", "ONLY": "base", "TMUX": "kept-as-given", "OUT": out}
	if len(got) != len(want) {
		keys := make([]string, 0, len(got))
		for k := range got {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		t.Fatalf("bare environment has %v, want exactly %v", keys, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// An empty bare environment must stay empty, never falling back to the
// server's environment.
func TestBareEmptyEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /usr/bin/env -0")
	}
	t.Setenv("PMX_SERVER_SECRET", "leaked-from-server")
	c := startServer(t)
	out := filepath.Join(t.TempDir(), "env")
	argv := []string{"/bin/sh", "-c", `/usr/bin/env -0 >'` + out + `'`}
	_, err := c.NewWindow(mux.NewWindowReq{Name: "bare-empty", Argv: argv, BaseEnv: []string{}, Bare: true})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "env dump", func() bool { _, err := os.Stat(out); return err == nil })
	// Wait briefly for the shell to finish writing before reading.
	time.Sleep(50 * time.Millisecond)
	got := envOf(t, out)
	if v, ok := got["PMX_SERVER_SECRET"]; ok {
		t.Fatalf("empty bare environment inherited server variable PMX_SERVER_SECRET=%q (env=%v)", v, got)
	}
}

func TestRequestEmptyEnvRoundTrip(t *testing.T) {
	var wire bytes.Buffer
	if err := writeMsg(&wire, request{Op: "new-window", Bare: true, Env: []string{}}); err != nil {
		t.Fatal(err)
	}
	var got request
	if err := readMsg(&wire, &got); err != nil {
		t.Fatal(err)
	}
	if got.Env == nil || len(got.Env) != 0 {
		t.Fatalf("round-tripped empty Env = %#v, want non-nil empty slice", got.Env)
	}
}

func TestPaneEnvBaseAndBare(t *testing.T) {
	t.Setenv("PMX_TEST_OWN", "own")
	env := paneEnv([]string{"A=1", "TMUX=x", BuiltinPaneEnv + "=y"}, map[string]string{"B": "2"}, false)
	joined := "\n" + strings.Join(env, "\n") + "\n"
	if strings.Contains(joined, "PMX_TEST_OWN") || strings.Contains(joined, "\nTMUX=") || strings.Contains(joined, BuiltinPaneEnv) {
		t.Fatalf("base replaced the caller's environment and drops what misdescribes the pane: %q", env)
	}
	if !strings.Contains(joined, "\nA=1\n") || !strings.Contains(joined, "\nB=2\n") {
		t.Fatalf("base and extra missing: %q", env)
	}
	if runtime.GOOS != "windows" && !strings.Contains(joined, "\nTERM=xterm-256color\n") {
		t.Fatalf("TERM not set: %q", env)
	}
	bare := paneEnv([]string{"A=1", "TMUX=x"}, map[string]string{"B": "2"}, true)
	if strings.Join(bare, "\n") != "A=1\nTMUX=x\nB=2" {
		t.Fatalf("bare env = %q, want base and extra exactly", bare)
	}
	if got := paneEnv([]string{}, nil, true); len(got) != 0 {
		t.Fatalf("an empty bare environment = %q", got)
	}
	if got := paneEnv(nil, nil, true); !strings.Contains("\n"+strings.Join(got, "\n")+"\n", "\nPMX_TEST_OWN=own\n") {
		t.Fatalf("nil base must be the caller's environment: %q", got)
	}
}

// Windows' hidden per-drive variables ("=C:=C:\\x") reach the pane intact
// and distinct: each is its own name, not one empty name.
func TestPaneEnvKeepsDriveVariables(t *testing.T) {
	base := []string{`=C:=C:\Users\x`, "A=1", `=D:=D:\`}
	for _, bare := range []bool{false, true} {
		env := paneEnv(base, map[string]string{"B": "2"}, bare)
		joined := "\n" + strings.Join(env, "\n") + "\n"
		for _, want := range []string{`=C:=C:\Users\x`, `=D:=D:\`, "A=1", "B=2"} {
			if !strings.Contains(joined, "\n"+want+"\n") {
				t.Errorf("bare=%v: %q missing from %q", bare, want, env)
			}
		}
	}
}

// slowExitRecords holds every pane's exit handling for d once its program has
// ended, for the rest of the test: the window, before the exit record is
// written, that a loaded machine opens by chance.
func slowExitRecords(t *testing.T, d time.Duration) {
	t.Helper()
	exitRecordDelay = func() { time.Sleep(d) }
	t.Cleanup(func() { exitRecordDelay = nil })
}

// However late the record is written, no reply describes a pane whose
// program ended on its own as gone (or dead) before its exit record exists:
// not the list, and not a request addressed to the pane.
func TestExitRecordPrecedesRemoval(t *testing.T) {
	cases := []struct {
		name string
		argv []string
	}{
		{"exits after a moment", scriptArgv("sleep 0.2; exit 4", "ping -n 2 127.0.0.1 >NUL & exit 4")},
		{"exits at once", scriptArgv("exit 4", "exit 4")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			slowExitRecords(t, 400*time.Millisecond)
			c := startServer(t)
			dir := t.TempDir()
			id, err := c.NewWindow(mux.NewWindowReq{Name: "slow", Argv: tc.argv, ExitFile: journal.ExitPath(dir)})
			if err != nil {
				t.Fatal(err)
			}
			// Named as pairmux names its panes, which is what ListManaged
			// lists. A program that ends at once may already be past naming.
			_ = c.SetPaneOption(id, core.PaneOptName, "slow")
			waitFor(t, "the pane to leave the list", func() bool {
				p, listed := listedPane(t, c, id)
				_, screenErr := c.PaneScreen(id)
				if listed && !p.Dead && screenErr == nil {
					return false
				}
				if _, recorded := journal.ReadExit(dir); !recorded {
					t.Fatalf("listed=%v dead=%v screen error=%v, with no exit record", listed, p.Dead, screenErr)
				}
				return !listed
			})
			if e, _ := journal.ReadExit(dir); e.Code == nil || *e.Code != 4 {
				t.Fatalf("exit record = %+v, want code 4", e)
			}
		})
	}
}

// A server told to exit while the end of a program that ended on its own is
// still being recorded neither hangs nor exits before the record is written:
// being shut down is not why that program ended.
func TestShutdownKeepsAPendingExitRecord(t *testing.T) {
	slowExitRecords(t, 400*time.Millisecond)
	t.Setenv("PAIRMUX_TMPDIR", shortRoot(t))
	socket := fmt.Sprintf("t%d-%d", os.Getpid(), atomic.AddInt32(&testSeq, 1))
	served := make(chan error, 1)
	go func() { served <- Serve(socket) }()
	c := New(socket)
	waitFor(t, "the server", c.HasSession)
	dir := t.TempDir()
	if _, err := c.NewWindow(mux.NewWindowReq{Name: "late", Argv: scriptArgv("exit 5", "exit 5"), ExitFile: journal.ExitPath(dir)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond) // the program has ended; its record is pending
	if err := c.KillServer(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * killWait):
		t.Fatal("the server did not exit")
	}
	if e, ok := journal.ReadExit(dir); !ok || e.Code == nil || *e.Code != 5 {
		t.Fatalf("exit record after the server exited = %+v (%v), want code 5", e, ok)
	}
}
