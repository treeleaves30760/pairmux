package cli

import (
	"slices"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// treeNode is one terminal somewhere in the layer tree below this
// invocation's endpoint, with everything ls and the TUI show about it.
type treeNode struct {
	Socket  string // endpoint that owns the terminal
	Path    string // address from the root endpoint: "worker/tests"
	Depth   int    // 0 for the root endpoint's own terminals
	Term    state.Terminal
	Status  core.Status
	Pending string // running command, if any
	Lock    int
	Notes   int
	LastMod time.Time
	Child   string // live endpoint this terminal drives, or ""
	// Layer is the named layer a terminal at the top of it is on ("" for every
	// other terminal): no terminal stands above it to show the name.
	Layer string
	// Approval is the request waiting for a human on this terminal, or nil.
	Approval *output.Approval
	Last     bool // last sibling in its layer (for tree drawing)
	// Exit is how a dead terminal's program ended, when that was recorded.
	Exit *core.Exit
	// Agent is the coding agent the terminal was started on, or nil.
	Agent *output.AgentInfo
}

// walkTree lists the terminals of this invocation's endpoint and, when
// recurse is set, of every live layer below it, depth first so each layer
// follows the terminal that drives it.
func (c *Ctx) walkTree(recurse bool) ([]treeNode, error) {
	var out []treeNode
	err := c.walkLayer(c.Mux, "", 0, recurse, &out)
	return out, err
}

func (c *Ctx) walkLayer(m mux.Mux, prefix string, depth int, recurse bool, out *[]treeNode) error {
	terms, err := state.ListAt(m, c.StateDir)
	if err != nil {
		return err
	}
	for i, t := range terms {
		j := &journal.Journal{Dir: t.Dir}
		st := deriveTerminalStatus(j, t.Alive, t.Mode, t.Meta.Shell == "")
		st, _ = detect.Refine(j, st, t.Mode)
		n := treeNode{
			Socket: m.SocketName(), Path: prefix + t.Name, Depth: depth, Term: t, Status: st,
			Lock: lockHolderPID(t.Dir), Notes: len(readUnseenNotes(j)), Last: i == len(terms)-1,
			Approval: pendingInfo(t.Dir),
			Agent:    agentInfo(t.Meta, t.Alive, j),
		}
		if st == core.StatusRunning || st == core.StatusAwaitingInput {
			if pending, ok, err := j.PendingCmd(); err == nil && ok {
				n.Pending = pending.Text
			}
		}
		if mt, ok := j.LastModified(); ok {
			n.LastMod = mt
		}
		if !t.Alive {
			if ex, ok := journal.ReadExit(t.Dir); ok {
				n.Exit = &ex
			}
		}
		n.Child = c.liveChildLayerOf(m.SocketName(), t.Name)
		*out = append(*out, n)
		if recurse && n.Child != "" && depth+1 < maxLayerDepth {
			// A layer that cannot be listed is shown as empty rather than
			// failing the whole tree: its parent's row still says it exists.
			_ = c.walkLayer(c.layer(n.Child), n.Path+"/", depth+1, true, out)
		}
	}
	if recurse {
		c.walkNamedLayers(m, prefix, depth, terms, out)
	}
	return nil
}

// walkNamedLayers adds the live layers of m that no terminal drives, such as
// the one of `mcp serve --layer`. Nothing stands for the layer itself: its
// terminals are listed beside m's own, each with the path that addresses it.
func (c *Ctx) walkNamedLayers(m mux.Mux, prefix string, depth int, terms []state.Terminal, out *[]treeNode) {
	for _, name := range c.liveNamedLayers(m.SocketName(), terms) {
		from := len(*out)
		_ = c.walkLayer(c.layer(state.ChildSocket(m.SocketName(), name)), prefix+name+"/", depth, true, out)
		for i := from; i < len(*out); i++ {
			if (*out)[i].Depth == depth {
				(*out)[i].Layer = strings.TrimSuffix(name+"/"+(*out)[i].Layer, "/")
			}
		}
	}
	// Siblings now end with the last layer's last terminal.
	last := true
	for i := len(*out) - 1; i >= 0 && (*out)[i].Depth >= depth; i-- {
		if (*out)[i].Depth == depth {
			(*out)[i].Last, last = last, false
		}
	}
}

// liveNamedLayers returns the named layers of socket that are running, without
// those a terminal of the same name among terms already stands for.
func (c *Ctx) liveNamedLayers(socket string, terms []state.Terminal) []string {
	var live []string
	for _, name := range state.NamedLayers(c.StateDir, c.Mux.Backend(), socket) {
		driven := slices.ContainsFunc(terms, func(t state.Terminal) bool { return t.Name == name })
		if !driven && c.liveChildLayerOf(socket, name) != "" {
			live = append(live, name)
		}
	}
	return live
}

// row renders a node as an ls row; withPath adds the path (ls --tree).
func (n treeNode) row(withPath bool) output.TerminalRow {
	r := output.TerminalRow{
		Name: n.Term.Name, Status: string(n.Status), Mode: string(n.Term.Mode),
		CurrentCmd: n.Pending, LockHolder: n.Lock, Notes: n.Notes, ChildSocket: n.Child,
		Approval: n.Approval, Exit: n.Exit, Agent: n.Agent,
	}
	if n.Term.Alive {
		r.Pid, r.Cols, r.Rows, r.Held = n.Term.Pid, n.Term.Cols, n.Term.Rows, n.Term.Held
	}
	if !n.LastMod.IsZero() {
		r.LastActivity = n.LastMod.UTC().Format(time.RFC3339)
	}
	if withPath {
		r.Path = n.Path
	}
	return r
}
