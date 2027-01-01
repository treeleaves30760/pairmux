// Package tmux is a thin exec wrapper around the tmux binary. Each method maps
// to one tmux subcommand on a dedicated socket; the package holds no business
// logic. All invocations use an argv array — never sh -c with interpolated
// strings. tmux itself runs the pipe-pane and note popup commands through a
// shell (see PipePaneAppend and attachMenu).
package tmux

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/paneexec"
)

// runner executes a fully-formed tmux argv (argv[0] == "tmux") and returns
// stdout. On failure the returned error includes stderr text. It is a field on
// Client so unit tests can assert on constructed argv without a real tmux.
type runner func(argv []string) (string, error)

// inputRunner is runner with data for tmux's standard input.
type inputRunner func(argv []string, stdin []byte) (string, error)

// Client targets one tmux server socket.
type Client struct {
	Socket string
	runner runner
	// input runs commands that read standard input (load-buffer -).
	input inputRunner
	// procs signals the process groups of killed panes (see procs.go); nil
	// signals nothing.
	procs paneProcs
	// noPasteS records a tmux too old for paste-buffer -S (see SendLiteral).
	noPasteS atomic.Bool
	// paneExec overrides paneexec.Executable, for tests.
	paneExec func() (string, bool)
}

// ErrInvalidSocket is returned before exec when a -L socket name could escape
// tmux's per-user socket directory or otherwise falls outside pairmux's
// conservative portable grammar.
var ErrInvalidSocket = errors.New("tmux: invalid socket name")

// ValidSocketName reports whether socket is safe to pass to tmux -L. tmux
// accepts path separators (including ../), so argv separation alone does not
// prevent socket-directory traversal.
func ValidSocketName(socket string) bool { return mux.ValidSocketName(socket) }

// New returns a Client for the given socket; "" selects core.DefaultSocket.
func New(socket string) *Client {
	if socket == "" {
		socket = core.DefaultSocket
	}
	return &Client{Socket: socket, runner: execRunner, input: execInputRunner, procs: osProcs{}}
}

var _ mux.Mux = (*Client)(nil)

// Backend reports mux.BackendTmux.
func (c *Client) Backend() string { return mux.BackendTmux }

// SocketName is the -L socket name.
func (c *Client) SocketName() string { return c.Socket }

// AtomicJournal is false: tmux starts a pane's command before pipe-pane can be
// attached, which is why NewWindowReq.Gate exists.
func (c *Client) AtomicJournal() bool { return false }

// run prepends the "tmux -L <socket>" prefix and dispatches to the runner.
func (c *Client) run(args ...string) (string, error) {
	argv, err := c.argv(args)
	if err != nil {
		return "", err
	}
	return c.runner(argv)
}

// runInput is run with stdin fed to tmux's standard input.
func (c *Client) runInput(stdin []byte, args ...string) (string, error) {
	argv, err := c.argv(args)
	if err != nil {
		return "", err
	}
	if c.input == nil {
		return execInputRunner(argv, stdin)
	}
	return c.input(argv, stdin)
}

func (c *Client) argv(args []string) ([]string, error) {
	if !ValidSocketName(c.Socket) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidSocket, c.Socket)
	}
	argv := make([]string, 0, len(args)+3)
	argv = append(argv, "tmux", "-L", c.Socket)
	return append(argv, args...), nil
}

func execRunner(argv []string) (string, error) { return execInputRunner(argv, nil) }

func execInputRunner(argv []string, stdin []byte) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(argv[0], argv[1:]...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if se := strings.TrimSpace(stderr.String()); se != "" {
			return stdout.String(), fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, se)
		}
		return stdout.String(), fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return stdout.String(), nil
}

// Version returns the tmux version token, e.g. "tmux 3.7b" -> "3.7b".
func (c *Client) Version() (string, error) {
	out, err := c.run("-V")
	if err != nil {
		return "", err
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) < 2 {
		return "", fmt.Errorf("tmux: unexpected version output %q", out)
	}
	return fields[1], nil
}

// EnsureSession creates the pairmux session if it does not already exist.
func (c *Client) EnsureSession() error {
	if _, err := c.run("has-session", "-t", core.SessionName); err == nil {
		return nil
	}
	_, createErr := c.run("new-session", "-d", "-s", core.SessionName, "-x", "220", "-y", "50")
	if createErr == nil {
		return nil
	}
	// Check-then-create races with concurrent callers: the loser's new-session
	// fails ("duplicate session") even though the session now exists. Re-check
	// before failing; propagate the create error only if the session is truly
	// absent.
	if _, err := c.run("has-session", "-t", core.SessionName); err == nil {
		return nil
	}
	return createErr
}

// ServerEnv reads the global environment, which is the one the server started with.
func (c *Client) ServerEnv(name string) string {
	out, err := c.run("show-environment", "-g", name)
	if err != nil {
		return ""
	}
	value, _ := strings.CutPrefix(strings.TrimRight(out, "\r\n"), name+"=")
	return value
}

// NewWindowReq describes a window (one terminal) to create; see mux.NewWindowReq.
// Journal is ignored here (AtomicJournal is false).
type NewWindowReq = mux.NewWindowReq

// NewWindow creates a detached window in the pairmux session and returns its
// pane id (e.g. "%3").
//
// The pane's environment is the calling process's own overlaid with r.Env —
// not the tmux server's global environment, which is whatever the process
// that first started the server happened to carry. It travels through a 0600
// file (r.EnvFile, or a temp file) read by this executable's paneexec helper,
// never on tmux's argv; see package paneexec. A process that cannot serve as
// the helper (a library user or a test binary) falls back to passing r.Env
// with -e over the server's environment.
//
// A size of the pane's own (r.Cols/Rows) is pinned on its window before this
// returns, so a gated program's first look already sees it (see size.go).
// r.ExitFile is ignored: tmux removes a pane whose program exits, and with it
// how the program ended. r.HoldOutput is refused with
// ErrHoldOutputUnsupported: tmux reads a pane's output from its start.
func (c *Client) NewWindow(r NewWindowReq) (string, error) {
	if r.HoldOutput {
		return "", fmt.Errorf("tmux: new-window: %w", mux.ErrHoldOutputUnsupported)
	}
	sized := r.Cols > 0 || r.Rows > 0
	if sized && (r.Cols <= 0 || r.Rows <= 0) {
		return "", fmt.Errorf("tmux: new-window: bad size %dx%d", r.Cols, r.Rows)
	}
	format := "#{pane_id}"
	if sized {
		format = "#{pane_id} #{window_id}"
	}
	out, err := c.newWindow(r, format)
	if err != nil || !sized {
		return out, err
	}
	paneID, windowID, _ := strings.Cut(out, " ")
	if err := c.pinSize(paneID, windowID, r.Cols, r.Rows); err != nil {
		_ = c.KillWindowOf(paneID)
		return "", err
	}
	return paneID, nil
}

// newWindow runs new-window, printing format (trimmed) for the new pane.
func (c *Client) newWindow(r NewWindowReq, format string) (string, error) {
	args := []string{"new-window", "-d", "-P", "-F", format, "-t", core.SessionName + ":", "-n", r.Name}
	if r.Dir != "" {
		args = append(args, "-c", r.Dir)
	}
	exe, ok := c.helper()
	if !ok {
		if r.Bare || r.BaseEnv != nil {
			return "", errors.New("tmux: new-window: a bare or replaced environment needs the pane helper (the pairmux executable)")
		}
		return c.newWindowLegacy(args, r)
	}
	argv, login := r.Argv, false
	if len(argv) == 0 {
		// tmux would start its default shell as a login shell; do the same.
		argv, login = []string{c.defaultShell()}, true
	}
	base := r.BaseEnv
	if base == nil {
		base = os.Environ()
	}
	env := paneexec.Env(base, r.Env)
	if r.Bare {
		env = paneexec.EnvBare(base, r.Env)
	}
	envFile := r.EnvFile
	if envFile == "" {
		// The caller owns the hand-off's location so it can remove it on every
		// abandon path; a temp file it never learns of could outlive a failure.
		return "", errors.New("tmux: new-window: no environment file path (NewWindowReq.EnvFile)")
	}
	if err := paneexec.WriteEnvFile(envFile, env); err != nil {
		return "", fmt.Errorf("tmux: write pane environment: %w", err)
	}
	args = append(args, "--")
	args = append(args, paneexec.Argv(exe, paneexec.Options{EnvFile: envFile, Gate: r.Gate, Login: login, Bare: r.Bare, Argv: argv})...)
	out, err := c.run(args...)
	if err != nil {
		_ = os.Remove(envFile)
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// helper returns the executable panes are started through, if any.
func (c *Client) helper() (string, bool) {
	if c.paneExec != nil {
		return c.paneExec()
	}
	return paneexec.Executable()
}

// defaultShell resolves the shell tmux would run for a window with no command:
// its default-shell option, else the caller's SHELL, else /bin/sh.
func (c *Client) defaultShell() string {
	if out, err := c.run("show-options", "-gv", "default-shell"); err == nil {
		if sh := strings.TrimSpace(out); sh != "" {
			return sh
		}
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/sh"
}

// newWindowLegacy starts the pane without the helper: r.Env is passed with -e
// on top of the server's global environment, and a gate is held by sh.
func (c *Client) newWindowLegacy(args []string, r NewWindowReq) (string, error) {
	for _, k := range sortedKeys(r.Env) {
		args = append(args, "-e", k+"="+r.Env[k])
	}
	if len(r.Argv) > 0 {
		args = append(args, "--")
		if r.Gate != "" {
			// exec so the pane's process really is the command: the holding shell
			// must not survive to change what pane_current_command reports or to
			// sit between the program and its exit status.
			args = append(args, "sh", "-c",
				`read -r _ <"$1" || :; shift; exec "$@"`, "sh", r.Gate)
		}
		args = append(args, r.Argv...)
	}
	out, err := c.run(args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// PipePaneAppend streams pane output, appending to file. tmux runs the command
// argument via sh, so the path is single-quoted with embedded quotes escaped.
//
// A pane that already has a pipe is left as it is, as the built-in backend
// does: pipe-pane -o on such a pane would toggle the pipe off, and
// journalling would silently stop. The check and the pipe-pane are two tmux
// calls, so two concurrent calls for one pane could still toggle; pairmux
// pipes a pane once, when it creates it.
func (c *Client) PipePaneAppend(paneID, file string) error {
	piped, err := c.displayPane(paneID, "#{pane_pipe}")
	if err != nil {
		return err
	}
	if strings.TrimSpace(piped) == "1" {
		return nil
	}
	_, err = c.run("pipe-pane", "-t", paneID, "-o", "cat >> "+shSingleQuote(file))
	return err
}

// SendKeys sends already-valid tmux key names (e.g. "Enter", "C-c").
func (c *Client) SendKeys(paneID string, keys ...string) error {
	args := append([]string{"send-keys", "-t", paneID}, keys...)
	_, err := c.run(args...)
	return err
}

// CapturePane returns pane contents. historyLines <= 0 captures the visible
// screen only; a positive value also captures that many scrollback lines.
func (c *Client) CapturePane(paneID string, historyLines int) (string, error) {
	args := []string{"capture-pane", "-p", "-t", paneID}
	if historyLines > 0 {
		args = append(args, "-S", "-"+strconv.Itoa(historyLines))
	}
	return c.run(args...)
}

// SetPaneOption sets a pane-scoped option (e.g. @pairmux_name).
func (c *Client) SetPaneOption(paneID, opt, val string) error {
	_, err := c.run("set-option", "-p", "-t", paneID, opt, val)
	return err
}

// PaneInfo describes one managed pane; see mux.PaneInfo.
type PaneInfo = mux.PaneInfo

// tmux may sanitize control characters in format output under a non-UTF-8
// locale (notably Alpine's default C locale), turning tabs into underscores.
// A printable separator is stable across those environments. The surrounding
// fields are either tmux identifiers or pairmux-controlled names; if the
// current command itself contains a separator, ListManaged joins it back.
//
// pane_pid, pane_width and pane_height follow pane_dead. pane_pid is the
// pane's program itself: the pane helper replaces itself with it (paneexec).
const listFormat = "#{pane_id}|#{window_name}|#{@pairmux_name}|#{pane_current_command}|#{pane_dead}|#{pane_pid}|#{pane_width}|#{pane_height}"

// ListManaged lists panes across all sessions on the socket, keeping only those
// tagged with a non-empty @pairmux_name.
func (c *Client) ListManaged() ([]PaneInfo, error) {
	out, err := c.run("list-panes", "-a", "-F", listFormat)
	if err != nil {
		return nil, err
	}
	var infos []PaneInfo
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 8 {
			continue
		}
		name := parts[2]
		if name == "" {
			continue // unmanaged pane
		}
		// pane_dead and the three numbers after it are the final fields;
		// anything between current_command and them is treated as command text
		// (defensive against tabs in the command).
		last := len(parts) - 4
		pid, _ := strconv.Atoi(parts[last+1])
		cols, _ := strconv.Atoi(parts[last+2])
		rows, _ := strconv.Atoi(parts[last+3])
		infos = append(infos, PaneInfo{
			PaneID:     parts[0],
			Window:     parts[1],
			Name:       name,
			CurrentCmd: strings.Join(parts[3:last], "|"),
			Dead:       parts[last] == "1",
			Pid:        pid,
			Cols:       cols,
			Rows:       rows,
		})
	}
	return infos, nil
}

// killFormat lists a window's panes before KillWindowOf kills it: each
// pane's program (for the hang-up, see procs.go), and the window's id and
// pinned size (for its detach hook, see size.go).
const killFormat = "#{pane_pid} #{window_id} #{" + optSize + "}"

// KillWindowOf kills the window containing the given pane, and then the
// process group of each of its panes' programs (see procs.go). A window
// with a size of its own loses its detach hook first.
func (c *Client) KillWindowOf(paneID string) error {
	var groups []int
	args := []string{"kill-window", "-t", paneID}
	if out, err := c.run("list-panes", "-t", paneID, "-F", killFormat); err == nil {
		pids, windowID, pinned := parseKillPanes(out)
		if c.procs != nil {
			groups = c.procs.groups(pids)
		}
		if pinned {
			if hook, ok := sizeHook(windowID); ok {
				args = append([]string{"set-hook", "-u", "-t", core.SessionName, hook, ";"}, args...)
			}
		}
	}
	if _, err := c.run(args...); err != nil {
		return err
	}
	c.hangUp(groups)
	return nil
}

// parseKillPanes reads killFormat lines: every pane's pid, the window's id,
// and whether the window has a size of its own.
func parseKillPanes(out string) (pids []int, windowID string, pinned bool) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if pid, err := strconv.Atoi(f[0]); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
		windowID = f[1]
		pinned = pinned || len(f) > 2
	}
	return pids, windowID, pinned
}

// AttachArgv returns the argv a caller would exec to attach interactively.
func (c *Client) AttachArgv() []string {
	return []string{"tmux", "-L", c.Socket, "attach", "-t", core.SessionName}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// shSingleQuote returns s as a single-quoted sh word: each embedded single
// quote is replaced by the close-quote/escaped-quote/reopen-quote idiom so the
// result is safe as a pipe-pane command argument.
func shSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
