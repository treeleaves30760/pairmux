package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// cmdTUI runs the interactive session manager: the whole layer tree below this
// endpoint, a live preview of the selected terminal, and single keys to
// attach, create, kill, delete stale journals, leave a note or send a line.
// It is the human's console over a fleet of agents — `watch` with hands.
//
// Every action is the same subcommand an agent would run, executed in-process
// against the right layer and read back as an envelope, so the TUI cannot drift
// from the CLI's rules (name grammar, busy locks, layer teardown, prune
// safety). Only attach leaves the process, because it takes over the terminal.
func (c *Ctx) cmdTUI(args []string) int {
	var intervalS string
	if _, err := parseFlags(args, flagSpec{vals: map[string]*string{"interval": &intervalS}}); err != nil {
		return c.usage(tuiUsage, err.Error())
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	interval := time.Second
	if intervalS != "" {
		d, err := parseInterval(intervalS)
		if err != nil {
			return c.usage(tuiUsage, "bad --interval: "+err.Error())
		}
		interval = d
	}
	if !isTTY() || !stdinIsTTY() {
		return c.fail(output.CodeBadArgs,
			"tui needs an interactive terminal, but stdin or stdout is not a tty",
			"run pairmux tui from an interactive shell; agents use pairmux ls --tree")
	}
	rc, err := c.runTUI(interval)
	if errors.Is(err, muxd.ErrNoTUI) {
		return c.fail(output.CodeBadArgs, err.Error(), "pairmux ls --tree, pairmux watch and pairmux attach work in this console")
	}
	return rc
}

// runTUI runs the session manager until the human quits. An error wrapping
// muxd.ErrNoTUI means this terminal cannot host it (a Windows console
// without VT input); nothing was drawn or printed then, so a bare ls can fall
// back to its listing.
func (c *Ctx) runTUI(interval time.Duration) (int, error) {
	app := &tuiApp{c: c, interval: interval, collapsed: map[string]bool{},
		noColor: os.Getenv("NO_COLOR") != "", results: make(chan tuiResult, 4)}
	run := app.run
	if tuiRunHook != nil {
		run = func() error { return tuiRunHook(app) }
	}
	if err := run(); err != nil {
		if errors.Is(err, muxd.ErrNoTUI) {
			return 0, err
		}
		return c.fail(output.CodeInternal, "tui: "+err.Error(), "pairmux ls --tree"), nil
	}
	return 0, nil
}

// tuiRunHook, when set by a test, runs in place of (*tuiApp).run so the
// terminal can be stood in for.
var tuiRunHook func(*tuiApp) error

// NoTUIEnv set to anything non-empty keeps a bare ls a listing everywhere.
const NoTUIEnv = "PAIRMUX_NO_TUI"

// agentShellEnv are variables agent CLIs export to the shells their tools run
// in. Some of those shells get a pty, which would otherwise look exactly like a
// person at a terminal.
var agentShellEnv = []string{"CLAUDECODE", "CODEX_SANDBOX", "CODEX_SANDBOX_NETWORK_DISABLED", "GEMINI_CLI", "OPENCODE"}

// humanAtTerminal reports whether this invocation is a person at an
// interactive terminal, the one case where a bare ls opens the session manager
// instead of printing. It errs toward printing: an agent that got a TUI it
// cannot drive would hang, a person who got a table loses nothing.
func (c *Ctx) humanAtTerminal() bool {
	if c.JSON || c.Stdout != os.Stdout || !isTTY() || !stdinIsTTY() {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	// Inside a pairmux terminal the caller is presumably the agent it hosts.
	for _, k := range append([]string{NoTUIEnv, ScopeEnv, NameEnv}, agentShellEnv...) {
		if os.Getenv(k) != "" {
			return false
		}
	}
	return true
}

type tuiMode int

const (
	modeList tuiMode = iota
	modeForm
	modeConfirm
	modeHelp
	modeFilter
	modeView
)

type tuiField struct {
	label, value, hint string
}

type tuiForm struct {
	title  string
	fields []tuiField
	focus  int
	err    string
	// submit acts on the values; a non-empty return keeps the form open with
	// that error, so a typo costs one correction, not the whole form.
	submit func(vals []string) string
	// recall is what ↑ puts back in a one-field form: the last command.
	recall string
}

type tuiConfirm struct {
	title, msg string
	yes        func()
	// no, when set, is what n does instead of cancelling (the approval
	// dialog's deny); body, when set, is shown verbatim instead of msg
	// wrapped, so a command's exact spacing survives.
	no              func()
	body            []string
	layout          func(w, h int) []string
	width, height   int
	yesText, noText string
}

// Reflow a long approval only when the screen size changes.
func (c *tuiConfirm) fit(w, h int) {
	if c.layout != nil && (c.body == nil || c.width != w || c.height != h) {
		c.body = c.layout(w, h)
		c.width, c.height = w, h
	}
}

type tuiApp struct {
	c        *Ctx
	interval time.Duration
	noColor  bool

	nodes     []treeNode
	listErr   error
	selPath   string
	sel       int
	offset    int
	collapsed map[string]bool
	filter    string

	mode    tuiMode
	form    *tuiForm
	confirm *tuiConfirm

	flash     string
	flashKind byte // 'i' info, 'o' ok, 'e' error
	flashAt   time.Time

	preview     []string
	previewMeta string
	view        int // viewScreen or viewActivity

	viewer    *tuiViewer
	viewerSeq int
	results   chan tuiResult
	lastCmd   string

	w, h int
	quit bool

	// fit is the preview fit of the selected pane (tui_fit.go); layerFn, when
	// set by a test, stands in for the multiplexer of each endpoint.
	fit     fitState
	layerFn func(socket string) mux.Mux

	// marquee scrolls the selected row's name when it is wider than its
	// column (tui_draw.go): since when, for which row, and whether the last
	// frame had anything to scroll.
	marqueeAt   time.Time
	marqueeRow  string
	marqueeLive bool

	// Mouse targets, rebuilt by every draw.
	hits          []hit
	listRect      rect
	lastClick     time.Time
	pendingAttach *treeNode

	restoreTTY func()
	reader     *ttyReader
	out        io.Writer
}

// --- lifecycle -------------------------------------------------------------

const (
	// Alternate screen, hidden cursor, SGR mouse reports (1000: clicks and
	// wheel, 1006: coordinates past column 223), and autowrap off (7l) so a
	// frame wider than a tiny terminal is cut instead of wrapping into the
	// rows below.
	tuiEnter = "\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h\x1b[?7l\x1b[H\x1b[2J"
	tuiLeave = "\x1b[?7h\x1b[?1006l\x1b[?1000l\x1b[0m\x1b[?25h\x1b[?1049l"
)

func (a *tuiApp) run() (err error) {
	a.out = a.c.Stdout
	restore, err := muxd.RawPoll()
	if err != nil {
		return err
	}
	a.restoreTTY = restore
	io.WriteString(a.out, tuiEnter)
	defer func() {
		r := recover()
		// Agents get their wide screens back however the TUI ends — first,
		// before anything is written to a terminal that may be gone (its
		// window closed: SIGHUP). A panic in the cleanup itself must not hide
		// the one being reported.
		func() {
			defer func() { _ = recover() }()
			a.cleanupFits()
		}()
		io.WriteString(a.out, tuiLeave)
		a.restoreTTY()
		if r != nil {
			panic(r)
		}
	}()

	a.reader = newTTYReader()
	go a.reader.loop()
	// Measure the glyphs before the first frame; keys typed during the probe
	// are handled once the tree is loaded below.
	var early []byte
	tuiCells, early = detectCells(a.out, a.reader.out)

	resized := make(chan struct{}, 1)
	stopResize := muxd.WatchResize(func() {
		select {
		case resized <- struct{}{}:
		default:
		}
	})
	defer stopResize()
	sig := make(chan os.Signal, 1)
	// SIGINT too: in raw mode Ctrl-C is a key, so one arrives only from kill,
	// and quitting through the loop is what undoes the preview fits.
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	defer signal.Stop(sig)

	a.w, a.h = muxd.TermSize()
	a.refresh()
	a.releaseStaleFits()
	for _, k := range parseKeys(early) {
		a.handleKey(k)
	}
	tick := time.NewTicker(a.interval)
	defer tick.Stop()
	// wake runs the fit timers (tui_fit.go); anim redraws a scrolling name.
	// Both exist only while needed, so an idle TUI wakes once per interval.
	wake := time.NewTimer(time.Hour)
	defer wake.Stop()
	var anim *time.Ticker
	defer func() {
		if anim != nil {
			anim.Stop()
		}
	}()
	for !a.quit {
		a.draw()
		now := time.Now()
		a.noteFitTarget(now)
		var wakeC <-chan time.Time
		if t := a.fitWake(); !t.IsZero() {
			if !wake.Stop() {
				select {
				case <-wake.C:
				default:
				}
			}
			wake.Reset(max(0, t.Sub(now)))
			wakeC = wake.C
		}
		var animC <-chan time.Time
		switch {
		case a.marqueeLive && anim == nil:
			anim = time.NewTicker(marqueeStep)
			animC = anim.C
		case a.marqueeLive:
			animC = anim.C
		case anim != nil:
			anim.Stop()
			anim = nil
		}
		select {
		case b := <-a.reader.out:
			for _, k := range parseKeys(b) {
				a.handleKey(k)
			}
		case r := <-a.results:
			a.applyResult(r)
		case <-tick.C:
			a.refresh()
			if a.fitSettled() {
				a.applyFit(time.Now())
			}
		case <-wakeC:
			a.fitTimers(time.Now())
		case <-animC:
			// only the frame changes: no refresh, no walk of the tree
		case <-resized:
			a.w, a.h = muxd.TermSize()
		case <-sig:
			a.quit = true
		}
		if a.pendingAttach != nil {
			n := *a.pendingAttach
			a.pendingAttach = nil
			a.attach(n)
			a.w, a.h = muxd.TermSize()
			a.refresh()
			a.fit.target = "" // fit the selection again once it has rested
		}
	}
	a.cleanupFits()
	return nil
}

// cleanupFits undoes every preview fit as the TUI ends. It runs from the loop,
// not only from a defer: the deferred signal.Stop runs before the deferred
// cleanup, and the SIGHUP that follows a closed window would kill the process
// halfway through it. SIGHUP is ignored from here on, which the multiplexer
// commands it runs inherit — they are in the terminal's process group, and a
// hangup arriving mid-command would otherwise kill them and leave a pane
// small (seen with tmux). The process is exiting; nothing else needs it.
func (a *tuiApp) cleanupFits() {
	signal.Ignore(syscall.SIGHUP)
	a.unfitAll()
}

// attach hands the whole terminal to `pairmux attach` in a child process and
// takes it back when the human detaches. The reader is parked first so it
// cannot swallow keystrokes meant for the attached pane.
func (a *tuiApp) attach(n treeNode) {
	// The attach takes this pane's size over (the built-in server ends its
	// fit, pairmux attach on tmux releases every fit); any other pane fitted
	// gets its size back now rather than while the human is away.
	a.forgetFit(n.Socket, n.Term.PaneID)
	a.unfitAll()
	a.reader.park()
	io.WriteString(a.out, tuiLeave)
	a.restoreTTY()

	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	cmd := exec.Command(exe, "--socket", n.Socket, "attach", n.Term.Name)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	env := os.Environ()
	if a.c.Mux.Backend() == mux.BackendTmux && insideTmux() {
		// attach refuses to nest tmux for agents; a human who asked for it
		// from the TUI gets the nested client, and the hint on how to leave.
		env = withoutEnv(env, "TMUX")
	}
	cmd.Env = append(env, "PAIRMUX_ATTACH_PARENT=tui")
	runErr := cmd.Run()

	if restore, err := muxd.RawPoll(); err == nil {
		a.restoreTTY = restore
	}
	io.WriteString(a.out, tuiEnter)
	a.reader.resume()
	switch {
	case runErr != nil:
		a.setFlash('e', fmt.Sprintf("attach %s failed: %v", n.Path, runErr))
	default:
		a.setFlash('o', fmt.Sprintf("back from %s — press m to tell its agent what you did", n.Path))
	}
}

func withoutEnv(env []string, key string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// --- input -------------------------------------------------------------

func (a *tuiApp) handleKey(k tuiKey) {
	if k.name == "mouse" {
		a.mouse(k)
		return
	}
	switch a.mode {
	case modeHelp:
		a.mode = modeList
		return
	case modeConfirm:
		if k.name == "rune" && (k.r == 'y' || k.r == 'Y') {
			yes := a.confirm.yes
			a.mode, a.confirm = modeList, nil
			yes()
			return
		}
		if no := a.confirm.no; no != nil && k.name == "rune" && (k.r == 'n' || k.r == 'N') {
			a.mode, a.confirm = modeList, nil
			no()
			return
		}
		if k.name == "esc" || k.name == "ctrl-c" || k.name == "rune" && (k.r == 'n' || k.r == 'N' || k.r == 'q') {
			a.mode, a.confirm = modeList, nil
			a.setFlash('i', "cancelled")
		}
		return
	case modeForm:
		a.formKey(k)
		return
	case modeView:
		a.viewKey(k)
		return
	case modeFilter:
		switch k.name {
		case "esc", "ctrl-c":
			a.filter, a.mode = "", modeList
		case "enter":
			a.mode = modeList
		case "backspace":
			if r := []rune(a.filter); len(r) > 0 {
				a.filter = string(r[:len(r)-1])
			}
		case "ctrl-u":
			a.filter = ""
		case "up", "down":
			a.move(map[string]int{"up": -1, "down": 1}[k.name])
		case "rune":
			a.filter += string(k.r)
		}
		a.refilter()
		return
	}

	vis := a.visible()
	var cur *treeNode
	if a.sel >= 0 && a.sel < len(vis) {
		n := vis[a.sel].node
		cur = &n
	}
	switch k.name {
	case "up":
		a.move(-1)
	case "down":
		a.move(1)
	case "pgup":
		a.move(-a.listHeight())
	case "pgdn":
		a.move(a.listHeight())
	case "home":
		a.move(-len(vis))
	case "end":
		a.move(len(vis))
	case "left":
		if cur != nil && cur.Child != "" && !a.collapsed[cur.Path] {
			a.collapsed[cur.Path] = true
		} else if cur != nil && cur.Depth > 0 {
			a.selectPath(cur.Path[:strings.LastIndex(cur.Path, "/")])
		}
	case "right":
		if cur != nil && cur.Child != "" {
			delete(a.collapsed, cur.Path)
		}
	case "enter":
		a.doAttach(cur)
	case "tab":
		a.view = (a.view + 1) % viewCount
		a.loadPreview()
	case "backtab":
		a.view = (a.view + viewCount - 1) % viewCount
		a.loadPreview()
	case "esc":
		if a.filter != "" {
			a.filter = ""
			a.refilter()
		}
	case "ctrl-c":
		a.quit = true
	case "rune":
		switch k.r {
		case 'q':
			a.quit = true
		case 'j':
			a.move(1)
		case 'k':
			a.move(-1)
		case 'g':
			a.move(-len(vis))
		case 'G':
			a.move(len(vis))
		case 'a':
			a.doAttach(cur)
		case ' ':
			if cur != nil && cur.Child != "" {
				a.collapsed[cur.Path] = !a.collapsed[cur.Path]
			}
		case 'n':
			a.openNew(cur, false)
		case 'c':
			a.openNew(cur, true)
		case 'd':
			a.doDelete(cur)
		case 'y':
			a.openApproval(cur)
		case 'x':
			a.doPruneDead()
		case 'm':
			a.openNote(cur)
		case 'i':
			a.openSend(cur)
		case 'o':
			a.openFull(cur)
		case ':':
			a.openCommand(cur)
		case '1', '2':
			a.view = int(k.r - '1')
			a.loadPreview()
		case 'r':
			a.refresh()
			a.setFlash('i', "refreshed")
		case '/':
			a.mode = modeFilter
		case '?':
			a.mode = modeHelp
		}
	}
}

func (a *tuiApp) formKey(k tuiKey) {
	f := a.form
	fld := &f.fields[f.focus]
	switch k.name {
	case "esc", "ctrl-c":
		a.mode, a.form = a.formReturnMode(), nil
		a.setFlash('i', "cancelled")
	case "tab", "down":
		f.focus = (f.focus + 1) % len(f.fields)
	case "backtab", "up":
		if k.name == "up" && len(f.fields) == 1 && f.recall != "" {
			fld.value = f.recall
			break
		}
		f.focus = (f.focus + len(f.fields) - 1) % len(f.fields)
	case "backspace":
		if r := []rune(fld.value); len(r) > 0 {
			fld.value = string(r[:len(r)-1])
		}
	case "ctrl-u":
		fld.value = ""
	case "enter":
		vals := make([]string, len(f.fields))
		for i := range f.fields {
			vals[i] = strings.TrimSpace(f.fields[i].value)
		}
		a.mode, a.form = a.formReturnMode(), nil
		if msg := f.submit(vals); msg != "" {
			f.err = msg
			a.mode, a.form = modeForm, f
		}
	case "rune":
		fld.value += string(k.r)
	}
}

// formReturnMode is where closing a form lands: back in the reader the command
// line was opened from (: in a reader), else the tree. Landing in the tree with
// the reader still set would leave it drawn behind the next command form and
// swallow its pending result.
func (a *tuiApp) formReturnMode() tuiMode {
	if a.viewer != nil {
		return modeView
	}
	return modeList
}

// --- model -------------------------------------------------------------

func (a *tuiApp) refresh() {
	nodes, err := a.c.walkTree(true)
	a.nodes, a.listErr = nodes, err
	a.clampSel()
	a.loadPreview()
}

type visRow struct {
	node   treeNode
	prefix string
}

// visible is the list as drawn: the tree minus collapsed subtrees, or with a
// filter, every matching terminal by its full path.
func (a *tuiApp) visible() []visRow {
	var out []visRow
	if a.filter != "" {
		q := strings.ToLower(a.filter)
		for _, n := range a.nodes {
			if strings.Contains(strings.ToLower(n.Path), q) || strings.Contains(strings.ToLower(n.Pending), q) ||
				strings.Contains(string(n.Status), q) {
				out = append(out, visRow{node: n})
			}
		}
		return out
	}
	lastAt := map[int]bool{}
	hideBelow := ""
	for _, n := range a.nodes {
		if hideBelow != "" && strings.HasPrefix(n.Path, hideBelow) {
			continue
		}
		hideBelow = ""
		lastAt[n.Depth] = n.Last
		var p strings.Builder
		for d := 1; d < n.Depth; d++ {
			if lastAt[d] {
				p.WriteString("   ")
			} else {
				p.WriteString(gl("│", "|") + "  ")
			}
		}
		if n.Depth > 0 {
			if n.Last {
				p.WriteString(gl("└─", "`-") + " ")
			} else {
				p.WriteString(gl("├─", "|-") + " ")
			}
		}
		out = append(out, visRow{node: n, prefix: p.String()})
		if n.Child != "" && a.collapsed[n.Path] {
			hideBelow = n.Path + "/"
		}
	}
	return out
}

// rowName is the name a row of the list shows: its full path under a filter,
// where the tree is not drawn, and the layer too where no terminal above shows it.
func (a *tuiApp) rowName(n treeNode) string {
	switch {
	case a.filter != "":
		return n.Path
	case n.Layer != "":
		return n.Layer + "/" + n.Term.Name
	}
	return n.Term.Name
}

func (a *tuiApp) clampSel() {
	vis := a.visible()
	if a.selPath != "" {
		for i, r := range vis {
			if r.node.Path == a.selPath {
				a.sel = i
				return
			}
		}
	}
	if a.sel >= len(vis) {
		a.sel = len(vis) - 1
	}
	if a.sel < 0 {
		a.sel = 0
	}
	if len(vis) > 0 {
		a.selPath = vis[a.sel].node.Path
	}
}

// refilter reselects after the filter changed. The selection can land on
// another terminal, or on nothing, so the preview is recaptured: otherwise it
// would show the old terminal's screen under the new one's path until the next
// refresh tick.
func (a *tuiApp) refilter() {
	a.clampSel()
	a.loadPreview()
}

func (a *tuiApp) move(d int) {
	vis := a.visible()
	if len(vis) == 0 {
		return
	}
	a.sel = max(0, min(len(vis)-1, a.sel+d))
	a.selPath = vis[a.sel].node.Path
	a.loadPreview()
}

func (a *tuiApp) selectPath(p string) {
	a.selPath = p
	a.clampSel()
	a.loadPreview()
}

// loadPreview captures the selected terminal: its screen when live, the tail
// of its journal when dead.
func (a *tuiApp) loadPreview() {
	a.preview, a.previewMeta = nil, ""
	vis := a.visible()
	if a.sel < 0 || a.sel >= len(vis) {
		return
	}
	n := vis[a.sel].node
	var meta []string
	if !n.Term.Meta.CreatedAt.IsZero() {
		meta = append(meta, "created "+humanizeAge(time.Since(n.Term.Meta.CreatedAt))+" ago")
	}
	if n.Term.Meta.Shell == "" && n.Term.Meta.Name != "" {
		meta = append(meta, "program")
	} else if n.Term.Meta.Shell != "" {
		meta = append(meta, n.Term.Meta.Shell)
	}
	if n.Child != "" {
		meta = append(meta, fmt.Sprintf("drives %d below", a.descendants(n)))
	}
	if n.Lock > 0 {
		meta = append(meta, fmt.Sprintf("lock pid %d", n.Lock))
	}
	a.previewMeta = strings.Join(meta, " · ")

	if a.view == viewActivity {
		a.preview = activityLines(n)
		return
	}
	var text string
	if n.Term.Alive && n.Term.PaneID != "" {
		if s, err := a.muxFor(n.Socket).CapturePane(n.Term.PaneID, 0); err == nil {
			text = s
		}
	}
	if text == "" {
		j := &journal.Journal{Dir: n.Term.Dir}
		if raw, _, err := j.TailBytes(32 << 10); err == nil {
			text = cleanNoTrunc(raw, "")
		}
	}
	text = trimTrailingBlank(strings.ReplaceAll(text, "\r", ""))
	if text != "" {
		a.preview = strings.Split(text, "\n")
	}
}
