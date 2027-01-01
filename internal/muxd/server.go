// Package muxd is pairmux's built-in terminal multiplexer: a small background
// server that owns pseudo terminals (package pty) on behalf of pairmux
// commands, the way a tmux server owns panes. It exists so pairmux works with
// no tmux installed and on native Windows, where tmux does not run.
//
// One server serves one endpoint name (the same name tmux -L would take). It
// is started on demand by the first command that needs it, detaches from that
// command's session, and exits on its own once it has had no terminals and no
// clients for a while. Commands talk to it over a Unix domain socket in a
// private per-user directory (package rundir) — available on Windows 10 1803+
// as well — one request per connection, except for a human's attach, which
// turns its connection into a duplex stream of terminal bytes.
//
// What the server keeps per terminal is exactly what pairmux needed from tmux:
// the program's raw output appended to the terminal's journal from the very
// first byte (so no start gate is needed), a virtual screen (package vt) for
// peek --screen and for redrawing a newly attached human, an input queue for
// agent and human keystrokes, and the @pairmux_name option.
package muxd

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/flock"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/pty"
	"github.com/treeleaves30760/pairmux/internal/rundir"
	"github.com/treeleaves30760/pairmux/internal/version"
	"github.com/treeleaves30760/pairmux/internal/vt"
)

const (
	// DefaultCols and DefaultRows match the size pairmux gives its tmux
	// session: wide enough that ordinary command output does not wrap.
	DefaultCols = 220
	DefaultRows = 50

	// historyLimit bounds each screen's scrollback. The journal keeps
	// everything; this only serves capture with history.
	historyLimit = 10000

	// idleExit is how long a server with no terminals and no connections
	// lingers before exiting, so a create that follows an EnsureSession, or a
	// quick kill-then-new, finds it still there.
	idleExit = 30 * time.Second

	// inputQueueBytes bounds keystrokes queued for a program that is not
	// reading its input; past it, sends fail instead of growing without limit.
	inputQueueBytes = 8 << 20

	// clientBacklog bounds output queued for one attached human. A terminal
	// that cannot keep up has its backlog replaced by one redraw of the
	// current screen, the way tmux treats a slow client.
	clientBacklog = 4 << 20

	// killWait bounds how long kill waits for a terminal's output to drain
	// into its journal and its files to close.
	killWait = 5 * time.Second

	// drainConnsWait bounds how long an exiting server waits for requests
	// already accepted to be answered.
	drainConnsWait = time.Second

	// lockWait bounds how long a starting server waits for a previous one,
	// still draining its terminals, to release the endpoint.
	lockWait = 15 * time.Second

	// errShuttingDown is the reply of a server that has begun to exit; clients
	// treat it like no server at all.
	errShuttingDown = "server is shutting down"

	// BuiltinPaneEnv is set in every built-in pane to "<socket>/<pane id>", so
	// an attach issued from inside a pane can refuse to attach to itself.
	BuiltinPaneEnv = "PAIRMUX_BUILTIN_PANE"
)

// Server is one running endpoint.
type Server struct {
	socket string
	ln     net.Listener

	mu         sync.Mutex
	panes      map[string]*pane
	nextID     int
	conns      int
	lastActive time.Time
	closing    bool
	// dying holds the Killed channel of each terminal kill-window has killed:
	// the server must not exit before their escalation has run (see
	// finishShutdown). Pruned as they close.
	dying []<-chan struct{}

	done    chan struct{} // closed when shutdown begins
	stopped chan struct{} // closed when shutdown has finished
}

// pane is one terminal. Its screen, journal and clients are guarded by mu;
// output is processed in arrival order under mu so the journal, the screen
// and every attached client see the same byte stream.
type pane struct {
	srv   *Server
	id    string
	name  string
	order int
	argv0 string
	pty   pty.Pty
	pid   int

	mu      sync.Mutex
	scr     *vt.Screen
	journal *os.File
	jerr    bool // a journal write already failed (logged once)
	// timing keeps raw.timing beside the journal: when each chunk was
	// written, which raw.log itself does not say (see journal.TimingRecorder).
	timing      *journal.TimingRecorder
	timingArmed bool // a Flush of timing is scheduled (see output)
	dead        bool // finish has run: no new clients, no resizes
	opts        map[string]string
	clients     map[*client]struct{}
	cols        int
	rows        int
	// homeCols x homeRows is the size the pane returns to when its last
	// human detaches: the size it was created with (new --size), else the
	// default.
	homeCols int
	homeRows int
	// exited: the program has ended (its output may still be draining).
	// The pane is listed as dead from then on, and its exit record, when it
	// keeps one, is already written: a reader never sees a dead pane whose
	// end is not yet recorded. killing: the pane is being killed by request
	// (kill-window, kill-server) while its program still runs, which is not
	// an end worth recording.
	exited  bool
	killing bool
	// recorded is closed once watchExit has written the exit record (or
	// decided not to) and set exited. A pane leaves the server's list only
	// after it (see finish, kill), so no reply says a terminal is gone
	// before its end is on disk.
	recorded chan struct{}

	// readAny: some output has been processed. held: the program's output
	// is not processed until hold is closed (new-window-held; see
	// readHeld).
	readAny bool
	held    bool
	hold    chan struct{}
	// unstall is closed when the pane is killed or the server shuts down:
	// from then on output is queued for stream clients without waiting for
	// room (see waitRoom).
	unstall     chan struct{}
	unstallOnce sync.Once

	// A fit (see fit.go): the TUI's preview size, held while nobody is
	// attached and only for as long as its lease is renewed.
	fitted   bool
	baseCols int // the size before the fit, restored when it ends
	baseRows int
	fitTimer *time.Timer
	fitGen   int

	inMu    sync.Mutex
	inCond  *sync.Cond
	inQueue [][]byte
	inBytes int

	gone chan struct{} // closed once output is drained and files are closed
}

// Serve runs the server for socket until it is told to stop or goes idle. It
// returns nil when another server already owns the endpoint.
func Serve(socket string) error {
	if socket == "" {
		socket = core.DefaultSocket
	}
	if !mux.ValidSocketName(socket) {
		return fmt.Errorf("muxd: invalid socket name %q", socket)
	}
	dir, err := rundir.Ensure()
	if err != nil {
		return err
	}
	base, err := rundir.FileBase(socket)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, base+".sock")

	// One server per endpoint: the lock is held for the server's lifetime and
	// vanishes with it, so a crashed server never blocks its successor and two
	// racing starters cannot both listen.
	lockPath := filepath.Join(dir, base+".lock")
	lockFile, err := acquireEndpointLock(lockPath, socket)
	if err != nil || lockFile == nil {
		return err // nil: another server owns the endpoint
	}
	defer lockFile.Close()
	logPath := filepath.Join(dir, base+".log")
	keepLog := false
	if stdioIsLog {
		if err := rotateLog(logPath, os.Stderr); err != nil {
			keepLog = true // it may still contain the only copy of the crash
			log.Printf("muxd: warning: could not preserve previous server log: %v", err)
		}
	}
	_ = os.Remove(path) // a stale socket from a server that died
	ln, err := listenSocket(path)
	if err != nil {
		return fmt.Errorf("muxd: listen %s: %w", path, err)
	}

	s := &Server{
		socket:     socket,
		ln:         ln,
		panes:      map[string]*pane{},
		lastActive: time.Now(),
		done:       make(chan struct{}),
		stopped:    make(chan struct{}),
	}
	stopSignals := s.handleSignals()
	defer stopSignals()
	go s.idleLoop()
	log.Printf("pairmux built-in multiplexer %s serving %q on %s (pid %d)", version.Version, socket, path, os.Getpid())
	s.acceptLoop()
	// However the loop ended, every terminal is killed and drained before the
	// process may exit; shutdown is idempotent and waits for a concurrent one.
	s.shutdown()
	s.drainConns()
	_ = os.Remove(path)
	// A clean exit normally removes the log, so endpoints that come and go —
	// nested layers, doctor probes, tests — do not accumulate files. A previous
	// crash log (.log.1) survives clean restarts. The lock
	// file is removed while still held; acquireEndpointLock re-checks that the
	// path still names the file it locked, so this cannot admit two servers.
	//
	// Except on Windows, where a delete fails while another process has the
	// file open: the lock when a client is probing it (endpointLocked) or a
	// successor is opening it, the log when a successor's spawn has opened it,
	// possibly the socket while a client connects. The deletes are not retried
	// here (a successor may keep the file open for its whole life); the file
	// stays, unlocked or unused. That is harmless: the next server takes the
	// lock file over, removes a stale socket before it listens and rotates
	// the log, and clients read a socket nobody listens on as no server. A
	// KillServer that stopped this server removes what is left (waitGone);
	// after an idle exit it stays until the endpoint's next server exits.
	if stdioIsLog {
		releaseLog()
	}
	if !keepLog {
		_ = os.Remove(logPath)
	}
	_ = removeHeldLock(lockFile, lockPath) // see above: may fail on Windows
	return nil
}

// acquireEndpointLock opens and locks lockPath, waiting for a server that is
// still shutting down (draining its terminals) to hand the endpoint over —
// so a create that races a kill-server gets a fresh server instead of none —
// and yielding at once to a healthy one (nil file, nil error).
//
// A lock file can be unlinked by its exiting owner (see Serve). Holding a lock
// on an unlinked file proves nothing, so after locking, the path must still
// name the same file; otherwise the attempt starts over on the new one.
func acquireEndpointLock(lockPath, socket string) (*os.File, error) {
	deadline := time.Now().Add(lockWait)
	for {
		f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, fmt.Errorf("muxd: open lock: %w", err)
		}
		err = flock.TryLock(f, true)
		if err == nil {
			held, serr := f.Stat()
			now, perr := os.Stat(lockPath)
			if serr == nil && perr == nil && os.SameFile(held, now) {
				return f, nil
			}
			f.Close() // locked a file its owner already unlinked
			continue
		}
		f.Close()
		if !errors.Is(err, flock.ErrWouldBlock) {
			return nil, fmt.Errorf("muxd: lock: %w", err)
		}
		if Running(socket) || !time.Now().Before(deadline) {
			return nil, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			s.mu.Lock()
			closing := s.closing
			s.mu.Unlock()
			if closing {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			log.Printf("accept: %v", err)
			return
		}
		s.mu.Lock()
		s.conns++
		s.lastActive = time.Now()
		s.mu.Unlock()
		go func() {
			defer func() {
				s.mu.Lock()
				s.conns--
				s.lastActive = time.Now()
				s.mu.Unlock()
			}()
			s.handleConn(conn)
		}()
	}
}

// drainConns gives requests accepted before the listener closed a moment to
// be answered (a draining server answers "shutting down", which clients read
// as no server), so a client polling across the server's exit sees an answer
// it understands rather than a connection cut mid-reply.
func (s *Server) drainConns() {
	deadline := time.Now().Add(drainConnsWait)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := s.conns
		s.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *Server) idleLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		}
		if s.shutdownIfIdle() {
			return
		}
	}
}

// shutdownIfIdle shuts the server down when it has had no terminals and no
// connections for idleExit. The decision and the closing flag are taken under
// one lock, so a connection that arrives meanwhile either counts against it or
// is refused as shutting down — never accepted into a server that then exits.
func (s *Server) shutdownIfIdle() bool {
	s.mu.Lock()
	if s.closing || len(s.panes) != 0 || s.conns != 0 || time.Since(s.lastActive) <= idleExit {
		s.mu.Unlock()
		return false
	}
	s.closing = true
	dying := s.dying
	s.mu.Unlock()
	log.Printf("idle for %s with no terminals; exiting", idleExit)
	s.finishShutdown(nil, dying)
	return true
}

// shutdown stops accepting, kills every terminal and waits for each to drain.
// Concurrent callers all return once the first has finished.
func (s *Server) shutdown() {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		<-s.stopped
		return
	}
	s.closing = true
	panes := make([]*pane, 0, len(s.panes))
	for _, p := range s.panes {
		panes = append(panes, p)
	}
	s.panes = map[string]*pane{}
	dying := s.dying
	s.mu.Unlock()
	s.finishShutdown(panes, dying)
}

// finishShutdown kills every terminal and waits until each is drained and its
// kill has run its course: a program may exit at the hang-up while a member
// of its process group that ignores SIGHUP lives on until the SIGKILL that
// follows killGrace later. That SIGKILL is sent by this process, so it must
// not exit first. Each wait is bounded by killWait, so a process that cannot
// be ended does not keep the server (or KillServer's caller) waiting longer.
func (s *Server) finishShutdown(panes []*pane, dying []<-chan struct{}) {
	close(s.done)
	_ = s.ln.Close()
	for _, p := range panes {
		p.markKilling()
		p.stopBackpressure()
		_ = p.pty.Kill()
		dying = append(dying, p.pty.Killed())
	}
	deadline := time.After(killWait)
	for _, p := range panes {
		select {
		case <-p.gone:
		case <-deadline:
		}
	}
	for _, k := range dying {
		select {
		case <-k:
		case <-deadline:
		}
	}
	close(s.stopped)
}

func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	var req request
	if err := readMsg(conn, &req); err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if req.Op == "attach" || req.Op == opAttachIgnoreSize || req.Op == opAttachStream {
		s.attach(conn, req)
		return
	}
	resp := s.handle(req)
	resp.Proto = protoVersion
	_ = writeMsg(conn, resp)
	if req.Op == "kill-server" && resp.OK {
		go s.shutdown()
	}
}

func fail(format string, args ...any) response {
	return response{Error: fmt.Sprintf(format, args...)}
}

func (s *Server) lookup(id string) (*pane, response, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.panes[id]; ok {
		return p, response{}, true
	}
	return nil, fail("can't find pane: %s", id), false
}

func (s *Server) handle(req request) response {
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing {
		// Including ping: a client must not mistake a draining server for a
		// usable one. It spawns a successor, which waits for this one's lock.
		return fail(errShuttingDown)
	}
	switch req.Op {
	case "ping":
		return response{OK: true, Version: version.Version, Pid: os.Getpid()}
	case "kill-server":
		return response{OK: true}
	case opServerEnv:
		return response{OK: true, Text: os.Getenv(req.Name)}
	case "new-window":
		return s.newWindow(req, false)
	case opNewWindowHeld:
		return s.newWindow(req, true)
	case "list":
		return s.list()
	case "select-window":
		for _, pi := range s.list().Panes {
			if pi.Window == req.Name {
				return response{OK: true}
			}
		}
		return fail("can't find window: %s", req.Name)
	}

	p, r, ok := s.lookup(req.Pane)
	if !ok {
		return r
	}
	switch req.Op {
	case "pipe":
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.journal != nil {
			return response{OK: true} // -o: already piped
		}
		f, err := openJournal(req.Journal)
		if err != nil {
			return fail("%v", err)
		}
		p.journal = f
		p.timing = openTiming(f, p.cols, p.rows)
		return response{OK: true}
	case "send-text":
		if err := p.enqueue(literalInput(req.Text, runtime.GOOS)); err != nil {
			return fail("%v", err)
		}
		return response{OK: true}
	case "send-keys":
		p.mu.Lock()
		app := p.scr.Modes().AppCursor
		p.mu.Unlock()
		var b []byte
		for _, k := range req.Keys {
			kb, err := keyBytes(k, app)
			if err != nil {
				return fail("%v", err)
			}
			b = append(b, kb...)
		}
		if err := p.enqueue(b); err != nil {
			return fail("%v", err)
		}
		return response{OK: true}
	case opSendBytes:
		return p.sendBytes(req)
	case opSendPaste:
		return p.sendPaste(req)
	case "capture":
		p.mu.Lock()
		text := p.scr.Capture(req.History)
		p.mu.Unlock()
		return response{OK: true, Text: text}
	case "set-option":
		p.mu.Lock()
		p.opts[req.Opt] = req.Val
		p.mu.Unlock()
		return response{OK: true}
	case "kill-window":
		s.kill(p)
		return response{OK: true}
	case "pane-tty":
		return response{OK: true, Text: p.pty.TTY()}
	case "audience":
		p.mu.Lock()
		n := len(p.clients)
		p.mu.Unlock()
		return response{OK: true, Attached: n, Active: n > 0}
	case "screen":
		return p.screenInfo()
	case "fit":
		return p.fit(req.Cols, req.Rows, req.LeaseMS)
	case "unfit":
		p.mu.Lock()
		p.unfitLocked()
		p.mu.Unlock()
		return response{OK: true}
	}
	return fail(errUnknownOp+" %q", req.Op)
}

// openTiming starts the raw.timing sidecar of a journal just opened, with the
// pane's size as its first record. Best effort: nil when it cannot be kept.
func openTiming(f *os.File, cols, rows int) *journal.TimingRecorder {
	if f == nil {
		return nil
	}
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	t := journal.OpenTimingRecorder(filepath.Dir(f.Name()), fi.Size())
	t.Resize(cols, rows, time.Now())
	return t
}

func openJournal(path string) (*os.File, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open journal: %w", err)
	}
	return f, nil
}

// newWindow starts a terminal. With hold, its output is not read until the
// first sizing client attaches or the program exits (see releaseHoldLocked).
func (s *Server) newWindow(req request, hold bool) response {
	if len(req.Argv) == 0 {
		return fail("new-window: no command")
	}
	cols, rows := req.Cols, req.Rows
	if cols <= 0 || rows <= 0 {
		cols, rows = DefaultCols, DefaultRows
	}
	journal, err := openJournal(req.Journal)
	if err != nil {
		return fail("%v", err)
	}

	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		if journal != nil {
			journal.Close()
		}
		return fail(errShuttingDown)
	}
	id := "%" + strconv.Itoa(s.nextID)
	order := s.nextID
	s.nextID++
	s.mu.Unlock()

	// Always allocate a non-nil slice so an empty bare environment stays empty
	// rather than falling back to the server's environment in exec.Cmd.
	env := make([]string, len(req.Env), len(req.Env)+1)
	copy(env, req.Env)
	if !req.Bare {
		env = append(env, BuiltinPaneEnv+"="+s.socket+"/"+id)
	}
	t, err := pty.Start(pty.Options{Argv: req.Argv, Dir: req.Dir, Env: env, Cols: cols, Rows: rows})
	if err != nil {
		if journal != nil {
			journal.Close()
		}
		return fail("%v", err)
	}
	p := &pane{
		srv:      s,
		id:       id,
		name:     req.Name,
		order:    order,
		argv0:    strings.TrimSuffix(filepath.Base(req.Argv[0]), ".exe"),
		pty:      t,
		pid:      t.Pid(),
		scr:      vt.New(cols, rows, historyLimit),
		journal:  journal,
		timing:   openTiming(journal, cols, rows),
		opts:     map[string]string{},
		clients:  map[*client]struct{}{},
		cols:     cols,
		rows:     rows,
		homeCols: cols,
		homeRows: rows,
		gone:     make(chan struct{}),
		recorded: make(chan struct{}),
		unstall:  make(chan struct{}),
	}
	p.inCond = sync.NewCond(&p.inMu)
	if hold {
		p.held, p.hold = true, make(chan struct{})
	}

	// Register before the reader can run, so a program that exits at once is
	// removed by its own finish rather than listed forever. If shutdown began
	// while the program was starting it has already collected the panes it
	// kills, so this one is killed here instead (its reader still cleans up).
	s.mu.Lock()
	closing := s.closing
	if !closing {
		s.panes[id] = p
		s.lastActive = time.Now()
	}
	s.mu.Unlock()
	go p.watchExit(req.ExitFile)
	go p.writeLoop()
	go p.readLoop()
	if closing {
		p.markKilling()
		_ = t.Kill()
		return fail(errShuttingDown)
	}
	return response{OK: true, Pane: id}
}

func (s *Server) list() response {
	s.mu.Lock()
	panes := make([]*pane, 0, len(s.panes))
	for _, p := range s.panes {
		panes = append(panes, p)
	}
	s.mu.Unlock()
	sort.Slice(panes, func(i, j int) bool { return panes[i].order < panes[j].order })
	infos := make([]mux.PaneInfo, 0, len(panes))
	for _, p := range panes {
		p.mu.Lock()
		info := mux.PaneInfo{PaneID: p.id, Window: p.name, Name: p.opts[core.PaneOptName], CurrentCmd: p.argv0,
			Dead: p.exited, Pid: p.pid, Cols: p.cols, Rows: p.rows, Held: p.held && !p.exited}
		p.mu.Unlock()
		infos = append(infos, info)
	}
	return response{OK: true, Panes: infos}
}

// kill removes a pane at once — like tmux's kill-window, a later list no longer
// shows it — then waits for its program to die and its output to finish
// draining into the journal, so a create that reuses the name never races the
// old pane's files.
func (s *Server) kill(p *pane) {
	if !p.markKilling() {
		// The program had already ended on its own: its end is recorded
		// before the pane may leave the list, as it would be without the
		// kill.
		select {
		case <-p.recorded:
		case <-time.After(killWait):
		}
	}
	s.mu.Lock()
	delete(s.panes, p.id)
	s.lastActive = time.Now()
	live := s.dying[:0]
	for _, k := range s.dying {
		select {
		case <-k:
		default:
			live = append(live, k)
		}
	}
	s.dying = append(live, p.pty.Killed())
	s.mu.Unlock()
	p.stopBackpressure()
	_ = p.pty.Kill()
	select {
	case <-p.gone:
	case <-time.After(killWait):
	}
}

// markKilling records that the pane is being killed by request, so its end is
// not recorded as the program's own (see watchExit), and reports whether it
// did. A program that has already ended ended on its own, whatever happens to
// its pane now: its end is still recorded. It must be called before the kill
// is sent, so that an end it lets through cannot have been caused by it.
func (p *pane) markKilling() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.pty.Exited():
		return false
	default:
		p.killing = true
		return true
	}
}

// exitRecordDelay, when set (by tests only), runs in watchExit between the
// program's end and the handling of its exit record, to hold open the window
// a loaded machine opens by chance.
var exitRecordDelay func()

// watchExit waits for the program to end and, unless the pane was killed by
// request, records how it ended in exitFile — before the pane is listed as
// dead, so whoever sees it dead finds the record. The record is the server's
// to write: it learns of the end first, and must not depend on a client
// asking before the server, its last terminal gone, idles out.
func (p *pane) watchExit(exitFile string) {
	<-p.pty.Exited()
	if exitRecordDelay != nil {
		exitRecordDelay()
	}
	st := p.pty.Status()
	p.mu.Lock()
	record := exitFile != "" && !p.killing
	p.mu.Unlock()
	if record {
		e := core.ExitCode(st.Code)
		if st.Signal != 0 {
			e = core.Exit{Signal: pty.SignalName(st.Signal)}
		}
		if err := journal.WriteExit(exitFile, e); err != nil {
			log.Printf("pane %s: record exit: %v", p.id, err)
		}
	}
	p.mu.Lock()
	p.exited = true
	p.mu.Unlock()
	close(p.recorded)
}

func (p *pane) readLoop() {
	if p.hold != nil {
		p.readHeld()
	} else {
		buf := make([]byte, 64<<10)
		for {
			n, err := p.pty.Read(buf)
			if n > 0 {
				p.output(buf[:n])
			}
			if err != nil {
				p.logReadErr(err)
				break
			}
		}
	}
	// Read ends at EOF only after the program exited; on an unexpected read
	// error, make sure it has.
	select {
	case <-p.pty.Exited():
	default:
		_ = p.pty.Kill()
	}
	code, _ := p.pty.Wait()
	p.finish(code)
}

func (p *pane) logReadErr(err error) {
	if err != io.EOF {
		log.Printf("pane %s: read: %v", p.id, err)
	}
}

// output records one chunk: journal first (it is the record agents read), then
// the screen, then every attached human. Replies to terminal queries go back
// to the program whether or not anyone is attached — programs like fish or
// PSReadLine wait for them.
//
// A stream client is never dropped from: when its backlog has no room for
// the chunk, output returns only once it has (waitRoom), which stalls the
// pane's reader — the program then blocks once the OS buffer is full, as it
// would writing to a terminal that is not keeping up.
func (p *pane) output(b []byte) {
	p.mu.Lock()
	p.readAny = true
	if p.journal != nil {
		n, err := p.journal.Write(b)
		if err != nil && !p.jerr {
			p.jerr = true
			log.Printf("pane %s: journal write: %v (further errors not logged)", p.id, err)
		}
		if p.timing.Wrote(n, time.Now()) && !p.timingArmed {
			p.timingArmed = true
			time.AfterFunc(journal.TimingWindow, func() {
				p.mu.Lock()
				p.timingArmed = false
				p.timing.Flush()
				p.mu.Unlock()
			})
		}
	}
	p.scr.SetForwarding(p.sizingClients() > 0)
	var fwd, stream, reply []byte
	streams := p.streamClients()
	if streams > 0 {
		fwd, stream, reply = p.scr.FeedStream(b)
	} else {
		fwd, reply = p.scr.Feed(b)
	}
	var stalled []*client
	var sframe []byte
	if len(stream) > 0 {
		sframe = encodeFrame(frameOutput, stream)
	}
	if len(fwd) > 0 && streams < len(p.clients) {
		frame := encodeFrame(frameOutput, fwd) // shared: clients only write it
		for c := range p.clients {
			if !c.stream {
				c.push(frame)
			}
		}
	}
	if sframe != nil {
		for c := range p.clients {
			if c.stream && !c.offer(sframe, false) {
				stalled = append(stalled, c)
			}
		}
	}
	p.markViewsDirty()
	p.mu.Unlock()
	if len(reply) > 0 {
		_ = p.enqueue(reply)
	}
	for _, c := range stalled {
		p.waitRoom(c, sframe)
	}
}

// finish is the pane's death: it leaves the server, its humans are told and
// disconnected, and its files are closed. Its reader can reach the end of the
// output before watchExit has recorded the program's end, so it waits for that
// first: until then the pane stays listed (alive, until exited is set), never
// absent, which a client would report as dead with no exit record.
//
// Its files are closed before anything reports it gone — its clients' exit
// frame, its absence from the list — so whoever sees it gone may remove its
// directory at once (Windows refuses to delete a file that is still open).
func (p *pane) finish(code int) {
	<-p.recorded
	p.mu.Lock()
	p.dead = true
	if p.journal != nil {
		_ = p.journal.Close()
		p.journal = nil
	}
	p.timing.Close()
	p.timing = nil
	msg := fmt.Sprintf("terminal %s exited with status %d", p.displayName(), code)
	for c := range p.clients {
		c.finish(encodeFrame(frameExit, []byte(msg)))
	}
	p.clients = map[*client]struct{}{}
	p.mu.Unlock()

	s := p.srv
	s.mu.Lock()
	delete(s.panes, p.id)
	s.lastActive = time.Now()
	s.mu.Unlock()

	_ = p.pty.Close()
	// gone is closed under inMu so the input writer, which checks it under the
	// same lock before waiting, cannot miss the wakeup.
	p.inMu.Lock()
	p.inQueue = nil
	close(p.gone)
	p.inMu.Unlock()
	p.inCond.Broadcast()
}

func (p *pane) displayName() string {
	if n := p.opts[core.PaneOptName]; n != "" {
		return n
	}
	return p.name
}

func (p *pane) isGone() bool {
	select {
	case <-p.gone:
		return true
	default:
		return false
	}
}

// enqueue queues input for the program. A dedicated writer delivers it, so a
// program that is not reading its input stalls only its own queue — never the
// output reader that would otherwise deadlock against it, and never the
// caller beyond inputQueueBytes.
// literalInput is the bytes typed for send-text. A Unix tty's line discipline
// ends a line at LF, so text goes through unchanged. A Windows console ends a
// line only at CR (the Enter key) and takes LF as an ordinary character, so a
// multi-line --text would reach the program as one joined line; there each
// LF, or CRLF, is typed as CR.
func literalInput(text, goos string) []byte {
	if goos != "windows" || !strings.Contains(text, "\n") {
		return []byte(text)
	}
	return []byte(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\r"), "\n", "\r"))
}

func (p *pane) enqueue(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	p.inMu.Lock()
	defer p.inMu.Unlock()
	if p.isGone() {
		return errors.New("pane is gone")
	}
	if p.inBytes+len(b) > inputQueueBytes {
		return errors.New("input queue full: the program is not reading its input")
	}
	p.inQueue = append(p.inQueue, append([]byte(nil), b...))
	p.inBytes += len(b)
	p.inCond.Signal()
	return nil
}

func (p *pane) writeLoop() {
	for {
		p.inMu.Lock()
		for len(p.inQueue) == 0 && !p.isGone() {
			p.inCond.Wait()
		}
		if p.isGone() {
			p.inMu.Unlock()
			return
		}
		chunk := p.inQueue[0]
		p.inQueue = p.inQueue[1:]
		p.inBytes -= len(chunk)
		p.inMu.Unlock()
		if _, err := p.pty.Write(chunk); err != nil {
			log.Printf("pane %s: write: %v", p.id, err)
		}
	}
}

// resizeLocked changes the pane's size; p.mu must be held. Every attached
// client is redrawn, since a size change invalidates what each one shows.
func (p *pane) resizeLocked(cols, rows int) {
	if p.dead || cols <= 0 || rows <= 0 || (cols == p.cols && rows == p.rows) {
		return
	}
	if err := p.pty.Resize(cols, rows); err != nil {
		log.Printf("pane %s: resize: %v", p.id, err)
		return
	}
	p.scr.Resize(cols, rows)
	p.cols, p.rows = cols, rows
	p.timing.Resize(cols, rows, time.Now())
	for c := range p.clients {
		c.requestRedraw() // except stream clients: they are never redrawn
	}
}
