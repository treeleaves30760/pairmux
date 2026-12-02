package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// isTTY reports whether pairmux's stdout is an interactive terminal (see
// isTerminal: a character device on Unix, a console on Windows). It is a
// package var so tests can override it.
var isTTY = func() bool { return isTerminal(os.Stdout) }

// stdinIsTTY is isTTY for stdin. Only attach needs it — it reads keystrokes —
// so watch, which only draws, keeps working with a piped stdin.
var stdinIsTTY = func() bool { return isTerminal(os.Stdin) }

// insideTmux reports whether we are already running inside a tmux client (the
// tmux server exports $TMUX to its panes). Package var for test override.
var insideTmux = func() bool {
	return os.Getenv("TMUX") != ""
}

// insideBuiltinPane returns the "<socket>/<pane>" identity of the built-in pane
// this process runs in, or "".
var insideBuiltinPane = func() string {
	return os.Getenv(muxd.BuiltinPaneEnv)
}

// builtinAttach runs the built-in attach client. Package var for test override.
var builtinAttach = muxd.AttachWith

// cmdAttach hands the human a live view of a terminal they can type into. On
// tmux it replaces the pairmux process with a tmux client on the pairmux
// session; on the built-in backend it attaches this terminal to the pane
// directly (detach with Ctrl-b d, as in tmux). It refuses when the current
// process is a poor place to take over the screen.
func (c *Ctx) cmdAttach(args []string) int {
	var opt attachOpts
	pos, err := parseFlags(args, flagSpec{bools: map[string]*bool{"ignore-size": &opt.ignoreSize, "quiet": &opt.quiet, "stream": &opt.stream}})
	if err != nil {
		return c.usage(attachUsage, err.Error())
	}
	if len(pos) > 1 {
		return c.usage(attachUsage, "unexpected argument "+pos[1])
	}
	if opt.stream && opt.ignoreSize {
		return c.fail(output.CodeBadArgs, "--stream and --ignore-size are mutually exclusive: a stream client sizes the terminal",
			"pairmux attach NAME --stream, or pairmux attach NAME --ignore-size")
	}
	if opt.stream {
		opt.quiet = true // it prints nothing of pairmux's own
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}

	var name string
	if len(pos) > 0 {
		name = pos[0]
		if rc, rejected := c.resolveTarget(&name); rejected {
			return rc
		}
	}
	builtin := c.Mux.Backend() == mux.BackendBuiltin
	if _, ok := c.Mux.(mux.StreamAttacher); opt.stream && !ok {
		return c.fail(output.CodeBadArgs, "--stream is not supported on the "+c.Mux.Backend()+" backend: "+mux.ErrStreamAttachUnsupported.Error(),
			"use the built-in multiplexer: PAIRMUX_BACKEND=builtin (for terminals created with it)")
	}

	// Environment refusals: politely decline rather than nest tmux or take
	// over a pipe. Both are E_BAD_ARGS with a concrete escape hatch.
	if !builtin && insideTmux() {
		return c.fail(output.CodeBadArgs,
			"already inside tmux ($TMUX is set); attaching here would nest tmux",
			"detach from the current tmux client, then run pairmux attach from the outer shell (or use another terminal)")
	}
	if !isTTY() || !stdinIsTTY() {
		return c.fail(output.CodeBadArgs,
			"attach needs an interactive terminal, but stdin or stdout is not a tty",
			"run pairmux attach from an interactive shell")
	}

	if name == "" && builtin {
		// The built-in server has no session for a client to land in; attach
		// targets one terminal, so an unambiguous one is chosen for the human.
		picked, rc, failed := c.pickAttachTarget()
		if failed {
			return rc
		}
		name = picked
	}

	var paneID string
	if name != "" {
		term, err := state.ResolveAt(c.Mux, c.StateDir, name)
		if err != nil {
			if errors.Is(err, state.ErrNotFound) {
				return c.noTerminal(name)
			}
			return c.muxErr(err)
		}
		if !term.Alive {
			return c.fail(output.CodeDead,
				fmt.Sprintf("terminal %q is dead", name),
				"journal retained at "+term.Dir+" — pairmux log "+name)
		}
		paneID = term.PaneID
		if !builtin {
			// Focus the requested window so the attach lands on it.
			if err := c.Mux.SelectWindow(name); err != nil {
				return c.muxErr(err)
			}
		}
	} else if !c.Mux.HasSession() {
		return c.fail(output.CodeNoTerminal, "no pairmux session to attach to", "pairmux new")
	}

	if !builtin {
		// A TUI may have fitted windows to its preview box (resize-window,
		// which leaves a window's size manual); an attached human must get
		// their own terminal's size on every window they can switch to — also
		// when the TUI that fitted them died without cleaning up.
		if fs, ok := c.Mux.(mux.FitSweeper); ok {
			_ = fs.ReleaseFits(nil)
		}
		return c.execTmuxAttach(opt)
	}
	if insideBuiltinPane() == c.Mux.SocketName()+"/"+paneID {
		return c.fail(output.CodeBadArgs,
			fmt.Sprintf("this shell is running inside terminal %q; attaching it to itself would loop", name),
			"run pairmux attach from another terminal")
	}
	res, err := builtinAttach(c.Mux.SocketName(), paneID, muxd.AttachOptions{IgnoreSize: opt.ignoreSize, Stream: opt.stream})
	if errors.Is(err, muxd.ErrIgnoreSizeUnsupported) {
		return c.fail(output.CodeTmux, err.Error(),
			"restart the built-in multiplexer once its terminals are no longer needed (pairmux kill --all), or attach without --ignore-size")
	}
	if errors.Is(err, muxd.ErrStreamUnsupported) {
		return c.fail(output.CodeTmux, err.Error(),
			"restart the built-in multiplexer once its terminals are no longer needed (pairmux kill --all)")
	}
	if err != nil {
		return c.muxErr(err)
	}
	if opt.quiet {
		return 0 // the caller wrapping attach reports how it ended
	}
	if res.Detached {
		// Printed straight to the human, past emit: name it as they did.
		fmt.Fprintf(c.Stdout, "[detached from %s] tell the agent what you did: pairmux note %s \"...\"\n", c.callerName(name), c.callerName(name))
	} else if res.Message != "" {
		fmt.Fprintf(c.Stdout, "[%s]\n", output.PrintableLine(res.Message))
	}
	return 0
}

// pickAttachTarget chooses the terminal a name-less built-in attach opens:
// the only live one. Several live terminals are listed for the human to pick.
func (c *Ctx) pickAttachTarget() (string, int, bool) {
	terms, err := state.ListAt(c.Mux, c.StateDir)
	if err != nil {
		return "", c.muxErr(err), true
	}
	var live []string
	for _, t := range terms {
		if t.Alive {
			live = append(live, t.Name)
		}
	}
	switch len(live) {
	case 0:
		return "", c.fail(output.CodeNoTerminal, "no live terminal to attach to", "pairmux new"), true
	case 1:
		return live[0], 0, false
	}
	return "", c.fail(output.CodeBadArgs,
		"several terminals are running; name one: "+strings.Join(live, ", "),
		"pairmux attach "+live[0]), true
}
