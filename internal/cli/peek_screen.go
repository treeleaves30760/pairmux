package cli

import (
	"fmt"
	"strings"
)

// minBlankRun is the shortest run of blank screen rows peek --screen folds
// into one marker line. A coding agent's terminal UI on a tall screen
// (new --size 160x200) pins its input box to the bottom, leaving a hundred
// empty rows between the conversation and the box; shorter runs are kept,
// since a few blank rows are layout a reader may want to see.
const minBlankRun = 6

// blankRunMarker is the line that stands for n folded blank rows.
func blankRunMarker(n int) string { return fmt.Sprintf("… %d blank rows …", n) }

// collapseBlankRuns replaces each run of at least minBlankRun blank
// (empty or whitespace-only) rows of a screen capture with one marker line.
// Trailing blank rows are expected to be trimmed already; a run that ends
// the text is folded like any other.
func collapseBlankRuns(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		j := i
		for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		switch n := j - i; {
		case n >= minBlankRun:
			out = append(out, blankRunMarker(n))
		case n > 0:
			out = append(out, lines[i:j]...)
		default:
			out = append(out, lines[i])
			j++
		}
		i = j
	}
	return strings.Join(out, "\n")
}

// altScreenNext is the hint peek --screen adds for a program on the
// alternate screen: what scrolled off it is not in any scrollback, only in
// the program, which shows it when scrolled back.
func altScreenNext(name string, mouse bool) string {
	if mouse {
		return fmt.Sprintf("pairmux send %s --key WheelUp   # older output: scroll back (repeat it; or --key PPage), then pairmux peek %s --screen; WheelDown or typing returns", name, name)
	}
	return fmt.Sprintf("pairmux send %s --key PPage   # older output: scroll back, then pairmux peek %s --screen; NPage or typing returns", name, name)
}
