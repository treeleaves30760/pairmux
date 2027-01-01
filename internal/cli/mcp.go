package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/treeleaves30760/pairmux/internal/backend"
	"github.com/treeleaves30760/pairmux/internal/mcpserver"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
	"github.com/treeleaves30760/pairmux/internal/version"
)

// cmdMCP starts the newline-delimited MCP stdio transport. Once serving begins,
// stdout belongs exclusively to JSON-RPC; startup and transport failures are
// therefore reported on stderr rather than through a pairmux.v1 envelope.
func (c *Ctx) cmdMCP(args []string) int {
	var layer string
	seen := map[string]bool{}
	dash := -1
	pos, err := parseFlags(args, flagSpec{vals: map[string]*string{"layer": &layer}, seen: seen, beforeDash: &dash})
	if err != nil {
		return c.usage(mcpUsage, err.Error())
	}
	if len(pos) == 0 || pos[0] != "serve" || dash == 0 || (dash < 0 && len(pos) != 1) || (dash >= 0 && dash != 1) {
		return c.usage(mcpUsage, "serve is the only supported MCP transport command")
	}
	once := pos[1:]
	if dash == 1 {
		// A reply, not a session: always the envelope a tool call returns.
		c.JSON = true
		if err := mcpCommand(once, seen["layer"]); err != nil {
			return c.usage(mcpUsage, err.Error())
		}
	}
	if seen["layer"] {
		if err := c.enterNamedLayer(layer); err != nil {
			if dash == 1 {
				return c.fail(output.CodeBadArgs, err.Error(), "pairmux ls --tree")
			}
			_, _ = fmt.Fprintf(os.Stderr, "pairmux mcp: %v\n", err)
			return 1
		}
	}
	if dash == 1 {
		if rc, refused := c.enforceScope(once); refused {
			return rc
		}
		return c.dispatch(once)
	}
	executable, err := os.Executable()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "pairmux mcp: resolve executable: %v\n", err)
		return 1
	}
	// One peek --diff baseline per connected agent: every tool call is a fresh
	// pairmux process, so without an identity of its own an MCP client would
	// share the "default" baseline with whoever else peeks without one.
	if os.Getenv(PeekAsEnv) == "" {
		_ = os.Setenv(PeekAsEnv, fmt.Sprintf("mcp-%d-%d", os.Getpid(), time.Now().Unix()))
	}
	server := mcpserver.New(
		mcpserver.SubprocessExecutor{Path: executable},
		c.Mux.SocketName(),
		version.Version,
		os.Stderr,
	)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := server.Serve(ctx, os.Stdin, c.Stdout); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "pairmux mcp: %v\n", err)
		return 1
	}
	return 0
}

// mcpCommand refuses what is not a command that a tool of the server runs, each of
// which gives one reply, or deny, with which an agent withdraws its own request.
func mcpCommand(args []string, layered bool) error {
	if len(args) == 0 {
		return errors.New("name a pairmux command after --")
	}
	flags := args
	if at := slices.Index(args, "--"); at >= 0 {
		flags = args[:at]
	}
	switch cmd := args[0]; {
	case cmd == "events" && !slices.Contains(flags, "--wait"):
		return errors.New("events needs --wait here, for one reply")
	case cmd == "deny":
		// An agent takes back its own held input; the log never says that a person
		// refused it. Without a mark of an agent it would.
		if _, agent := agentContext(); !agent && !layered {
			return errors.New("deny needs --layer here: it withdraws what an agent of that layer asked for")
		}
	case !slices.Contains([]string{"new", "run", "peek", "wait", "send", "ask", "tell", "log", "ls", "events", "kill", "note", "report", "doctor"}, cmd):
		return fmt.Errorf("%q is not a command of an MCP client", cmd)
	case isHelpRequest(args):
		return errors.New("help is no reply: pairmux help " + cmd)
	}
	return nil
}

// enterNamedLayer moves this process, and every tool call it will run, onto the
// layer name below the endpoint it was started on, and confines them to it. An
// agent that is not in a pairmux terminal (its framework started the server)
// then stands where one in a terminal called name would: it may drive its own
// terminals and what they drive, not the person's or another agent's, and the
// commands kept for a person refuse it.
func (c *Ctx) enterNamedLayer(name string) error {
	if !state.ValidName(name) {
		return fmt.Errorf("invalid --layer %q: %s", name, terminalNameHint)
	}
	parent := c.Mux.SocketName()
	if !mux.ValidSocketName(parent) {
		return fmt.Errorf("invalid socket name %q", parent)
	}
	if err := c.followNamedLayer(parent, name); err != nil {
		return err
	}
	if kind := c.Mux.Backend(); !state.IsNamedLayer(c.StateDir, kind, parent, name) &&
		!state.Known(c.StateDir, kind, parent, name) && c.unnamedLayerRuns(parent, name) {
		return fmt.Errorf("--layer %s: terminals opened earlier as %s/<name> still run outside any layer; end them, or choose another name (they are listed by pairmux --socket %s ls)",
			name, name, state.ChildSocket(parent, name))
	}
	if err := state.NameLayer(c.StateDir, c.Mux.Backend(), parent, name); err != nil {
		if errors.Is(err, state.ErrLayerTaken) {
			return fmt.Errorf("--layer %s: %w; choose another name, or free it with pairmux prune %s once that terminal is dead", name, err, name)
		}
		return err
	}
	child := state.LayerSocket(c.StateDir, c.Mux.Backend(), parent, name)
	// The backend too: each tool call would otherwise choose one for itself, and
	// could open the layer where the parent does not look.
	for _, kv := range [][2]string{{"PAIRMUX_SOCKET", child}, {ScopeEnv, child}, {backend.Env, c.Mux.Backend()}, {layerEnv, parent + "/" + name}} {
		if err := os.Setenv(kv[0], kv[1]); err != nil {
			return err
		}
	}
	// A terminal this server was started in is not the client's: no reports there.
	for _, k := range []string{OwnerSocketEnv, NameEnv} {
		if err := os.Unsetenv(k); err != nil {
			return err
		}
	}
	c.Mux = c.layer(child)
	return nil
}

// followNamedLayer moves this invocation to the other backend when the layer was
// opened there and not here. A framework started from a desktop often has no
// tmux on its PATH and would pick the built-in one, where the person who opened
// the layer with tmux does not see it.
func (c *Ctx) followNamedLayer(parent, name string) error {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv(backend.Env))); v != "" && v != "auto" {
		return nil
	}
	here, other := c.Mux.Backend(), mux.BackendTmux
	if here == other {
		other = mux.BackendBuiltin
	}
	if state.IsNamedLayer(c.StateDir, here, parent, name) || !state.IsNamedLayer(c.StateDir, other, parent, name) {
		return nil
	}
	if other == mux.BackendTmux {
		if _, err := exec.LookPath("tmux"); err != nil {
			return fmt.Errorf("layer %q was opened with tmux, which is not on this program's PATH; add tmux's folder to PATH, or set %s=builtin to use the built-in multiplexer instead; when nothing uses that layer any more, pairmux prune %s frees the name", name, backend.Env, name)
		}
	}
	there := &Ctx{StateDir: c.StateDir, Mux: backend.OpenKind(other, parent)}
	if there.liveChildLayerOf(parent, name) != "" {
		c.Mux = there.Mux
	}
	return nil
}
