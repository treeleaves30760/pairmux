package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/export"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// cmdExport writes a terminal's journal as a replay a person can watch or
// share: an asciicast v2 file or one self-contained HTML page. It is a human
// command and deliberately not an MCP tool: a transcript leaving the machine
// is a decision for the person who owns it.

const exportUsage = "pairmux export <name> (--cast | --html) [-o FILE|-] [--cmd N | --range A:B|A:end] [--force]"

// exportHelp is the body of export --help (see help.go).
const exportHelp = `Write a terminal's journal (live, dead or killed) as a replay:
  --cast              asciicast v2 (.cast), for asciinema play / asciinema-player
  --html              one self-contained HTML page with a player (no network,
                      works from file://); the screen is rendered by pairmux

Output:
  -o, --output FILE   file to write (default: <name>-<time>.cast|.html here);
                      "-" writes to stdout. On macOS and Linux files
                      are created 0600.
  --force             overwrite an existing file
  --max-size SIZE     HTML size limit (default 64MB); larger fails

Selection:
  --cmd N             only command N (as numbered by pairmux log --cmd)
  --range A:B         commands A through B; A:end runs to the end
  --prev              the archived journal <name>.prev (left by reusing a name)

Replay:
  --idle-limit D      cap every pause at D (default 2s; 0 keeps real gaps)
  --size COLSxROWS    screen size (default: recorded size on the built-in
                      backend, else the live pane's size, else 220x50)

Redaction (on by default, best effort):
  --redact RE         also mask matches of RE (RE2; repeatable; group 1 if any)
  --keep-identity     do not mask home directory, user name and host name
  --no-redact         mask nothing (escape strings such as OSC are still dropped)

Timing: raw.log has no timestamps. On the built-in backend pairmux records
per-chunk times in raw.timing (timing "recorded"); on tmux, and for journals
written before raw.timing existed, times are estimated between journal events
(timing "reconstructed"): command starts and ends, sends and the last write
are real, output in between is placed at the start of its gap.

Redaction masks known secret shapes, what follows a password-style prompt on
its line, and (by default) your home directory, user name and host name,
keeping the layout. It cannot find every secret. Review the file before you
share it.
`

func (c *Ctx) cmdExport(args []string) int {
	var (
		cast, html, force, noRedact, keepIdentity, prev    bool
		outPath, cmdS, rangeS, idleS, sizeS, maxS, outLong string
		redacts                                            []string
	)
	seen := map[string]bool{}
	pos, err := parseFlags(args, flagSpec{
		bools: map[string]*bool{
			"cast": &cast, "html": &html, "force": &force, "no-redact": &noRedact,
			"keep-identity": &keepIdentity, "prev": &prev,
		},
		vals: map[string]*string{
			"o": &outPath, "output": &outLong, "cmd": &cmdS, "range": &rangeS,
			"idle-limit": &idleS, "size": &sizeS, "max-size": &maxS,
		},
		lists: map[string]*[]string{"redact": &redacts},
		seen:  seen,
	})
	if err != nil {
		return c.usage(exportUsage, err.Error())
	}
	if seen["output"] {
		outPath = outLong
	}
	if len(pos) != 1 {
		return c.usage(exportUsage, "pairmux export build --html")
	}
	if cast == html {
		return c.usage(exportUsage, "choose one format: --cast or --html")
	}
	if seen["cmd"] && seen["range"] {
		return c.usage(exportUsage, "--cmd and --range are mutually exclusive")
	}
	if noRedact && (len(redacts) > 0 || keepIdentity) {
		return c.usage(exportUsage, "--no-redact masks nothing; drop --redact/--keep-identity")
	}
	format, ext := export.FormatHTML, ".html"
	if cast {
		format, ext = export.FormatCast, ".cast"
	}
	if outPath == "-" && c.JSON {
		return c.usage(exportUsage, "-o - writes the replay to stdout, where --json would write the envelope; name a file")
	}
	idle := export.DefaultIdleLimit
	if seen["idle-limit"] {
		d, err := time.ParseDuration(idleS)
		if err != nil || d < 0 {
			return c.fail(output.CodeBadArgs, fmt.Sprintf("bad --idle-limit %q", idleS), "e.g. --idle-limit 2s, or 0 for real gaps")
		}
		idle = d
	}
	var cols, rows int
	if seen["size"] {
		cols, rows, err = parseSize(sizeS)
		if err != nil {
			return c.fail(output.CodeBadArgs, fmt.Sprintf("bad --size %q: %v", sizeS, err), "e.g. --size 120x40")
		}
	}
	maxBytes := export.DefaultMaxHTML
	if seen["max-size"] {
		maxBytes, err = parseByteSize(maxS)
		if err != nil {
			return c.fail(output.CodeBadArgs, fmt.Sprintf("bad --max-size %q", maxS), "e.g. --max-size 256MB")
		}
	}
	extra, err := export.UserRules(redacts)
	if err != nil {
		return c.fail(output.CodeBadArgs, err.Error(), `RE2 syntax, e.g. --redact "acme_[A-Za-z0-9]{20}"`)
	}

	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	ref := pos[0]
	name := ref
	if rc, rejected := c.resolveTarget(&name); rejected {
		return rc
	}

	var dir string
	alive := false
	paneID := ""
	term, rerr := state.ResolveAt(c.Mux, c.StateDir, name)
	switch {
	case rerr == nil:
		dir, alive, paneID = term.Dir, term.Alive, term.PaneID
	case errors.Is(rerr, state.ErrNotFound):
		if !prev {
			return c.noTerminal(name)
		}
		dir = c.terminalDir(name)
	default:
		return c.muxErr(rerr)
	}
	if prev {
		dir += ".prev"
		alive = false
		if !isDir(dir) {
			return c.fail(output.CodeNoTerminal, fmt.Sprintf("no archived journal for %q", name),
				"an archive exists only after a dead terminal's name was reused with pairmux new")
		}
	}
	// Not journal.Open: that creates the directory, and export only reads.
	j := &journal.Journal{Dir: dir}
	if meta, err := j.ReadMeta(); err == nil && meta.NoLog {
		return c.fail(output.CodeBadArgs, fmt.Sprintf("terminal %q keeps no output history (created with --no-log): there is nothing to export", name),
			"pairmux peek "+ref+" --screen")
	}
	in, err := export.LoadInput(j)
	if err != nil {
		return c.fail(output.CodeInternal, err.Error(), "")
	}

	from, to := int64(0), int64(-1)
	switch {
	case seen["cmd"]:
		id, err := strconv.Atoi(cmdS)
		if err != nil {
			return c.fail(output.CodeBadArgs, fmt.Sprintf("bad --cmd id %q", cmdS), "pairmux log "+ref)
		}
		var ok bool
		if from, to, ok = cmdSpan(in.Events, id, id); !ok {
			return c.fail(output.CodeBadArgs, fmt.Sprintf("no command %d for terminal %q", id, name), "pairmux log "+ref)
		}
	case seen["range"]:
		a, b, err := parseRange(rangeS)
		if err != nil {
			return c.fail(output.CodeBadArgs, "bad --range: "+err.Error(), "--range 3:7 exports commands 3 through 7")
		}
		var ok bool
		if from, to, ok = cmdSpan(in.Events, a, b); !ok {
			return c.fail(output.CodeBadArgs, fmt.Sprintf("no command %d for terminal %q", a, name), "pairmux log "+ref)
		}
	}

	if !seen["size"] {
		cols, rows = export.DefaultCols, export.DefaultRows
		if alive && paneID != "" {
			if si, err := c.Mux.PaneScreen(paneID); err == nil && si.Cols > 0 && si.Rows > 0 && !si.Fitted {
				cols, rows = si.Cols, si.Rows
			}
		}
	}

	red := export.NewRedactor(export.RedactOptions{
		Disabled:     noRedact,
		KeepIdentity: keepIdentity,
		Identity:     export.CurrentIdentity(),
		Extra:        extra,
	})
	opts := export.Options{
		Format: format, Title: ref, From: from, To: to, IdleLimit: idle,
		Cols: cols, Rows: rows, SizeForced: seen["size"], MaxBytes: maxBytes,
		Redactor: red, Now: time.Now(),
	}

	if outPath == "" {
		outPath = defaultExportName(ref, prev, opts.Now) + ext
	}
	var st *export.Stats
	if outPath == "-" {
		st, err = export.Run(c.Stdout, in, opts)
	} else {
		st, err = writeExportFile(outPath, force, func(w io.Writer) (*export.Stats, error) {
			return export.Run(w, in, opts)
		})
	}
	if err != nil {
		switch {
		case errors.Is(err, os.ErrExist):
			return c.fail(output.CodeExists, fmt.Sprintf("%s already exists", outPath), "add --force to overwrite it, or name another file with -o")
		case errors.Is(err, export.ErrTooLarge):
			return c.fail(output.CodeBadArgs, fmt.Sprintf("the HTML replay would exceed %d bytes", maxBytes),
				"narrow it with --cmd/--range, raise --max-size, or use --cast")
		}
		return c.fail(output.CodeInternal, err.Error(), "")
	}

	info := &output.ExportInfo{
		Path: outPath, Format: format, Bytes: st.Bytes, Timing: st.Timing, DurationMS: st.DurationMS,
		Events: st.Events, Frames: st.Frames, Markers: st.Markers,
		FromOffset: st.From, ToOffset: st.To,
		Redacted: st.Redacted, DroppedSequences: st.Dropped,
	}
	if st.Redacted {
		info.Masked = st.Masked
	}
	if p, err := filepath.Abs(outPath); err == nil && outPath != "-" {
		info.Path = p
	}
	next := []string{exportReminder(st.Redacted, info.Path)}
	if st.Timing != export.TimingRecorded {
		next = append(next, "timing is "+st.Timing+": output between journal events is placed at the start of its gap, not at its real pace")
	}
	env := output.Envelope{Status: "exported", Terminal: name, Export: info, Next: next}
	if outPath == "-" {
		// The replay owns stdout; the summary goes to stderr.
		output.Emit(os.Stderr, false, env)
		return 0
	}
	return c.emit(env)
}

// exportReminder is the line every export ends with. It never says the file
// is safe to share, because nothing here can know that.
func exportReminder(redacted bool, path string) string {
	if !redacted {
		return "redaction was OFF (--no-redact): " + path + " contains everything the terminal printed"
	}
	return "redaction is best-effort: review " + path + " before sharing it"
}

// cmdSpan returns the raw.log byte range of commands a..b (b < 0: to the end
// of the journal). A command's range runs from its cmd_start offset to its
// completion mark, else to the next command's start, else to the end.
func cmdSpan(events []core.Event, a, b int) (from, to int64, ok bool) {
	starts := map[int]int64{}
	ends := map[int]int64{}
	var order []int // first-seen command ids
	for _, ev := range events {
		switch ev.Type {
		case core.EvCmdStart:
			if _, dup := starts[ev.CmdID]; !dup {
				starts[ev.CmdID] = ev.Offset
				order = append(order, ev.CmdID)
			}
		case core.EvCmdEnd:
			if _, dup := ends[ev.CmdID]; !dup && ev.Offset > 0 {
				ends[ev.CmdID] = ev.Offset
			}
		}
	}
	from, ok = starts[a]
	if !ok {
		return 0, 0, false
	}
	if b < 0 {
		return from, -1, true
	}
	if e, ok := ends[b]; ok && e >= from {
		return from, e, true
	}
	sb, ok := starts[b]
	if !ok {
		return from, -1, true // no command b (yet): to the end
	}
	to = -1
	for _, id := range order {
		if off := starts[id]; off > sb && (to < 0 || off < to) {
			to = off
		}
	}
	return from, to, true
}

// writeExportFile writes a new file at path, 0600, through fn. Without force
// an existing file is an os.ErrExist error and is left untouched; with force
// the new content replaces it in one rename. A failed export leaves nothing
// behind.
func writeExportFile(path string, force bool, fn func(io.Writer) (*export.Stats, error)) (*export.Stats, error) {
	if !force {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		st, err := fn(f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(path)
			return nil, err
		}
		return st, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pairmux-export-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after the rename
	_ = tmp.Chmod(0o600)
	st, err := fn(tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return nil, err
	}
	return st, nil
}

// defaultExportName is <name>-<UTC time>, with a path's "/" as "_".
func defaultExportName(ref string, prev bool, now time.Time) string {
	base := strings.ReplaceAll(ref, "/", "_")
	if prev {
		base += ".prev"
	}
	return base + "-" + now.UTC().Format("20060102-150405")
}

// parseSize parses COLSxROWS.
func parseSize(s string) (cols, rows int, err error) {
	a, b, ok := strings.Cut(strings.ToLower(s), "x")
	if !ok {
		return 0, 0, fmt.Errorf("want COLSxROWS")
	}
	cols, e1 := strconv.Atoi(a)
	rows, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || cols < 1 || rows < 1 || cols > 4096 || rows > 4096 {
		return 0, 0, fmt.Errorf("want COLSxROWS between 1 and 4096")
	}
	return cols, rows, nil
}

// parseByteSize parses a byte count with an optional K/M/G suffix (powers of
// 1024; "KB", "MiB" and the like are accepted too).
func parseByteSize(s string) (int64, error) {
	u := strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	for _, suf := range []struct {
		s string
		m int64
	}{{"GIB", 1 << 30}, {"MIB", 1 << 20}, {"KIB", 1 << 10}, {"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10}, {"B", 1}} {
		if strings.HasSuffix(u, suf.s) {
			u, mult = strings.TrimSuffix(u, suf.s), suf.m
			break
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(u), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("bad size")
	}
	return n * mult, nil
}
