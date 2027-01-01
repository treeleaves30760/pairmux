package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// cmdPrune removes retained journals whose terminals are gone: state
// directories of dead terminals plus ".prev" archives left by name reuse. It
// is the documented exit for kill's retain-the-journal default. A live
// terminal's journal is never touched (by name, only its ".prev" archive is
// reclaimed), and a directory whose write lock is held is skipped.
func (c *Ctx) cmdPrune(args []string) int {
	const usageLine = pruneUsage
	var olderS string
	var dryRun bool
	pos, err := parseFlags(args, flagSpec{
		bools: map[string]*bool{"dry-run": &dryRun},
		vals:  map[string]*string{"older-than": &olderS},
	})
	if err != nil {
		return c.usage(usageLine, err.Error())
	}
	if len(pos) > 1 {
		return c.usage(usageLine, "unexpected argument "+pos[1])
	}
	if rc, rejected := c.rejectInvalidSocket(); rejected {
		return rc
	}
	var olderThan time.Duration // zero: no age filter
	if olderS != "" {
		d, err := parseOlderThan(olderS)
		if err != nil {
			return c.usage(usageLine, "bad --older-than: "+err.Error())
		}
		olderThan = d
	}
	if len(pos) == 1 {
		return c.pruneOne(pos[0], olderThan, dryRun)
	}
	return c.pruneSweep(olderThan, dryRun)
}

// pruneOne prunes a single terminal's retained state. A dead terminal loses
// its journal and any archive; a live terminal only its archive — pruning the
// journal under a live pane would break log/peek, so that asks for kill first.
func (c *Ctx) pruneOne(name string, olderThan time.Duration, dryRun bool) int {
	if rc, rejected := c.resolveTarget(&name); rejected {
		return rc
	}
	term, err := state.ResolveAt(c.Mux, c.StateDir, name)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			if state.IsNamedLayer(c.StateDir, c.Mux.Backend(), c.Mux.SocketName(), name) {
				return c.pruneNamedLayer(name, olderThan, dryRun)
			}
			return c.noTerminal(name)
		}
		return c.muxErr(err)
	}
	var cands []pruneCandidate
	if prev := term.Dir + ".prev"; isDir(prev) {
		cands = append(cands, pruneCandidate{name: name + ".prev", dir: prev})
	}
	if term.Alive && len(cands) == 0 {
		return c.fail(output.CodeBusy, fmt.Sprintf("terminal %q is alive", name),
			fmt.Sprintf("pairmux kill %s first, or run pairmux prune without a name to sweep dead terminals", name))
	}
	if !term.Alive && isDir(term.Dir) {
		cands = append(cands, c.deadTerminal(*term)...)
	}
	return c.finishPrune(filterPruneCandidates(cands, olderThan), dryRun)
}

// pruneSweep prunes every dead terminal and every ".prev" archive in the
// current endpoint namespace, including archives whose base name no longer
// resolves (they are invisible to ls).
func (c *Ctx) pruneSweep(olderThan time.Duration, dryRun bool) int {
	terms, err := state.ListAt(c.Mux, c.StateDir)
	if err != nil {
		return c.muxErr(err)
	}
	var cands []pruneCandidate
	seen := map[string]bool{}
	add := func(name, dir string, layer bool) {
		if seen[dir] {
			return
		}
		seen[dir] = true
		cands = append(cands, pruneCandidate{name: name, dir: dir, layer: layer})
	}
	for _, t := range terms {
		if prev := t.Dir + ".prev"; isDir(prev) {
			add(t.Name+".prev", prev, false)
		}
		if !t.Alive && isDir(t.Dir) {
			for _, l := range c.deadTerminal(t) {
				if !seen[l.dir] {
					seen[l.dir] = true
					cands = append(cands, l)
				}
			}
		}
	}
	for _, name := range state.NamedLayers(c.StateDir, c.Mux.Backend(), c.Mux.SocketName()) {
		layers, _ := c.orphanLayers(c.Mux.SocketName(), name, name+"/", 0)
		for _, l := range layers {
			add(l.name, l.dir, l.layer)
		}
	}
	if ents, err := os.ReadDir(c.namespaceDir()); err == nil {
		for _, ent := range ents {
			if ent.IsDir() && strings.HasSuffix(ent.Name(), ".prev") {
				add(ent.Name(), filepath.Join(c.namespaceDir(), ent.Name()), false)
			}
		}
	}
	return c.finishPrune(filterPruneCandidates(cands, olderThan), dryRun)
}

// pruneNamedLayer reclaims a layer that no terminal drives and frees its name.
// The sweep keeps the name: a client may be connected that has not opened a
// terminal yet, and what it opens later must still be found.
func (c *Ctx) pruneNamedLayer(name string, olderThan time.Duration, dryRun bool) int {
	layers, running := c.orphanLayers(c.Mux.SocketName(), name, name+"/", 0)
	if running != "" {
		return c.fail(output.CodeBusy, fmt.Sprintf("layer %q is running", name), fmt.Sprintf("pairmux kill %s first", name))
	}
	cands := filterPruneCandidates(layers, olderThan)
	kept := slices.ContainsFunc(cands, func(p pruneCandidate) bool { return p.skip != "" })
	if !dryRun && !kept {
		if err := state.ForgetLayer(c.StateDir, c.Mux.Backend(), c.Mux.SocketName(), name); err != nil {
			return c.fail(output.CodeInternal, "free the layer name: "+err.Error(), "")
		}
		if len(cands) == 0 {
			return c.emit(output.Envelope{Status: "pruned", Output: fmt.Sprintf("the name %s is free; its layer held nothing", name), Next: []string{"pairmux ls"}})
		}
	}
	return c.finishPrune(cands, dryRun)
}

// deadTerminal is what prune reclaims of a dead terminal: its journal and the
// layers it drove. While one of those runs, all of it stays: the terminal's
// entry is what listings and kill find the layer by.
func (c *Ctx) deadTerminal(t state.Terminal) []pruneCandidate {
	layers, running := c.orphanLayers(c.Mux.SocketName(), t.Name, t.Name+"/", 0)
	own := pruneCandidate{name: t.Name, dir: t.Dir}
	if running != "" {
		own.skip = running + " is running"
	}
	return append([]pruneCandidate{own}, layers...)
}

// orphanLayers returns the retained state of the layer called name and of those
// below it, deepest first: once their servers are gone (kill tears them down)
// nothing lists them any more, so without this their journals would outlive
// every view that could reclaim them. When any of them still runs it returns
// none and says where: its sub-agents are alive, and only kill may end them.
func (c *Ctx) orphanLayers(socket, name, prefix string, depth int) (layers []pruneCandidate, running string) {
	if depth >= maxLayerDepth {
		return nil, ""
	}
	child := state.LayerSocket(c.StateDir, c.Mux.Backend(), socket, name)
	dir := state.SocketDirFor(c.StateDir, c.Mux.Backend(), child)
	if !isDir(dir) || c.sharedLayer(socket, name) {
		return nil, ""
	}
	if c.layer(child).HasSession() {
		return nil, prefix + "*"
	}
	for _, n := range state.LayerNames(c.StateDir, c.Mux.Backend(), child) {
		below, running := c.orphanLayers(child, n, prefix+n+"/", depth+1)
		if running != "" {
			return nil, running
		}
		layers = append(layers, below...)
	}
	return append(layers, pruneCandidate{name: prefix + "* (layer " + child + ")", dir: dir, layer: true}), ""
}

// pruneCandidate is one directory prune considered. A non-empty skip is the
// reason it was (or would be) kept.
type pruneCandidate struct {
	name  string
	dir   string
	layer bool
	size  int64
	skip  string
}

// filterPruneCandidates sizes each candidate and marks the ones that must be
// kept: a held write lock (another process may still be settling events), or
// activity newer than --older-than. For an orphaned child layer, every nested
// journal directory inside it must be unlocked and old enough before the layer
// may be removed.
func filterPruneCandidates(cands []pruneCandidate, olderThan time.Duration) []pruneCandidate {
	out := make([]pruneCandidate, 0, len(cands))
	for _, cand := range cands {
		cand.size = dirSize(cand.dir)
		if cand.skip != "" {
			out = append(out, cand)
			continue
		}
		pid := lockHolderPID(cand.dir)
		if cand.layer && pid == 0 {
			pid = nestedLockHolderPID(cand.dir)
		}
		if pid > 0 {
			cand.skip = fmt.Sprintf("write lock held by pid %d", pid)
		} else if pid < 0 {
			cand.skip = "write lock held"
		} else if olderThan > 0 {
			at := pruneAge(cand.dir)
			if cand.layer {
				at = layerPruneAge(cand.dir)
			}
			if !at.IsZero() && time.Since(at) < olderThan {
				cand.skip = "newer than --older-than"
			}
		}
		out = append(out, cand)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].name < out[k].name })
	return out
}

// nestedLockHolderPID checks every directory inside an orphaned layer for a
// held write lock.
func nestedLockHolderPID(dir string) int {
	var held int
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == dir {
			return nil
		}
		if pid := lockHolderPID(p); pid != 0 {
			held = pid
			return fs.SkipAll
		}
		return nil
	})
	return held
}

// layerPruneAge is the newest activity anywhere inside an orphaned layer: the
// layer directory itself and every journal/archive directory nested in it.
func layerPruneAge(dir string) time.Time {
	newest := pruneAge(dir)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == dir {
			return nil
		}
		if at := pruneAge(p); at.After(newest) {
			newest = at
		}
		return nil
	})
	return newest
}

// pruneAge is a directory's last activity: raw.log's mtime when present, else
// the directory's own mtime. A zero time (unstattable) counts as old.
func pruneAge(dir string) time.Time {
	if mt, ok := (&journal.Journal{Dir: dir}).LastModified(); ok {
		return mt
	}
	if fi, err := os.Stat(dir); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

// finishPrune removes the unskipped candidates (unless dry-run) and emits one
// line per candidate plus a freed-bytes summary. Remove failures downgrade the
// status to "issues" but never abort the sweep.
func (c *Ctx) finishPrune(cands []pruneCandidate, dryRun bool) int {
	if len(cands) == 0 {
		return c.emit(output.Envelope{Status: "ok", Output: "nothing to prune", Next: []string{"pairmux ls"}})
	}
	verb := "pruned"
	if dryRun {
		verb = "would prune"
	}
	var lines []string
	var freed int64
	pruned, failed := 0, false
	for i := range cands {
		cand := &cands[i]
		if cand.skip == "" && !dryRun {
			if err := os.RemoveAll(cand.dir); err != nil {
				cand.skip = "remove failed: " + err.Error()
				failed = true
			}
		}
		if cand.skip != "" {
			lines = append(lines, fmt.Sprintf("%s  %s  kept (%s)", cand.name, humanBytes(cand.size), cand.skip))
			continue
		}
		pruned++
		freed += cand.size
		lines = append(lines, fmt.Sprintf("%s  %s  %s", cand.name, humanBytes(cand.size), verb))
	}
	lines = append(lines, fmt.Sprintf("%s %d of %d, %s", verb, pruned, len(cands), humanBytes(freed)))
	status := "pruned"
	switch {
	case failed:
		status = "issues"
	case dryRun:
		status = "ok"
	}
	return c.emit(output.Envelope{Status: status, Output: strings.Join(lines, "\n"), Next: []string{"pairmux ls"}})
}

// dirSize sums the regular-file bytes under dir (best effort).
func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// dayRe matches the "<n>d" day shorthand that time.ParseDuration rejects but
// humans and agents reach for naturally in --older-than.
var dayRe = regexp.MustCompile(`^([0-9]+)d$`)

// parseOlderThan parses a Go duration, plus whole-day shorthand ("7d").
func parseOlderThan(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if m := dayRe.FindStringSubmatch(s); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, fmt.Errorf("bad day count %q", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

// humanBytes renders n for the prune/doctor reports (binary units).
func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fGB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%dMB", n>>20)
	case n >= 1<<10:
		return fmt.Sprintf("%dKB", n>>10)
	default:
		return fmt.Sprintf("%dB", n)
	}
}
