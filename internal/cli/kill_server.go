package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// Values of the envelope's server field (kill --all --server).
const (
	serverStopped    = "stopped"     // a server was running and is gone
	serverNotRunning = "not_running" // there was none to stop
)

// killFlagsError validates kill's flag combination, returning the usage hint
// for a misuse or "" when it is fine. Pure: unit-tested directly.
func killFlagsError(all, server bool, positionals int) string {
	switch {
	case all && positionals > 0:
		return "either --all or a name, not both"
	case server && positionals > 0:
		return "--server stops the endpoint's whole server, so it goes with --all, never with a name: pairmux kill --all --server"
	case server && !all:
		return "--server needs --all: pairmux kill --all --server"
	}
	return ""
}

// unmanagedLister is implemented by the tmux backend (tmux.Client): the
// windows on its server that pairmux did not create. The built-in server
// only ever holds pairmux's terminals, so it has no such windows.
type unmanagedLister interface {
	UnmanagedWindows() ([]string, error)
}

// killAllServer is kill --all --server: kill --all, then stop this endpoint's
// multiplexer server and return only once it is gone (mux.Mux.KillServer).
// The nested layers the killed terminals drove are torn down by kill --all
// itself, their servers included (killLayers).
//
// On tmux the server may hold windows a human opened, or other sessions; it
// is then refused before anything is killed, never stopped with them.
func (c *Ctx) killAllServer() int {
	if rc, refused := c.refuseForeignServer(); refused {
		return rc
	}
	running := c.Mux.HasSession()
	names, layers, warnings, rc, failed := c.killAllTerminals()
	if failed {
		return rc
	}
	server := serverNotRunning
	err := c.Mux.KillServer()
	var leftover error
	if errors.Is(err, muxd.ErrEndpointFilesLeft) {
		// The server is gone; only files another process kept open are
		// left. That is not a failure of the kill — the next server starts
		// over them — so it is reported, not failed (see muxd.waitGone).
		leftover = err
		if !state.IsNoServer(err) {
			err = nil
		}
	}
	if err == nil {
		server = serverStopped
	} else if !state.IsNoServer(err) {
		if len(warnings) > 0 {
			err = fmt.Errorf("%w. %s", err, strings.Join(warnings, " "))
		}
		return c.muxErr(fmt.Errorf("terminals killed (%s), but stopping the server failed: %w",
			strings.Join(names, ", "), err))
	} else if running {
		// It was running and went away by itself once its last terminal
		// was killed (a tmux server whose pairmux session closed).
		server = serverStopped
	}
	next := c.killAllServerNext(server, layers)
	if leftover != nil {
		next[0] = c.leftoverNext(server, leftover)
	}
	return c.emit(output.Envelope{Status: "killed", Server: server,
		Output: strings.Join(names, "\n"), Next: append(next, warnings...)})
}

// leftoverNext replaces the first next step when the server is gone but some
// of its runtime files could not be deleted.
func (c *Ctx) leftoverNext(server string, err error) string {
	what := fmt.Sprintf("server of endpoint %q stopped", c.Mux.SocketName())
	if server == serverNotRunning {
		what = fmt.Sprintf("no server was running on endpoint %q", c.Mux.SocketName())
	}
	return what + ", but runtime files another process kept open could not be removed (" + err.Error() +
		"); harmless: the next pairmux new starts a fresh server over them, and a later kill --all --server removes them"
}

// killAllServerNext is kill --all --server's next steps: kill --all's, with
// what happened to the server first.
func (c *Ctx) killAllServerNext(server string, layers []string) []string {
	line := fmt.Sprintf("no server was running on endpoint %q: nothing to stop", c.Mux.SocketName())
	if server == serverStopped {
		line = fmt.Sprintf("server of endpoint %q stopped; the next pairmux new starts a fresh one", c.Mux.SocketName())
		if c.Mux.Backend() == mux.BackendBuiltin {
			line = fmt.Sprintf("server of endpoint %q stopped: no process, socket, lock or log left from this run; the next pairmux new starts a fresh one", c.Mux.SocketName())
		}
	}
	return append([]string{line}, c.killAllNext(layers)...)
}

// refuseForeignServer refuses --server when the endpoint's server holds
// windows pairmux does not manage (tmux only), before anything is killed.
func (c *Ctx) refuseForeignServer() (int, bool) {
	ul, ok := c.Mux.(unmanagedLister)
	if !ok {
		return 0, false
	}
	labels, err := ul.UnmanagedWindows()
	if err != nil {
		if state.IsNoServer(err) {
			return 0, false
		}
		return c.muxErr(err), true
	}
	if len(labels) == 0 {
		return 0, false
	}
	return c.fail(output.CodeBusy,
		fmt.Sprintf("the tmux server of endpoint %q holds %d window(s) pairmux does not manage (%s); it is not stopped with them, and nothing was killed",
			c.Mux.SocketName(), len(labels), strings.Join(labels, ", ")),
		"pairmux kill --all   # kills pairmux's terminals and leaves the server; or close those windows, then retry --server"), true
}
