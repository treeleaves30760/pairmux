package cli

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// The agent hierarchy.
//
// An agent running in a pairmux terminal that itself uses pairmux builds its
// own layer: every terminal is created with PAIRMUX_SOCKET set to its child
// endpoint (state.ChildSocket), so whatever it opens lands one level down. That
// alone gives a tree — a coordinator, its workers, their sub-workers — but not a
// chain of command: nothing stopped a worker from passing --socket and typing
// into its coordinator, or into a sibling, or into the session a human is
// driving at the top.
//
// The scope closes that. Each terminal is also told its scope (the same child
// endpoint) and its owner (the endpoint that holds it). A process carrying a
// scope may address that layer and anything below it, and nothing else: control
// flows down, never up or sideways. The one upward channel is a report — a note
// on the reporter's own terminal in its owner's layer, which is how a worker
// tells its coordinator a turn is over. The top of the tree, whatever runs in
// the human's own terminal, has no scope and is addressable only by the human.
//
// This is a guardrail for cooperating agents, not a security boundary: every
// layer runs as the same user, and a process that deliberately clears its
// environment is outside it. What it reliably prevents is the realistic failure
// — an agent that copies a --socket out of a hint, a log or its own creator's
// instructions and drives a terminal it was never given.
const (
	// ScopeEnv is the endpoint a terminal's processes are confined to.
	ScopeEnv = "PAIRMUX_SCOPE"
	// OwnerSocketEnv is the endpoint that owns the terminal — where its own
	// row, journal and notes live. report writes there.
	OwnerSocketEnv = "PAIRMUX_OWNER_SOCKET"
	// NameEnv is the terminal's own name in its owner's layer.
	NameEnv = "PAIRMUX_NAME"
	// layerEnv is "<endpoint>/<name>" of the layer `mcp serve --layer` serves,
	// for the pairmux processes of its tool calls.
	layerEnv = "PAIRMUX_LAYER"
)

// scopeExempt lists commands that never reach a terminal, plus report, which
// is the sanctioned upward channel and checks its own target.
func scopeExempt(cmd string) bool {
	return noTerminalCommand(cmd) || cmd == "report"
}

// enforceScope refuses a command whose endpoint lies outside the caller's
// scope. It runs once, before dispatch, against the endpoint the invocation
// resolved (--socket, else PAIRMUX_SOCKET); path addressing (a/b/c) only ever
// descends from there, so it cannot leave a scope this check admitted.
func (c *Ctx) enforceScope(rest []string) (int, bool) {
	scope := os.Getenv(ScopeEnv)
	if scope == "" || len(rest) == 0 {
		return 0, false
	}
	cmd := rest[0]
	if cmd == "--" && len(rest) > 1 {
		cmd = rest[1]
	}
	if scopeExempt(cmd) {
		return 0, false
	}
	target := c.Mux.SocketName()
	if state.IsDescendantLayer(c.StateDir, c.Mux.Backend(), scope, target) {
		return 0, false
	}
	// The pre-report recipe: `pairmux --socket <owner> note <own name> "..."`.
	// It is the same upward report, spelled the long way, so it stays allowed.
	if cmd == "note" && target == os.Getenv(OwnerSocketEnv) && firstPositional(rest[1:]) == os.Getenv(NameEnv) {
		return 0, false
	}
	return c.fail(output.CodeScope,
		fmt.Sprintf("endpoint %q is outside this terminal's scope %q: an agent may drive its own layer and the layers below it, never its owner, its siblings or the top", target, scope),
		`pairmux ls --tree   # what you may drive; tell your owner with: pairmux report "..."`), true
}

// firstPositional returns the first argument that is not a flag.
func firstPositional(args []string) string {
	for _, a := range args {
		if a == "--" {
			continue
		}
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

// resolveTarget validates a terminal reference and, for a path, moves this
// invocation onto the layer it names. "worker/sub" is terminal "sub" in the
// layer worker drives; any depth works, relative to the current endpoint. A
// coordinator can therefore reach a sub-agent directly without spelling out
// derived endpoint names, and since a path only descends, a scoped caller
// stays inside its scope.
//
// On success *name is the leaf and replies are rewritten to show the path, so
// the next steps they suggest still address the same terminal.
func (c *Ctx) resolveTarget(name *string) (int, bool) {
	ref := *name
	if !strings.Contains(ref, "/") {
		return c.rejectInvalidTerminalName(ref)
	}
	// Strict: a leading "/" would read an absolute filesystem path as a
	// terminal path, and empty segments hide typos.
	segs := strings.Split(ref, "/")
	for _, s := range segs {
		if !state.ValidName(s) {
			return c.fail(output.CodeBadArgs, fmt.Sprintf("invalid name %q in terminal path %q", s, ref),
				"paths are terminal names joined by /, e.g. worker/tests — "+terminalNameHint), true
		}
	}
	socket := c.baseSocket()
	before, joined := socket, socket // joined: where the path led before 1.19.0
	for _, s := range segs[:len(segs)-1] {
		before = joined
		joined = state.ChildSocket(joined, s)
		socket = c.layerOn(socket, s)
		c.above = append(c.above, socket)
		if c.opening == nil || len(*c.opening) == 0 {
			joined = socket
		}
	}
	if c.opening != nil && len(*c.opening) > 1 && c.unnamedLayerRuns(before, segs[len(segs)-2]) {
		socket, *c.opening = joined, nil
	}
	leaf := segs[len(segs)-1]
	if c.Mux.SocketName() != socket {
		if c.aliases != nil {
			return c.fail(output.CodeBadArgs,
				fmt.Sprintf("%q is on another layer than the other terminals named", ref),
				"name terminals of one layer per call"), true
		}
		c.Mux = c.layer(socket)
	}
	if c.aliases == nil {
		c.aliases = map[string]string{}
	}
	c.aliases[leaf] = strings.Join(segs, "/")
	*name = leaf
	return 0, false
}

// layerOn is the endpoint a path through name leads to from socket. For `new`
// (see Ctx.opening), a name that is nobody's yet becomes a layer that no
// terminal drives; openLayers records it once nothing can refuse the terminal
// any more, and listings then show what is on it.
func (c *Ctx) layerOn(socket, name string) string {
	kind := c.Mux.Backend()
	if c.opening == nil || state.IsNamedLayer(c.StateDir, kind, socket, name) ||
		state.Known(c.StateDir, kind, socket, name) || c.unnamedLayerRuns(socket, name) {
		return state.LayerSocket(c.StateDir, kind, socket, name)
	}
	*c.opening = append(*c.opening, state.LayerRef{Socket: socket, Name: name})
	return state.NamedLayerSocket(socket, name)
}

// unnamedLayerRuns reports terminals that run below name on socket although no
// terminal has that name and no record does: before 1.19.0 `new --name a/x` opened
// them so, and --socket still can. Naming the layer now would lead paths past them.
func (c *Ctx) unnamedLayerRuns(socket, name string) bool {
	child := state.ChildSocket(socket, name)
	return isDir(state.SocketDirFor(c.StateDir, c.Mux.Backend(), child)) &&
		!c.sharedLayer(socket, name) && c.layer(child).HasSession()
}

// clientMark is how KohakuTerrarium knows the programs it has to end along with
// an MCP server it started: each of them inherits this variable, whose value is
// that client's own.
const clientMark = "KT_STARTED_AS"

// ensureSession starts the endpoint's server when none runs, and decides whether
// the new terminal gets the mark of the client that opens it. Whoever opened an
// endpoint decides how long its terminals live: when that was not this client, its
// end must not reach into them, and when it was, they all end with it. The servers
// are asked, for they know what they were started with: a record could be stale.
func (c *Ctx) ensureSession() error {
	c.leaveClientMark()
	if err := c.Mux.EnsureSession(); err != nil {
		return err
	}
	c.leaveClientMark() // another command may have started it
	return nil
}

// leaveClientMark drops the mark when somebody else opened the endpoint, or, while
// it does not run, the nearest one above it on the path that does.
func (c *Ctx) leaveClientMark() {
	mark := os.Getenv(clientMark)
	if mark == "" {
		return
	}
	above := append([]string{c.baseSocket()}, c.above...)
	for _, m := range append([]mux.Mux{c.Mux}, c.layers(above)...) {
		if m.HasSession() {
			if m.ServerEnv(clientMark) != mark {
				_ = os.Unsetenv(clientMark)
			}
			return
		}
	}
}

// layers opens the endpoints named, last first.
func (c *Ctx) layers(sockets []string) []mux.Mux {
	out := make([]mux.Mux, 0, len(sockets))
	for _, s := range slices.Backward(sockets) {
		out = append(out, c.layer(s))
	}
	return out
}

func (c *Ctx) openLayers() error {
	if c.opening == nil {
		return nil
	}
	refs := *c.opening
	// A client with a layer records it again: prune may have taken the record
	// while the client had no terminal open.
	if parent, name, ok := strings.Cut(os.Getenv(layerEnv), "/"); ok &&
		state.NamedLayerSocket(parent, name) == c.baseSocket() {
		refs = append([]state.LayerRef{{Socket: parent, Name: name}}, refs...)
	}
	for _, r := range refs {
		if err := state.NameLayer(c.StateDir, c.Mux.Backend(), r.Socket, r.Name); err != nil {
			return err
		}
	}
	return nil
}

// resolveTargets keeps the whole list on one layer. Check the prefixes
// before resolving any path: once resolveTarget moves the invocation, a
// bare name would otherwise silently address a terminal in the new layer.
func (c *Ctx) resolveTargets(names []string) (int, bool) {
	layer := func(name string) string { return name[:strings.LastIndexByte(name, '/')+1] }
	for _, name := range names[1:] {
		if layer(name) != layer(names[0]) {
			return c.fail(output.CodeBadArgs, "terminals are on different layers",
				"name terminals of one layer per call, e.g. worker/a,worker/b"), true
		}
	}
	for i := range names {
		if rc, rejected := c.resolveTarget(&names[i]); rejected {
			return rc, true
		}
	}
	return 0, false
}

// baseSocket is the endpoint the invocation started on, before any path moved
// it to another layer.
func (c *Ctx) baseSocket() string {
	if c.origSocket != "" {
		return c.origSocket
	}
	c.origSocket = c.Mux.SocketName()
	return c.origSocket
}

// rewriteAliases makes a reply produced on a path's leaf layer read in the
// caller's terms: the terminal field and the terminal argument of each
// suggested pairmux command become the path again.
func (c *Ctx) rewriteAliases(e *output.Envelope) {
	if len(c.aliases) == 0 {
		return
	}
	for i := range e.Results {
		c.rewriteAliases(&e.Results[i])
	}
	if p, ok := c.aliases[e.Terminal]; ok {
		e.Terminal = p
	}
	for i, line := range e.Next {
		e.Next[i] = c.rewriteCommand(line)
	}
	if e.Error != nil {
		e.Error.Hint = c.rewriteCommand(e.Error.Hint)
	}
	if e.Truncated != nil {
		e.Truncated.GetFull = c.rewriteCommand(e.Truncated.GetFull)
	}
}

// callerName is name as the caller addressed it: its path when it was reached
// through one, else name itself. Text that does not pass through emit or fail
// (and so through rewriteAliases) uses it.
func (c *Ctx) callerName(name string) string {
	if p, ok := c.aliases[name]; ok {
		return p
	}
	return name
}

// rewriteCommand replaces the terminal argument of every "pairmux <verb>
// <name>" command in a hint (a comma list counts) with its path. A command
// need not open the hint: one inside prose ("--done needs shell completion
// marks; use pairmux wait <name> --pattern RE") is followed just the same, and
// left with the leaf name it fails from where the caller stands. Anything else
// is left alone.
func (c *Ctx) rewriteCommand(line string) string {
	toks := strings.Split(line, " ")
	changed := false
	for k := 0; k < len(toks); k++ {
		if toks[k] != "pairmux" {
			continue
		}
		// Skip global flags to the verb, then its argument.
		i := k + 1
		for i < len(toks) && strings.HasPrefix(toks[i], "-") {
			i++
		}
		i++ // the verb
		if i >= len(toks) {
			break
		}
		parts := strings.Split(toks[i], ",")
		for n, p := range parts {
			if path, ok := c.aliases[p]; ok {
				parts[n] = path
				changed = true
			}
		}
		toks[i] = strings.Join(parts, ",")
		k = i
	}
	if !changed {
		return line
	}
	return strings.Join(toks, " ")
}

// cmdReport is the upward channel: it leaves a note on the caller's own
// terminal in the layer that owns it, where whoever created that terminal reads
// it in its next envelope or wakes on it with `wait <name> --note`. It is the
// only way a scoped agent addresses anything above its own layer, and all it
// can do there is talk about itself.
func (c *Ctx) cmdReport(args []string) int {
	const usageLine = reportUsage
	var file string
	seen := map[string]bool{}
	pos, err := parseFlags(args, flagSpec{vals: map[string]*string{"file": &file}, seen: seen})
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	if len(pos) == 0 && !seen["file"] {
		return c.usage(usageLine, `pairmux report "tests pass; ready for review"`)
	}
	owner, name := os.Getenv(OwnerSocketEnv), os.Getenv(NameEnv)
	if owner == "" || name == "" {
		return c.fail(output.CodeBadArgs,
			"report only works inside a pairmux terminal: there is no owner to report to here",
			`pairmux note <name> "..."   # from outside, address the terminal directly`)
	}
	c.Mux = c.layer(owner)
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	if seen["file"] {
		if len(pos) != 0 {
			return c.fail(output.CodeBadArgs, "give the report as arguments or with --file, not both",
				"pairmux report --file answer.md")
		}
		text, err := readMessage(file)
		if err != nil {
			return c.fail(output.CodeBadArgs, "read the report: "+err.Error(), "pairmux report --file answer.md")
		}
		text = strings.TrimSpace(text)
		switch {
		case text == "":
			return c.fail(output.CodeBadArgs, "the report is empty", "pairmux report --file answer.md")
		case len(text) > maxTellBytes:
			return c.fail(output.CodeBadArgs, fmt.Sprintf("the report is over %d bytes", maxTellBytes),
				"leave the detail in a file the owner can read, and report its path")
		}
		pos = []string{text}
	}
	c.reporting = true
	return c.cmdNote(append([]string{"--", name}, pos...))
}
