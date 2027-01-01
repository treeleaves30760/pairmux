// Package mux is the seam between pairmux and the terminal multiplexer that
// owns its panes. pairmux needs very little from a multiplexer — create a pane,
// stream its output into a file, type into it, read its screen, list and kill
// panes — and that surface is declared here once so the CLI and the registry
// do not care which implementation answers.
//
// Two implementations exist: package tmux drives an external tmux server, and
// package muxd is pairmux's own built-in server (a PTY on Unix, a ConPTY on
// Windows), which is what lets pairmux run with no tmux installed and on
// native Windows. Package backend chooses between them.
package mux

import (
	"errors"
	"regexp"
	"time"
)

// Backend names, as reported by Mux.Backend and accepted by PAIRMUX_BACKEND.
const (
	BackendTmux    = "tmux"
	BackendBuiltin = "builtin"
)

// PaneInfo describes one managed pane.
type PaneInfo struct {
	PaneID     string
	Window     string
	Name       string
	CurrentCmd string
	Dead       bool
	// Pid is the process id of the pane's program (the process started from
	// its argv), and Cols x Rows its current size; 0 when the multiplexer
	// does not say (a built-in server started by an older pairmux).
	Pid        int `json:",omitempty"`
	Cols, Rows int `json:",omitempty"`
	// Held: the pane was created with NewWindowReq.HoldOutput and its output
	// is still held. It turns false, for good, once the hold is released —
	// by the first sizing attach, which is registered before that, so it
	// receives the program's output from the first byte; by the program's
	// exit; or by a kill or the server's shutdown. Never set by tmux, or by
	// a built-in server from an older pairmux (which refuses HoldOutput).
	Held bool `json:",omitempty"`
}

// NewWindowReq describes a window (one terminal) to create.
type NewWindowReq struct {
	Name string            // window name
	Dir  string            // cwd; "" inherits
	Env  map[string]string // added to (and overriding) the calling process's environment
	Argv []string          // command; empty runs the default shell
	// Gate is a FIFO the pane blocks on before the command starts. tmux runs a
	// pane's command the moment the window exists, which is before pipe-pane can
	// be attached to it — anything printed in that window is never journalled,
	// and a program whose first act is to prompt can therefore be invisible to
	// pairmux entirely. Holding the pane on a read the caller releases after
	// wiring the journal removes the race rather than narrowing it. Ignored when
	// Argv is empty: a shell prints nothing until its rc files run, and hooks
	// mode already nudges a prompt cycle to cover the same gap.
	//
	// A backend that reports AtomicJournal does not need a gate and ignores it.
	Gate string
	// EnvFile is where a backend that cannot hand the pane its environment
	// directly (tmux, whose panes otherwise inherit the server's stale global
	// environment) writes it for the pane to pick up: a path in a directory
	// private to the user, normally the terminal's own. The pane consumes and
	// removes it; the caller removes it if creation is abandoned. Required
	// by such a backend (it refuses ""). Backends that set the environment directly
	// ignore it.
	EnvFile string
	// Journal, when set, is the file the pane's output is appended to from the
	// first byte. Only backends that report AtomicJournal honour it; others
	// need PipePaneAppend after the window exists.
	Journal string

	// Cols x Rows, when set, is the size the pane starts at — its program's
	// first look at its terminal sees it — and returns to whenever nobody
	// attached is sizing it. 0 picks the backend's default. A backend that
	// cannot do this returns ErrSizeUnsupported.
	Cols, Rows int
	// BaseEnv, when non-nil, replaces the calling process's environment as the
	// one Env is added to; an empty non-nil slice is an empty environment.
	BaseEnv []string
	// Bare adds nothing that describes the terminal to the environment and
	// removes nothing from it: no TERM, no TMUX/TMUX_PANE, no
	// PAIRMUX_BUILTIN_PANE. The program gets BaseEnv (or this process's
	// environment) plus Env, exactly.
	Bare bool
	// ExitFile, when set, is where a backend that watches its programs writes
	// how the pane's program ended (journal.WriteExit) the moment it does,
	// unless it ended because the pane was killed. tmux ignores it.
	ExitFile string
	// HoldOutput starts the program but processes none of its output until
	// the first client that sizes the pane attaches (a plain or stream
	// attach, not an ignore-size one), or the program exits: nothing reaches
	// the journal, the screen or a client until then, no terminal query is
	// answered, and once the backend's bounded buffer and the OS buffer are
	// full the program blocks on its writes. A stream client attaching to a
	// held pane receives the program's output from its first byte. A backend
	// that cannot do this returns ErrHoldOutputUnsupported (tmux).
	HoldOutput bool
}

// Mux is everything pairmux asks of a terminal multiplexer. Every method names
// its pane by the id NewWindow returned ("%N"); names are pairmux's own and
// live in the @pairmux_name pane option.
type Mux interface {
	// Backend reports which implementation this is (BackendTmux/BackendBuiltin).
	Backend() string
	// SocketName is the endpoint name (tmux -L, or the built-in server's
	// socket), which also keys pairmux's state namespace.
	SocketName() string
	// Version returns the multiplexer's version token.
	Version() (string, error)
	// AtomicJournal reports whether NewWindowReq.Journal is honoured, so the
	// caller can skip the start gate and the separate PipePaneAppend.
	AtomicJournal() bool

	EnsureSession() error
	// ServerEnv is the value of a variable in the environment the endpoint's
	// server was started with: "" when it has none, when no server runs, or when
	// it cannot tell (a built-in server started by an older pairmux).
	ServerEnv(name string) string
	NewWindow(r NewWindowReq) (string, error)
	PipePaneAppend(paneID, file string) error
	SendLiteral(paneID, text string) error
	SendKeys(paneID string, keys ...string) error
	CapturePane(paneID string, historyLines int) (string, error)
	SetPaneOption(paneID, opt, val string) error
	ListManaged() ([]PaneInfo, error)
	KillWindowOf(paneID string) error
	SelectWindow(name string) error
	HasSession() bool
	// KillServer stops the endpoint's server, and every pane on it, and
	// returns once the server has exited (bounded: built-in after its panes
	// drain, at most a few seconds; tmux after up to 2s). With no server
	// running it fails with an error internal/state.IsNoServer recognises.
	// The built-in backend also removes the server's socket, lock and log
	// files before returning; a file it could not delete by the deadline
	// (Windows: another process kept it open) is reported as an error
	// wrapping muxd.ErrEndpointFilesLeft, although the server is gone.
	KillServer() error
	PaneTTY(paneID string) (string, error)
	PaneAudience(paneID string) (attached int, active bool, err error)

	// PaneScreen reports a pane's size and the screen modes its program has
	// set. ErrFitUnsupported when the multiplexer cannot tell (a built-in
	// server started by an older pairmux).
	PaneScreen(paneID string) (ScreenInfo, error)
	// FitPane gives a pane nobody is attached to a temporary size: the human's
	// TUI preview box, so a full-screen program redraws to fit what the human
	// is shown. The size the pane had before the first FitPane is remembered
	// by the multiplexer itself (UnfitPane restores it), so a later fit, or a
	// fit from another TUI, never mistakes a preview size for the real one.
	// Attached humans always own the size: FitPane returns ErrPaneWatched
	// while anyone is attached, and an attach ends the fit. ErrFitUnsupported
	// means this multiplexer cannot do it; callers just skip the fit.
	//
	// On the built-in backend a fit is a lease that lapses on its own unless
	// renewed (FitLease), so a TUI that dies cannot leave a pane small.
	FitPane(paneID string, cols, rows int) error
	// UnfitPane ends a fit: the pane gets back the size it had before, or, if
	// a human attached meanwhile, simply keeps following their terminal. A
	// pane that is not fitted is left alone.
	UnfitPane(paneID string) error
}

// ScreenInfo is a pane's size and the modes that tell a full-screen,
// self-redrawing program from a line-oriented one.
type ScreenInfo struct {
	Cols, Rows   int
	AltScreen    bool // the program switched to the alternate screen
	CursorHidden bool // the program hid the terminal cursor (?25l)
	Mouse        bool // the program asked for mouse reports
	Attached     int  // humans attached (tmux: clients on the session)
	Fitted       bool // a FitPane is in effect
	// MouseEncoding is how the program asked for mouse reports to be
	// encoded: MouseSGR (1006), MouseUTF8 (1005), MouseURXVT (1015) or
	// MouseX10 (none of those). "" means unknown: a built-in server started
	// by an older pairmux, which does not report it.
	MouseEncoding string `json:",omitempty"`
}

// Mouse report encodings (ScreenInfo.MouseEncoding).
const (
	MouseX10   = "x10"
	MouseUTF8  = "utf8"
	MouseSGR   = "sgr"
	MouseURXVT = "urxvt"
)

// FitLease is how long a built-in fit lasts without being renewed. A TUI
// renews the fit of the pane it previews well within it.
const FitLease = 20 * time.Second

var (
	// ErrFitUnsupported reports a multiplexer that cannot fit panes.
	ErrFitUnsupported = errors.New("pane fitting is not supported by this multiplexer")
	// ErrPaneWatched reports a pane a human is attached to: its size is theirs.
	ErrPaneWatched = errors.New("a human is attached to this pane")
	// ErrSizeUnsupported reports a multiplexer that cannot give a new pane a
	// size of its own (NewWindowReq.Cols/Rows).
	ErrSizeUnsupported = errors.New("a terminal size of its own is not supported by this multiplexer")
	// ErrHoldOutputUnsupported reports a multiplexer that cannot hold a new
	// pane's output until a client attaches (NewWindowReq.HoldOutput).
	ErrHoldOutputUnsupported = errors.New("holding a terminal's output until a client attaches is not supported by this multiplexer")
)

var socketNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidSocketName reports whether socket is safe to use as an endpoint name.
// tmux accepts path separators (including ../) in -L, and the built-in server
// turns the name into a file name, so argv separation alone does not prevent
// directory traversal.
func ValidSocketName(socket string) bool { return socketNameRe.MatchString(socket) }

// FitSweeper is implemented by multiplexers whose fits outlive the process
// that made them (tmux, where a fit is a window option): ReleaseFits ends
// every fit whose owner keep does not vouch for (nil keep: every fit). The
// built-in server needs none — its fits are leases that lapse on their own.
type FitSweeper interface {
	ReleaseFits(keep func(owner int) bool) error
}
