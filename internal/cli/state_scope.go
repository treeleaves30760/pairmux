package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/backend"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

const terminalNameHint = `names match ^[a-z0-9][a-z0-9_-]{0,31}$`
const socketNameHint = `socket names match ^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`

// rejectInvalidSocket is the global boundary for the endpoint name (tmux's -L
// value, or the built-in server's socket file name). tmux itself accepts ../
// in socket names, so every handler that can touch state or the multiplexer
// calls this before doing either. Both clients repeat the check as defense in
// depth for future call sites.
func (c *Ctx) rejectInvalidSocket() (rc int, rejected bool) {
	if mux.ValidSocketName(c.Mux.SocketName()) {
		return 0, false
	}
	return c.fail(output.CodeBadArgs, fmt.Sprintf("invalid socket name %q", c.Mux.SocketName()), socketNameHint), true
}

// rejectInvalidTerminalName is the common boundary for every command that
// accepts a terminal name. Callers invoke it immediately after positional
// parsing, before any state or tmux operation.
func (c *Ctx) rejectInvalidTerminalName(name string) (rc int, rejected bool) {
	if state.ValidName(name) {
		return 0, false
	}
	return c.fail(output.CodeBadArgs, fmt.Sprintf("invalid name %q", name), terminalNameHint), true
}

// namespaceDir is this invocation's endpoint-specific state directory.
// StateDir remains the user-configured root so --socket and PAIRMUX_SOCKET take
// the same path even though global flag parsing lives outside the state
// package; the backend is part of the endpoint, so tmux and built-in terminals
// of the same name never share state.
func (c *Ctx) namespaceDir() string {
	return state.SocketDirFor(c.StateDir, c.Mux.Backend(), c.Mux.SocketName())
}

// layer returns a client for another endpoint on this invocation's backend.
// Nested layers always live on their parent's backend: every terminal is
// created with PAIRMUX_BACKEND set to it.
func (c *Ctx) layer(socket string) mux.Mux {
	return backend.OpenKind(c.Mux.Backend(), socket)
}

func (c *Ctx) terminalDir(name string) string {
	return filepath.Join(c.namespaceDir(), name)
}

// liveChildLayerOf returns the endpoint of the nested pairmux layer a terminal
// on socket is driving, or "" when it is driving none.
//
// The cheap half comes first on purpose: a terminal that has never created a
// child has no namespace directory for one, which is an os.Stat rather than a
// tmux round-trip, and that is nearly every terminal in nearly every listing.
// Only a terminal that did create children pays for the liveness check, which
// is what distinguishes a layer still running from the directory left behind by
// one that has been killed.
func (c *Ctx) liveChildLayerOf(socket, name string) string {
	child := state.LayerSocket(c.StateDir, c.Mux.Backend(), socket, name)
	if !c.layerRuns(child, 0) || c.sharedLayer(socket, name) {
		return ""
	}
	return child
}

// layerRuns reports whether anything runs on the endpoint child or on a named
// layer below it. A layer can have nothing of its own and still lead to one
// that runs: `new --name a/b/x` opens only b's.
func (c *Ctx) layerRuns(child string, depth int) bool {
	if depth >= maxLayerDepth || !isDir(state.SocketDirFor(c.StateDir, c.Mux.Backend(), child)) {
		return false
	}
	return c.layer(child).HasSession() ||
		slices.ContainsFunc(state.NamedLayers(c.StateDir, c.Mux.Backend(), child), func(name string) bool {
			return c.layerRuns(state.LayerSocket(c.StateDir, c.Mux.Backend(), child, name), depth+1)
		})
}

// sharedLayer reports that the layer endpoint of the dead terminal name on
// socket is in fact in use by a live terminal elsewhere (state.JoinedTwins), so
// that it is not name's to show, kill or wait for.
func (c *Ctx) sharedLayer(socket, name string) bool {
	if state.IsNamedLayer(c.StateDir, c.Mux.Backend(), socket, name) {
		return false
	}
	twins := state.JoinedTwins(c.StateDir, c.Mux.Backend(), socket, name)
	return len(twins) > 0 && !c.terminalRuns(socket, name) &&
		slices.ContainsFunc(twins, func(t state.LayerRef) bool { return c.terminalRuns(t.Socket, t.Name) })
}

func (c *Ctx) terminalRuns(socket, name string) bool {
	panes, err := c.layer(socket).ListManaged()
	return err == nil && slices.ContainsFunc(panes, func(p mux.PaneInfo) bool { return p.Name == name && !p.Dead })
}

// layersElsewhere returns the named layers of this endpoint that run on the
// backend this invocation does not use, and that backend. A client started
// without tmux on its PATH opens them on the built-in one. It looks only when
// the backend was chosen automatically: naming one is a decision.
func (c *Ctx) layersElsewhere() (kind string, names []string) {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv(backend.Env))); v != "" && v != "auto" {
		return "", nil
	}
	kind = mux.BackendTmux
	if c.Mux.Backend() == kind {
		kind = mux.BackendBuiltin
	}
	socket := c.baseSocket()
	if len(state.NamedLayers(c.StateDir, kind, socket)) == 0 {
		return "", nil
	}
	there := &Ctx{StateDir: c.StateDir, Mux: backend.OpenKind(kind, socket)}
	return kind, there.liveNamedLayers(socket)
}

// layerElsewhere is the other backend when the layer name runs there and is not
// known here, else "".
func (c *Ctx) layerElsewhere(name string) string {
	kind, names := c.layersElsewhere()
	if !slices.Contains(names, name) || slices.Contains(state.LayerNames(c.StateDir, c.Mux.Backend(), c.baseSocket()), name) {
		return ""
	}
	return kind
}

// maxLayerDepth bounds how far killLayers will descend. Endpoint names strictly
// lengthen with depth (state.ChildSocket), so a cycle is not reachable; the cap
// is there so a corrupted state tree cannot turn a kill into a runaway.
const maxLayerDepth = 16

// killLayers tears down the nested pairmux layers a terminal owns, deepest
// first, and returns the endpoints it destroyed.
//
// This is part of killing the terminal, not an extra. A child layer exists only
// to serve one terminal, and its panes are the sub-agents that terminal was
// driving: left behind they keep running, unattached and unlisted at every
// layer a human is likely to look at, which for an agent means it keeps
// spending. Each layer is its own server (tmux or built-in), so a grandchild
// does not go with its parent's server — the descent has to be explicit.
func (c *Ctx) killLayers(socket, name string, depth int) []string {
	if depth >= maxLayerDepth {
		return nil
	}
	child := state.LayerSocket(c.StateDir, c.Mux.Backend(), socket, name)
	if !isDir(state.SocketDirFor(c.StateDir, c.Mux.Backend(), child)) || c.sharedLayer(socket, name) {
		return nil
	}
	cl := c.layer(child)
	running := cl.HasSession()
	// Dead terminals too: one that ended by itself leaves its layer running. Not
	// one whose layer may as well be another terminal's, which nobody asked to end.
	below := slices.DeleteFunc(state.LayerNames(c.StateDir, c.Mux.Backend(), child), func(n string) bool {
		return !state.IsNamedLayer(c.StateDir, c.Mux.Backend(), child, n) &&
			len(state.JoinedTwins(c.StateDir, c.Mux.Backend(), child, n)) > 0
	})
	if running {
		if panes, err := cl.ListManaged(); err == nil {
			for _, p := range panes {
				if !p.Dead && state.ValidName(p.Name) && !slices.Contains(below, p.Name) {
					below = append(below, p.Name)
				}
			}
		}
	}
	var killed []string
	for _, n := range below {
		killed = append(killed, c.killLayers(child, n, depth+1)...)
	}
	if !running {
		return killed
	}
	_ = cl.KillServer() // its own endpoint, owned by this terminal alone
	return append(killed, child)
}

// layersNext renders killLayers' result as a line for an envelope's next steps,
// or "" when nothing nested was running.
func layersNext(killed []string) string {
	if len(killed) == 0 {
		return ""
	}
	return fmt.Sprintf("also tore down %d nested layer(s) it was driving: %s",
		len(killed), strings.Join(killed, ", "))
}
