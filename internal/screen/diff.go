package screen

import (
	"fmt"
	"strconv"
	"strings"
)

// RowKind classifies one row of the new screen against the old one.
type RowKind int

const (
	// Same: the row reads exactly as the same row did before.
	Same RowKind = iota
	// Shifted: the row reads exactly as old row i+Shift did (the content
	// scrolled).
	Shifted
	// Changed: neither — this row is new to the reader.
	Changed
)

// Diff is the comparison of two frames. When Full is set the rows are not
// comparable (or comparing them would not save the reader anything) and the
// new screen must be shown whole; Reason says why.
type Diff struct {
	Full   bool
	Reason string
	// Shift is the detected scroll: positive when content moved up (old row
	// i+Shift is now row i), negative when it moved down, zero for none.
	Shift int
	Kinds []RowKind
}

// minScrollRows is how many rows of evidence a scroll offset needs before it
// is reported. A row is evidence for offset k only if it changed in place,
// equals old row i+k, and its text occurs exactly once on the old screen and
// once on the new one. Repeated text — vi's "~" filler, the identical side rows
// of a box, a run of separators — equals itself at almost any offset and so
// proves nothing; counting it once reported "scrolled up 16" for a vi screen
// whose splash text had merely been replaced by "~". Evidence rows are
// therefore distinct from each other by construction.
const minScrollRows = 2

// Compare diffs new against old.
//
// A pure scroll is the case a plain row diff gets badly wrong: a log that
// moved up by three rows differs from its old self on every row, yet only
// three rows are new. Compare tries every offset and keeps the one with the
// most evidence (see minScrollRows); rows inside the span that evidence covers
// and equal at the offset are Shifted, and only the rest are Changed. A region
// that scrolls under a fixed header or footer is handled the same way: the
// fixed rows are equal in place, the region's rows equal at the offset. A
// scroll is reported only when it leaves strictly fewer rows Changed than the
// in-place comparison does; on a tie, nothing moved.
func Compare(old, new Frame) Diff {
	n := len(new)
	if len(old) != n {
		return Diff{Full: true, Reason: fmt.Sprintf("screen size changed (%d rows, was %d)", n, len(old))}
	}
	if new.Blank() && !old.Blank() {
		return Diff{Full: true, Reason: "screen was cleared"}
	}
	inPlace := make([]bool, n)
	changedInPlace := 0
	for i := range new {
		inPlace[i] = new[i] == old[i]
		if !inPlace[i] {
			changedInPlace++
		}
	}
	oldCount, newCount := map[string]int{}, map[string]int{}
	for i := range new {
		oldCount[old[i]]++
		newCount[new[i]]++
	}
	evidence := func(i, j int) bool {
		return j >= 0 && j < n && !inPlace[i] && strings.TrimSpace(new[i]) != "" &&
			new[i] == old[j] && oldCount[new[i]] == 1 && newCount[new[i]] == 1
	}

	bestK, bestN, bestLo, bestHi := 0, 0, 0, 0
	for _, k := range offsets(n) {
		cnt, lo, hi := 0, -1, -1
		for i := 0; i < n; i++ {
			if !evidence(i, i+k) {
				continue
			}
			cnt++
			if lo < 0 {
				lo = i
			}
			hi = i
		}
		if cnt > bestN {
			bestK, bestN, bestLo, bestHi = k, cnt, lo, hi
		}
	}
	if bestN < minScrollRows {
		return classify(old, new, inPlace, 0, 0, -1)
	}
	d := classify(old, new, inPlace, bestK, bestLo, bestHi)
	if c, _ := d.Counts(); c >= changedInPlace {
		d = classify(old, new, inPlace, 0, 0, -1)
	}
	return d
}

// classify labels every row given a chosen offset k and the span [lo, hi] its
// evidence covers (k == 0: no scroll), and falls back to the full screen when
// most rows changed.
func classify(old, new Frame, inPlace []bool, bestK, bestLo, bestHi int) Diff {
	n := len(new)
	d := Diff{Shift: bestK, Kinds: make([]RowKind, n)}
	changed := 0
	for i := range new {
		j := i + bestK
		switch {
		// Inside the span the scroll explains, a row equal at the offset is part
		// of the moved block even if it also happens to equal its old self (a
		// blank line, a repeated separator) — that keeps the moved block one
		// range instead of fragments.
		case bestK != 0 && i >= bestLo && i <= bestHi && j >= 0 && j < n && new[i] == old[j]:
			d.Kinds[i] = Shifted
		case inPlace[i]:
			d.Kinds[i] = Same
		default:
			d.Kinds[i] = Changed
			changed++
		}
	}
	// When most of the screen is new, a row-by-row diff costs the reader as
	// much as the screen and is harder to read: show the screen.
	if n > 0 && changed*3 > n*2 {
		return Diff{Full: true, Reason: fmt.Sprintf("%d of %d rows changed", changed, n)}
	}
	return d
}

// offsets lists the scroll offsets to try, nearest first and upward before
// downward, so a tie goes to the smallest, most ordinary scroll.
func offsets(n int) []int {
	var ks []int
	for k := 1; k < n; k++ {
		ks = append(ks, k, -k)
	}
	return ks
}

// Counts returns how many rows are Changed and how many are not.
func (d Diff) Counts() (changed, unchanged int) {
	for _, k := range d.Kinds {
		if k == Changed {
			changed++
		} else {
			unchanged++
		}
	}
	return changed, unchanged
}

// ShiftedRanges returns the runs of Shifted rows as 1-based inclusive ranges
// of the new screen.
func (d Diff) ShiftedRanges() [][2]int {
	var out [][2]int
	for i := 0; i < len(d.Kinds); i++ {
		if d.Kinds[i] != Shifted {
			continue
		}
		j := i
		for j+1 < len(d.Kinds) && d.Kinds[j+1] == Shifted {
			j++
		}
		out = append(out, [2]int{i + 1, j + 1})
		i = j
	}
	return out
}

// RenderRows writes the selected rows of f as "N|text" lines, N right-aligned
// to the width of the screen's last row number so the bars line up.
func RenderRows(b *strings.Builder, f Frame, want func(i int) bool) {
	w := len(strconv.Itoa(len(f)))
	for i, r := range f {
		if !want(i) {
			continue
		}
		fmt.Fprintf(b, "%*d|%s\n", w, i+1, r)
	}
}

// RenderFull writes the whole screen, numbered, leaving out the blank rows at
// the bottom and saying so.
func RenderFull(b *strings.Builder, f Frame) {
	last := len(f) - 1
	for last >= 0 && f[last] == "" {
		last--
	}
	RenderRows(b, f, func(i int) bool { return i <= last })
	if last < len(f)-1 {
		if last+2 == len(f) {
			fmt.Fprintf(b, "(row %d blank)\n", len(f))
		} else {
			fmt.Fprintf(b, "(rows %d-%d blank)\n", last+2, len(f))
		}
	}
}

// Summary is the one-line description of d that heads a diff: what moved,
// how many rows changed, how many did not.
func (d Diff) Summary() string {
	changed, unchanged := d.Counts()
	var parts []string
	if d.Shift != 0 {
		dir, n := "up", d.Shift
		if n < 0 {
			dir, n = "down", -n
		}
		var maps []string
		for _, r := range d.ShiftedRanges() {
			maps = append(maps, fmt.Sprintf("%s = previous %s", rangeText(r[0], r[1]), rangeText(r[0]+d.Shift, r[1]+d.Shift)))
		}
		parts = append(parts, fmt.Sprintf("scrolled %s %d (%s)", dir, n, strings.Join(maps, "; ")))
	}
	if changed == 0 && d.Shift == 0 {
		return fmt.Sprintf("no change (%d rows unchanged)", unchanged)
	}
	parts = append(parts, fmt.Sprintf("%d %s changed, %d unchanged", changed, plural(changed, "row", "rows"), unchanged))
	return strings.Join(parts, ", ")
}

func rangeText(a, b int) string {
	if a == b {
		return "row " + strconv.Itoa(a)
	}
	return fmt.Sprintf("rows %d-%d", a, b)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
