// Package state is the terminal registry: it composes the multiplexer client
// (tmux or the built-in server) and the on-disk journal into a single view of which terminals exist, where their
// state lives, and whether their panes are still alive. It owns naming rules
// (validation, auto-naming) and the base state directory resolution.
package state

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/rundir"
)

// ErrNotFound is returned by Resolve when neither a managed pane nor a state
// directory exists for the requested name.
var ErrNotFound = errors.New("state: terminal not found")

// ErrInvalidName is returned before a tmux or filesystem lookup when a caller
// asks Resolve for a name outside pairmux's terminal-name grammar.
var ErrInvalidName = errors.New("state: invalid terminal name")

// Terminal is the composed view of one pairmux terminal.
type Terminal struct {
	Name   string
	PaneID string
	Mode   core.Mode
	Dir    string
	Alive  bool
	Meta   core.Meta
	// Pid and Cols x Rows are the pane's program and size as the multiplexer
	// listed them; 0 when there is no pane or the multiplexer does not say.
	Pid, Cols, Rows int
	// Held: the pane's output is still held (mux.PaneInfo.Held).
	Held bool
}

// nameRe is the permitted terminal-name shape: a lowercase alphanumeric first
// character then up to 31 more of lowercase alphanumerics, underscore or dash.
var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// autoNameRe matches an auto-generated name ("t" followed by a positive number)
// so NextAutoName can find the current maximum.
var autoNameRe = regexp.MustCompile(`^t([0-9]+)$`)

// BaseDir resolves the state root: $PAIRMUX_STATE_DIR, else
// $XDG_STATE_HOME/pairmux, else ~/.local/state/pairmux. SocketDir derives the
// effective per-socket namespace below this root.
func BaseDir() string {
	if d := os.Getenv("PAIRMUX_STATE_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "pairmux")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "state", "pairmux")
	}
	return filepath.Join(".local", "state", "pairmux")
}

// SocketDir returns the effective state namespace for socket below root.
//
// A tmux endpoint is not just its -L name: TMUX_TMPDIR and uid select the
// socket directory too. Hashing SocketIdentity under an invalid-terminal-name
// directory prevents traversal/length problems and isolates equal -L names in
// different tmux roots. ListAt and ResolveAt retain a conservative,
// non-migrating lookup fallback for the historical conventional default
// endpoint only; existing live terminals keep reading and writing their legacy
// journals, but files are never moved implicitly.
func SocketDir(root, socket string) string {
	return EndpointDir(root, os.Getenv("TMUX_TMPDIR"), os.Getuid(), socket)
}

// SocketDirFor is SocketDir for a specific backend. The built-in server's
// endpoints get namespaces of their own, keyed by its runtime directory: an
// endpoint name means a different server under each backend, and sharing one
// namespace would show a live tmux terminal as a dead built-in one (or the
// reverse) and let `new` archive its journal.
func SocketDirFor(root, backend, socket string) string {
	if backend == mux.BackendBuiltin {
		return identityDir(root, rundir.Identity(normalizedSocket(socket)))
	}
	return SocketDir(root, socket)
}

// BuiltinEndpointDir is SocketDirFor(root, builtin, socket) with the runtime
// root explicit, like EndpointDir is for tmux.
func BuiltinEndpointDir(root, runtimeRoot, socket string) string {
	return identityDir(root, rundir.IdentityUnder(runtimeRoot, normalizedSocket(socket)))
}

func identityDir(root, identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return filepath.Join(root, ".sockets", fmt.Sprintf("%x", sum[:]))
}

// EndpointDir is SocketDir with every endpoint input explicit. It is the
// stable helper for code that locates another process's namespace rather than
// the current environment's namespace.
func EndpointDir(root, tmuxTmpDir string, uid int, socket string) string {
	sum := sha256.Sum256([]byte(EndpointIdentity(tmuxTmpDir, uid, socket)))
	return filepath.Join(root, ".sockets", fmt.Sprintf("%x", sum[:]))
}

// SocketIdentity returns the stable identity of the tmux endpoint targeted by
// -L socket in the current environment. TMUX_TMPDIR's real/absolute path is
// used when possible so /tmp and /private/tmp aliases do not split state.
func SocketIdentity(socket string) string {
	return EndpointIdentity(os.Getenv("TMUX_TMPDIR"), os.Getuid(), socket)
}

// EndpointIdentity is SocketIdentity with every endpoint input explicit.
func EndpointIdentity(tmuxTmpDir string, uid int, socket string) string {
	return filepath.Join(canonicalTmuxRoot(tmuxTmpDir), "tmux-"+strconv.Itoa(uid), normalizedSocket(socket))
}

// Dir is the state directory for a single default-socket terminal. New code
// that already has a tmux client should use ResolveAt/ListAt with BaseDir. It
// intentionally denotes the historical default layout for compatibility.
func Dir(name string) string { return filepath.Join(BaseDir(), name) }

// ValidName reports whether name is a legal terminal name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// NextAutoName returns the next "t<N>" name that does not collide with any
// existing auto name: one past the current maximum (it does not fill gaps).
func NextAutoName(existing []string) string {
	max := 0
	for _, n := range existing {
		if m := autoNameRe.FindStringSubmatch(n); m != nil {
			if v, err := strconv.Atoi(m[1]); err == nil && v > max {
				max = v
			}
		}
	}
	return "t" + strconv.Itoa(max+1)
}

// IsNoServer reports whether err is tmux's "no running server" condition, which
// pairmux treats as "zero managed panes" rather than a failure (a fresh machine
// has no server until the first `new`).
func IsNoServer(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "no server running") {
		return true
	}
	// tmux reports a missing or stale socket as "error connecting". Do not
	// collapse every connection error into an empty server: permission and
	// path-length failures need to reach the CLI with their recovery hint.
	return strings.Contains(s, "error connecting") &&
		(strings.Contains(s, "no such file or directory") || strings.Contains(s, "connection refused"))
}

// paneLister is the slice of mux.Mux that state needs; declaring it locally
// keeps List/Resolve unit-testable with a fake.
type paneLister interface {
	ListManaged() ([]mux.PaneInfo, error)
}

// managedPanes lists managed panes, mapping tmux's no-server condition to an
// empty slice so callers on a fresh machine still succeed.
func managedPanes(c paneLister) ([]mux.PaneInfo, error) {
	panes, err := c.ListManaged()
	if err != nil {
		if IsNoServer(err) {
			return nil, nil
		}
		return nil, err
	}
	return panes, nil
}

// Resolve returns the composed view of one terminal in c's socket namespace.
// It errors with ErrNotFound when neither a managed pane nor compatible state
// directory exists for name.
func Resolve(c mux.Mux, name string) (*Terminal, error) {
	return ResolveAt(c, BaseDir(), name)
}

// ResolveAt is Resolve rooted at root. root is the un-namespaced state root;
// the client's backend and socket select the effective namespace.
func ResolveAt(c mux.Mux, root, name string) (*Terminal, error) {
	return resolveAtFor(c, root, c.Backend(), c.SocketName(), name)
}

func resolve(c paneLister, name string) (*Terminal, error) {
	return resolveAt(c, BaseDir(), core.DefaultSocket, name)
}

func resolveAt(c paneLister, root, socket, name string) (*Terminal, error) {
	return resolveAtFor(c, root, mux.BackendTmux, socket, name)
}

func resolveAtFor(c paneLister, root, backend, socket, name string) (*Terminal, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	panes, err := managedPanes(c)
	if err != nil {
		return nil, err
	}
	var pane *mux.PaneInfo
	for i := range panes {
		if panes[i].Name == name {
			pane = &panes[i]
			break
		}
	}

	dir, dirExists := stateDirForName(root, backend, socket, name)
	if pane == nil && !dirExists {
		return nil, ErrNotFound
	}

	t := &Terminal{Name: name, Dir: dir}
	// meta.json is best effort: a pane may exist a moment before its meta is
	// written, and a resolve should still succeed.
	if meta, err := readMeta(dir); err == nil {
		t.Meta = meta
		t.Mode = meta.Mode
		t.PaneID = meta.PaneID
	}
	if pane != nil {
		t.PaneID = pane.PaneID
		t.Alive = !pane.Dead
		t.Pid, t.Cols, t.Rows = pane.Pid, pane.Cols, pane.Rows
		t.Held = pane.Held
	}
	return t, nil
}

// List returns the union of managed panes and compatible state directories in
// c's socket namespace. A directory with no live pane appears with Alive=false.
func List(c mux.Mux) ([]Terminal, error) { return ListAt(c, BaseDir()) }

// ListAt is List rooted at root. root is the un-namespaced state root; the
// client's backend and socket select the effective namespace.
func ListAt(c mux.Mux, root string) ([]Terminal, error) {
	return listAtFor(c, root, c.Backend(), c.SocketName())
}

func list(c paneLister) ([]Terminal, error) {
	return listAt(c, BaseDir(), core.DefaultSocket)
}

func listAt(c paneLister, root, socket string) ([]Terminal, error) {
	return listAtFor(c, root, mux.BackendTmux, socket)
}

func listAtFor(c paneLister, root, backend, socket string) ([]Terminal, error) {
	panes, err := managedPanes(c)
	if err != nil {
		return nil, err
	}

	byName := make(map[string]*Terminal)
	order := []string{}
	add := func(name string) *Terminal {
		if t, ok := byName[name]; ok {
			return t
		}
		dir, _ := stateDirForName(root, backend, socket, name)
		t := &Terminal{Name: name, Dir: dir}
		if meta, err := readMeta(t.Dir); err == nil {
			t.Meta = meta
			t.Mode = meta.Mode
			t.PaneID = meta.PaneID
		}
		byName[name] = t
		order = append(order, name)
		return t
	}

	for i := range panes {
		if !ValidName(panes[i].Name) {
			continue
		}
		t := add(panes[i].Name)
		t.PaneID = panes[i].PaneID
		t.Alive = !panes[i].Dead
		t.Pid, t.Cols, t.Rows = panes[i].Pid, panes[i].Cols, panes[i].Rows
		t.Held = panes[i].Held
	}

	// Directories that carry a meta.json but have no live pane are dead
	// terminals whose journals are retained; include them (Alive stays false).
	for _, name := range stateDirsAt(SocketDirFor(root, backend, socket), socket) {
		add(name)
	}
	// Existing releases stored the conventional default endpoint directly in
	// root. Keep that state readable, but never move it automatically. Legacy
	// custom-socket metadata lacks TMUX_TMPDIR/uid and therefore cannot be
	// attributed to an endpoint safely; it is deliberately not claimed.
	if backend == mux.BackendTmux && usesLegacyDefaultFallback(socket) {
		for _, name := range stateDirsAt(root, socket) {
			add(name)
		}
	}

	sort.Strings(order)
	out := make([]Terminal, 0, len(order))
	for _, name := range order {
		out = append(out, *byName[name])
	}
	return out, nil
}

// stateDirsAt returns the names of terminal directories under base that belong
// to socket: entries that are directories, pass ValidName, and contain a
// meta.json (which excludes the shim dirs and archived "<name>.prev"
// directories).
func stateDirsAt(base, socket string) []string {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if !ValidName(name) {
			continue
		}
		meta, err := readMeta(filepath.Join(base, name))
		if err != nil || !MetaMatchesSocket(meta, socket) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// MetaMatchesSocket reports whether metadata belongs to socket. Empty socket
// metadata is accepted only for the default socket for compatibility with the
// earliest state files, before Meta.Socket was populated.
func MetaMatchesSocket(meta core.Meta, socket string) bool {
	want := normalizedSocket(socket)
	if meta.Socket == "" {
		return want == core.DefaultSocket
	}
	return normalizedSocket(meta.Socket) == want
}

func normalizedSocket(socket string) string {
	if socket == "" {
		return core.DefaultSocket
	}
	return socket
}

func canonicalTmuxRoot(root string) string {
	if root == "" {
		root = "/tmp"
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	root = filepath.Clean(root)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	return root
}

func effectiveTmuxRoot() string { return canonicalTmuxRoot(os.Getenv("TMUX_TMPDIR")) }

func usesLegacyDefaultFallback(socket string) bool {
	if normalizedSocket(socket) != core.DefaultSocket {
		return false
	}
	legacyRoot := "/tmp"
	if real, err := filepath.EvalSymlinks(legacyRoot); err == nil {
		legacyRoot = real
	}
	return effectiveTmuxRoot() == filepath.Clean(legacyRoot)
}

// stateDirForName returns the canonical directory, or the conventional
// default endpoint's legacy directory. A canonical directory with an explicit
// foreign-socket meta.json is not claimed.
func stateDirForName(root, backend, socket, name string) (string, bool) {
	canonical := filepath.Join(SocketDirFor(root, backend, socket), name)
	if meta, err := readMeta(canonical); err == nil {
		if MetaMatchesSocket(meta, socket) {
			return canonical, true
		}
		return canonical, false
	}
	if isDir(canonical) {
		return canonical, true // creation may be between mkdir and meta.json
	}

	if backend == mux.BackendTmux && usesLegacyDefaultFallback(socket) {
		legacy := filepath.Join(root, name)
		if meta, err := readMeta(legacy); err == nil && MetaMatchesSocket(meta, socket) {
			return legacy, true
		}
	}
	return canonical, false
}

// readMeta reads meta.json without creating the directory (unlike journal.Open).
func readMeta(dir string) (core.Meta, error) {
	j := &journal.Journal{Dir: dir}
	return j.ReadMeta()
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// maxSocketName is mux.ValidSocketName's length ceiling, restated here because
// ChildSocket has to fit inside it rather than just be rejected by it.
const maxSocketName = 64

// ChildSocket names the tmux endpoint a terminal's own nested pairmux should
// use, derived from the endpoint that owns it and the terminal's name.
//
// Nesting is what an agent that drives other agents needs and what a single
// endpoint cannot give it. Everything pairmux scopes — the tmux session, the
// state directory, the name grammar, the write locks — is already keyed by
// socket (see EndpointDir), so handing a pane its own socket separates a whole
// layer with no new concept: names cannot collide across layers, `ls` at one
// layer lists that layer, and killing a parent cannot reach into a child's
// registry by accident. Without it every layer creates windows in the one
// session, where the second `build` terminal anyone opens collides with the
// first.
//
// The readable form is parent-name, which is also how a human reads the
// hierarchy back off `ls`. Only when that would exceed what tmux accepts does
// it fall back to a truncated form plus a digest of the full name, which stays
// unique and stays stable across invocations.
func ChildSocket(parent, name string) string {
	if parent == "" {
		parent = core.DefaultSocket
	}
	return fitSocket(parent + "-" + name)
}

func fitSocket(full string) string {
	if len(full) <= maxSocketName && mux.ValidSocketName(full) {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	suffix := fmt.Sprintf("-%x", sum[:4])
	head := full
	if n := maxSocketName - len(suffix); n < len(head) {
		head = head[:n]
	}
	return head + suffix
}

// maxLayerDepth bounds every walk down the layer tree. Endpoint names strictly
// lengthen with depth (ChildSocket), so a cycle is not reachable; the cap is
// there so a corrupted state tree cannot turn a walk into a runaway.
const maxLayerDepth = 16

// LayerNames returns the names of terminals that have ever been created on an
// endpoint and still have retained state there, live or dead. It reads the
// filesystem only — no multiplexer call — which is what lets IsDescendantLayer
// run on every invocation of a scoped process at the cost of a few ReadDirs.
//
// The names of the layers opened without a terminal (NamedLayers) are among
// them: what is below one of those is below this endpoint too.
func LayerNames(root, backend, socket string) []string {
	names := stateDirsAt(SocketDirFor(root, backend, socket), socket)
	for _, name := range NamedLayers(root, backend, socket) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// namedLayersDir holds one empty file per named layer of an endpoint. The dot
// keeps it from ever being a terminal's directory (ValidName).
const namedLayersDir = ".layers"

// NameLayer records name as a layer of socket that no terminal drives: an MCP
// client that runs outside pairmux has no terminal of its own, and this is what
// lets paths and listings find its layer. A name is a terminal's or a layer's,
// never both (ErrLayerTaken; `new` refuses the other way round).
func NameLayer(root, backend, socket, name string) error {
	if !ValidName(name) {
		return fmt.Errorf("state: invalid layer name %q", name)
	}
	dir := filepath.Join(SocketDirFor(root, backend, socket), namedLayersDir)
	if IsNamedLayer(root, backend, socket, name) {
		return nil
	}
	// The reservation `new` holds while it creates a terminal: the name cannot
	// become both. Another client naming the same layer holds it only briefly.
	release, err := AcquireNameReservation(SocketDirFor(root, backend, socket), name)
	for deadline := time.Now().Add(5 * time.Second); errors.Is(err, ErrNameReserved) && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		release, err = AcquireNameReservation(SocketDirFor(root, backend, socket), name)
	}
	if err != nil {
		return fmt.Errorf("state: name layer %q: %w", name, err)
	}
	defer release()
	if Known(root, backend, socket, name) {
		return fmt.Errorf("%w: %q", ErrLayerTaken, name)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("state: name layer: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("state: name layer: %w", err)
	}
	return f.Close()
}

// ErrLayerTaken is a layer name that a terminal of the same endpoint has: a path
// through it would mean two layers.
var ErrLayerTaken = errors.New("a terminal has this name")

// ForgetLayer undoes NameLayer. The layer's own state is the caller's business.
func ForgetLayer(root, backend, socket, name string) error {
	return os.Remove(namedLayerFile(root, backend, socket, name))
}

func namedLayerFile(root, backend, socket, name string) string {
	return filepath.Join(SocketDirFor(root, backend, socket), namedLayersDir, name)
}

// IsNamedLayer reports whether name is a layer of socket that no terminal drives.
func IsNamedLayer(root, backend, socket, name string) bool {
	if !ValidName(name) {
		return false
	}
	fi, err := os.Stat(namedLayerFile(root, backend, socket, name))
	return err == nil && !fi.IsDir()
}

// LayerSocket is the endpoint a path through name leads to from socket: the
// named layer, or else what the terminal of that name drives or would drive.
func LayerSocket(root, backend, socket, name string) string {
	if IsNamedLayer(root, backend, socket, name) {
		return NamedLayerSocket(socket, name)
	}
	return ChildSocket(socket, name)
}

// NamedLayerSocket is a named layer's endpoint. Terminal names have no dot, so
// it is never one that ChildSocket makes: ChildSocket joins with "-", which
// names may contain, and "data" below a terminal "team" shares an endpoint with
// what a terminal "team-data" drives. Clients that were promised a layer of
// their own must not meet that way.
func NamedLayerSocket(parent, name string) string {
	return fitSocket(normalizedSocket(parent) + "." + name + ".layer")
}

// A LayerRef is a name on an endpoint.
type LayerRef struct{ Socket, Name string }

// JoinedTwins returns the other terminals, live or dead, whose layer has the
// same endpoint as that of the terminal name on socket, because ChildSocket
// joins them to the same text: "q" below "p", and "p-q" beside it.
func JoinedTwins(root, backend, socket, name string) []LayerRef {
	socket = normalizedSocket(socket)
	full := socket + "-" + name
	var twins []LayerRef
	for i := range len(full) {
		if full[i] != '-' || i == len(socket) {
			continue
		}
		at, other := full[:i], full[i+1:]
		if ValidName(other) && mux.ValidSocketName(at) && Known(root, backend, at, other) {
			twins = append(twins, LayerRef{at, other})
		}
	}
	return twins
}

// NamedLayers returns the names NameLayer recorded on an endpoint, sorted. The
// layers need not be running, or ever have held a terminal.
func NamedLayers(root, backend, socket string) []string {
	entries, err := os.ReadDir(filepath.Join(SocketDirFor(root, backend, socket), namedLayersDir))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && ValidName(e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names
}

// IsDescendantLayer reports whether target is ancestor itself or an endpoint
// below it: the layer of one of ancestor's terminals, of one of theirs, and so
// on. Lineage is structural — LayerSocket(layer, name) for every terminal a
// layer has had — so it needs no parent pointers on disk and cannot be forged by
// writing one. A layer that has never had a terminal is still recognised one
// level down, so a coordinator may create the first terminal in a worker's
// layer before the worker has.
func IsDescendantLayer(root, backend, ancestor, target string) bool {
	ancestor, target = normalizedSocket(ancestor), normalizedSocket(target)
	if ancestor == target {
		return true
	}
	frontier := []string{ancestor}
	for depth := 0; depth < maxLayerDepth && len(frontier) > 0; depth++ {
		var next []string
		for _, layer := range frontier {
			for _, name := range LayerNames(root, backend, layer) {
				child := LayerSocket(root, backend, layer, name)
				if child == target {
					return true
				}
				if isDir(SocketDirFor(root, backend, child)) {
					next = append(next, child)
				}
			}
		}
		frontier = next
	}
	return false
}
