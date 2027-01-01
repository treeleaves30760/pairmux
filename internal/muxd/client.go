package muxd

import (
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/flock"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/rundir"
	"github.com/treeleaves30760/pairmux/internal/version"
)

// ErrNoServer reports that no built-in server is running for the endpoint.
// Its text contains "no server running", which is the phrase the registry
// already treats as "zero terminals" for tmux.
var ErrNoServer = errors.New("no server running")

// startWait bounds how long EnsureSession waits for a freshly spawned server
// to accept connections — including, when the previous server is still
// draining its terminals, for that one to hand the endpoint over.
const startWait = 20 * time.Second

// callTimeout bounds one request. Every operation is local and quick; kill
// waits for a terminal's output to drain, which is bounded by killWait.
const callTimeout = 30 * time.Second

// Client talks to the built-in server for one endpoint. It implements
// mux.Mux, so the CLI drives it exactly like the tmux client.
type Client struct {
	Socket string
}

var _ mux.Mux = (*Client)(nil)

// New returns a Client for socket; "" selects core.DefaultSocket.
func New(socket string) *Client {
	if socket == "" {
		socket = core.DefaultSocket
	}
	return &Client{Socket: socket}
}

// Backend reports mux.BackendBuiltin.
func (c *Client) Backend() string { return mux.BackendBuiltin }

// SocketName is the endpoint name.
func (c *Client) SocketName() string { return c.Socket }

// AtomicJournal is true: the server opens the journal before it starts the
// program, so no output can escape it and no start gate is needed.
func (c *Client) AtomicJournal() bool { return true }

// Running reports whether a server is accepting connections for socket.
func Running(socket string) bool {
	if !mux.ValidSocketName(socket) {
		return false
	}
	_, err := New(socket).call(request{Op: "ping"})
	return err == nil
}

func (c *Client) dial() (net.Conn, error) {
	if !mux.ValidSocketName(c.Socket) {
		return nil, fmt.Errorf("built-in multiplexer: invalid socket name %q", c.Socket)
	}
	// Never talk to a socket in a directory another user could have prepared:
	// the server receives this command's environment and every keystroke.
	if _, err := rundir.Verify(); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("built-in multiplexer: %w (%v)", ErrNoServer, err)
		}
		return nil, fmt.Errorf("built-in multiplexer: refusing an unsafe runtime directory: %w", err)
	}
	path, err := rundir.SocketPath(c.Socket)
	if err != nil {
		return nil, err
	}
	conn, err := dialEndpoint(path)
	if err != nil {
		if isAbsent(path, err) {
			return nil, fmt.Errorf("built-in multiplexer: %w on %s", ErrNoServer, path)
		}
		return nil, fmt.Errorf("built-in multiplexer: error connecting to %s: %w", path, err)
	}
	return conn, nil
}

// busyWait bounds how long a connection refused by a live server is retried.
// A Unix socket listener whose accept backlog is full refuses new connections
// (ECONNREFUSED on macOS, whose backlog is 128 by default; EAGAIN on Linux),
// which must not be taken for the absence of a server: that would report all
// its terminals dead. The accept loop drains the backlog quickly, so this is
// only a guard against a server that has fallen behind under load.
const busyWait = 2 * time.Second

// dialEndpoint connects to the server's socket at path. A connection that is
// refused while the endpoint's lock is held, so a server is alive, is retried
// for up to busyWait. Without the lock a refusal is final at once: the socket
// file was left by a server that died (a server releases its lock only by
// exiting, and removes its socket first).
func dialEndpoint(path string) (net.Conn, error) {
	deadline := time.Now().Add(busyWait)
	for {
		conn, err := net.DialTimeout("unix", path, 5*time.Second)
		if err == nil || !refused(err) || !time.Now().Before(deadline) || !endpointLocked(path) {
			return conn, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// refused reports a connection refused for want of an accept slot, or by
// nobody listening on a socket file that is still there.
func refused(err error) bool {
	var errno syscall.Errno
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EAGAIN) ||
		(errors.As(err, &errno) && errno == wsaECONNREFUSED)
}

// endpointLocked reports whether the endpoint lock beside socket path is held,
// which a server does for as long as it runs (see Serve). It probes with a
// shared lock it releases at once; a server starting meanwhile retries its
// own (acquireEndpointLock). A lock file that does not exist is not held.
func endpointLocked(path string) bool {
	f, err := os.Open(strings.TrimSuffix(path, ".sock") + ".lock")
	if err != nil {
		return false
	}
	defer f.Close()
	if err := flock.TryLock(f, false); err != nil {
		return errors.Is(err, flock.ErrWouldBlock)
	}
	_ = flock.Unlock(f)
	return false
}

// isAbsent separates "nobody is listening" (no socket file, or a stale one)
// from failures that need the user's attention, such as permissions. The
// socket file's absence is checked directly because Windows reports dialing a
// missing AF_UNIX path as WSAENETDOWN ("a socket operation encountered a dead
// network"), not as a missing file.
func isAbsent(path string, err error) bool {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	if _, serr := os.Lstat(path); errors.Is(serr, os.ErrNotExist) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) && (errno == wsaECONNREFUSED || errno == wsaENETDOWN) {
		return true // a stale socket file left by a server that died (Windows)
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no such file") ||
		strings.Contains(s, "connection refused") ||
		strings.Contains(s, "actively refused") ||
		strings.Contains(s, "cannot find the file")
}

// Winsock error numbers, spelled out so this file builds on every platform.
const (
	wsaENETDOWN     = syscall.Errno(10050)
	wsaECONNREFUSED = syscall.Errno(10061)
)

func (c *Client) call(req request) (*response, error) {
	conn, err := c.dial()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(callTimeout))
	req.Proto = protoVersion
	if err := writeMsg(conn, req); err != nil {
		return nil, fmt.Errorf("built-in multiplexer: send %s: %w", req.Op, err)
	}
	var resp response
	if err := readMsg(conn, &resp); err != nil {
		return nil, fmt.Errorf("built-in multiplexer: %s: no reply: %w", req.Op, err)
	}
	if !resp.OK && resp.Error == errShuttingDown {
		return nil, fmt.Errorf("built-in multiplexer: %w (%s)", ErrNoServer, resp.Error)
	}
	if !resp.OK {
		msg := resp.Error
		if resp.Proto != protoVersion {
			msg += fmt.Sprintf(" (server protocol %d, client %d: a server from another pairmux version is running; `pairmux kill --all` and retry once its terminals are no longer needed)", resp.Proto, protoVersion)
		}
		return nil, fmt.Errorf("built-in multiplexer: %s: %s", req.Op, msg)
	}
	return &resp, nil
}

// Version reports the running server's pairmux version, or this binary's when
// no server is running.
func (c *Client) Version() (string, error) {
	if resp, err := c.call(request{Op: "ping"}); err == nil {
		return resp.Version, nil
	}
	return version.Version, nil
}

// ServerPID returns the running server's process id.
func (c *Client) ServerPID() (int, error) {
	resp, err := c.call(request{Op: "ping"})
	if err != nil {
		return 0, err
	}
	return resp.Pid, nil
}

// ServerEnv asks the server; one from an older pairmux does not know the question.
func (c *Client) ServerEnv(name string) string {
	resp, err := c.call(request{Op: opServerEnv, Name: name})
	if err != nil {
		return ""
	}
	return resp.Text
}

// EnsureSession starts the endpoint's server unless one is already running.
//
// Starting is serialized among clients by the start lock (startlock.go): only
// the holder spawns, after a ping under the lock still finds no server, and it
// keeps the lock until its server answers. If that server has not answered
// by startWait it is killed, so it cannot appear later.
func (c *Client) EnsureSession() error {
	if _, err := c.call(request{Op: "ping"}); err == nil {
		return nil
	} else if !errors.Is(err, ErrNoServer) {
		return err
	}
	release := lockStart(c.Socket, true)
	defer release()
	if _, err := c.call(request{Op: "ping"}); err == nil {
		return nil // another client started it while this one waited
	} else if !errors.Is(err, ErrNoServer) {
		return err
	}
	sp, err := spawnServer(c.Socket)
	if err != nil {
		return fmt.Errorf("built-in multiplexer: start server: %w", err)
	}
	deadline := time.Now().Add(startWait)
	for {
		_, err := c.call(request{Op: "ping"})
		if err == nil {
			sp.release()
			return nil
		}
		if !time.Now().Before(deadline) {
			sp.abandon()
			hint := ""
			if base, berr := rundir.FileBase(c.Socket); berr == nil {
				if d, derr := rundir.Dir(); derr == nil {
					hint = fmt.Sprintf("; see %s", d+string(os.PathSeparator)+base+".log")
				}
			}
			return fmt.Errorf("built-in multiplexer: server did not start: %w%s", err, hint)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// paneEnv is the environment a new terminal starts with: base — this
// command's own environment when nil (so a terminal sees the PATH, virtualenv
// and credentials helpers of the agent that created it, not those of whichever
// command first started the server) — minus variables that would misdescribe
// where it runs, plus the request's. bare keeps base exactly as it is and
// adds only extra: no TERM, nothing dropped.
func paneEnv(base []string, extra map[string]string, bare bool) []string {
	if base == nil {
		base = os.Environ()
	}
	drop := map[string]bool{"TMUX": true, "TMUX_PANE": true, BuiltinPaneEnv: true}
	merged := map[string]string{}
	var order []string
	add := func(k, v string) {
		key := k
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(k)
		}
		if _, seen := merged[key]; !seen {
			order = append(order, key)
		}
		merged[key] = k + "=" + v
	}
	for _, kv := range base {
		k, v, ok := core.CutEnv(kv) // "=C:=C:\..." is a name, not an empty one
		if !ok || (!bare && drop[k]) {
			continue
		}
		add(k, v)
	}
	if runtime.GOOS != "windows" && !bare {
		// The screen emulator speaks xterm; programs should not assume the
		// capabilities of whatever terminal the creating command ran in.
		add("TERM", "xterm-256color")
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		add(k, extra[k])
	}
	env := make([]string, 0, len(order))
	for _, k := range order {
		env = append(env, merged[k])
	}
	return env
}

// NewWindow starts a terminal and returns its pane id.
func (c *Client) NewWindow(r mux.NewWindowReq) (string, error) {
	argv := r.Argv
	if len(argv) == 0 {
		argv = []string{defaultShell()}
	}
	req := request{Op: "new-window", Name: r.Name, Dir: r.Dir, Env: paneEnv(r.BaseEnv, r.Env, r.Bare), Argv: argv,
		Journal: r.Journal, Cols: r.Cols, Rows: r.Rows, Bare: r.Bare, ExitFile: r.ExitFile}
	if r.HoldOutput {
		// Its own operation, so a server from an older pairmux refuses it
		// instead of starting a terminal whose output it reads at once.
		req.Op = opNewWindowHeld
	}
	resp, err := c.call(req)
	if errors.Is(err, ErrNoServer) {
		if err := c.EnsureSession(); err != nil {
			return "", err
		}
		resp, err = c.call(req)
	}
	if err != nil {
		if r.HoldOutput && strings.Contains(err.Error(), errUnknownOp) {
			return "", fmt.Errorf("built-in multiplexer: the running server is from an older pairmux: %w", mux.ErrHoldOutputUnsupported)
		}
		return "", err
	}
	return resp.Pane, nil
}

func defaultShell() string {
	if runtime.GOOS == "windows" {
		if c := os.Getenv("COMSPEC"); c != "" {
			return c
		}
		return "cmd.exe"
	}
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return "/bin/sh"
}

// PipePaneAppend starts appending the pane's output to file, unless it is
// already being journalled.
func (c *Client) PipePaneAppend(paneID, file string) error {
	_, err := c.call(request{Op: "pipe", Pane: paneID, Journal: file})
	return err
}

// SendLiteral types text verbatim.
func (c *Client) SendLiteral(paneID, text string) error {
	_, err := c.call(request{Op: "send-text", Pane: paneID, Text: text})
	return err
}

// SendKeys sends named keys (the tmux names pairmux's allowlist admits).
func (c *Client) SendKeys(paneID string, keys ...string) error {
	_, err := c.call(request{Op: "send-keys", Pane: paneID, Keys: keys})
	if err != nil && strings.Contains(err.Error(), errUnknownKey) {
		if sent, laterErr := c.sendLaterKeys(paneID, keys); sent {
			return laterErr
		}
	}
	return err
}

// sendLaterKeys sends keys to a server that refused them because it is older
// than one of their names, as it is until every terminal on its socket is
// closed. It typed none of them, so they are sent again: the newer ones as
// their bytes, the others by name, since what an arrow key sends depends on
// the program. It reports false when nothing could be sent this way.
func (c *Client) sendLaterKeys(paneID string, keys []string) (sent bool, err error) {
	var named []string
	flush := func() error {
		if len(named) == 0 {
			return nil
		}
		_, err := c.call(request{Op: "send-keys", Pane: paneID, Keys: named})
		if err == nil {
			sent, named = true, nil
		}
		return err
	}
	for _, key := range keys {
		b, later := laterKeys[key]
		if !later {
			named = append(named, key)
			continue
		}
		if err := flush(); err != nil {
			return sent, err
		}
		if err := c.SendBytes(paneID, []byte(b)); err != nil {
			return sent, err
		}
		sent = true
	}
	return true, flush()
}

// CapturePane returns the visible screen, plus historyLines of scrollback when
// positive, with tmux capture-pane -p's line semantics.
func (c *Client) CapturePane(paneID string, historyLines int) (string, error) {
	resp, err := c.call(request{Op: "capture", Pane: paneID, History: historyLines})
	if err != nil {
		return "", err
	}
	return resp.Text, nil
}

// SetPaneOption sets a pane option such as @pairmux_name.
func (c *Client) SetPaneOption(paneID, opt, val string) error {
	_, err := c.call(request{Op: "set-option", Pane: paneID, Opt: opt, Val: val})
	return err
}

// ListManaged lists panes carrying a non-empty @pairmux_name.
func (c *Client) ListManaged() ([]mux.PaneInfo, error) {
	resp, err := c.call(request{Op: "list"})
	if err != nil {
		return nil, err
	}
	var out []mux.PaneInfo
	for _, p := range resp.Panes {
		if p.Name != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// KillWindowOf kills the pane's program (and everything it started) and waits
// for its journal to be closed.
func (c *Client) KillWindowOf(paneID string) error {
	_, err := c.call(request{Op: "kill-window", Pane: paneID})
	return err
}

// SelectWindow checks that a window named name exists. A built-in attach
// targets a pane directly, so there is no focus to move.
func (c *Client) SelectWindow(name string) error {
	_, err := c.call(request{Op: "select-window", Name: name})
	return err
}

// HasSession reports whether the endpoint's server is running.
func (c *Client) HasSession() bool {
	_, err := c.call(request{Op: "ping"})
	return err == nil
}

// KillServer stops the endpoint's server and every terminal on it, and
// returns once the server is gone: its process has exited and its socket,
// lock and log files are removed (waitGone, bounded by goneWait). It takes
// the start lock first, so a start in progress finishes and its server is the
// one stopped: once KillServer returns, no server answers on the endpoint
// until someone starts one again.
//
// With no server running it fails with ErrNoServer, as before, after waiting
// for a server that is still shutting down (one that answers "shutting down")
// and removing the files a server that died left behind.
//
// A file that could not be deleted by the deadline (Windows: another process
// kept it open) makes the result an error wrapping ErrEndpointFilesLeft, and
// also ErrNoServer when there was no server to stop. The server is gone even
// then; see waitGone.
func (c *Client) KillServer() error {
	release := lockStart(c.Socket, false)
	defer release()
	pong, err := c.call(request{Op: "ping"})
	if err != nil {
		if errors.Is(err, ErrNoServer) {
			if werr := waitGone(c.Socket, 0, goneWait, gonePoll); errors.Is(werr, ErrEndpointFilesLeft) {
				return fmt.Errorf("%w; %w", err, werr)
			} else if werr != nil {
				return werr
			}
		}
		return err
	}
	if _, err := c.call(request{Op: "kill-server"}); err != nil && !errors.Is(err, ErrNoServer) {
		return err // ErrNoServer here: another kill got there first; wait for it all the same
	}
	return waitGone(c.Socket, pong.Pid, goneWait, gonePoll)
}

// PaneTTY returns the pane's terminal device, or on Windows, which has none, a
// console identifier (pty.FormatConsoleID) that prompt detection resolves.
func (c *Client) PaneTTY(paneID string) (string, error) {
	resp, err := c.call(request{Op: "pane-tty", Pane: paneID})
	if err != nil {
		return "", err
	}
	return resp.Text, nil
}

// PaneAudience reports how many clients are attached to the pane: humans,
// ignore-size viewers and stream clients alike.
func (c *Client) PaneAudience(paneID string) (int, bool, error) {
	resp, err := c.call(request{Op: "audience", Pane: paneID})
	if err != nil {
		return 0, false, err
	}
	return resp.Attached, resp.Active, nil
}

// PaneScreen reports the pane's size and screen modes. A server from an older
// pairmux does not know the request: ErrFitUnsupported.
func (c *Client) PaneScreen(paneID string) (mux.ScreenInfo, error) {
	resp, err := c.call(request{Op: "screen", Pane: paneID})
	if err != nil {
		return mux.ScreenInfo{}, fitErr(err)
	}
	if resp.Screen == nil {
		return mux.ScreenInfo{}, mux.ErrFitUnsupported
	}
	return *resp.Screen, nil
}

// FitPane gives the pane a preview size for mux.FitLease; see mux.Mux.
func (c *Client) FitPane(paneID string, cols, rows int) error {
	_, err := c.call(request{Op: "fit", Pane: paneID, Cols: cols, Rows: rows, LeaseMS: int(mux.FitLease / time.Millisecond)})
	return fitErr(err)
}

// UnfitPane ends a fit, restoring the pane's size from before it.
func (c *Client) UnfitPane(paneID string) error {
	_, err := c.call(request{Op: "unfit", Pane: paneID})
	return fitErr(err)
}

// fitErr maps the server's refusals onto the mux sentinels. Errors arrive as
// text, so they are matched as text; errUnknownOp is what every older server
// answers a request it does not know.
func fitErr(err error) error {
	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), errUnknownOp):
		return mux.ErrFitUnsupported
	case strings.Contains(err.Error(), errWatched):
		return mux.ErrPaneWatched
	}
	return err
}
