package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/treeleaves30760/pairmux/internal/screen"
	"github.com/treeleaves30760/pairmux/internal/state"
)

// peek --diff: only the screen rows that changed since this caller last looked.
//
// An agent polling another agent's terminal UI re-reads the same borders and
// the same transcript on every look. --diff keeps, per caller and per terminal,
// the screen that caller was last shown (see screen.Store) and returns only the
// rows that differ from it, numbered, under a one-line header saying how many
// did not change. Whenever the comparison would be meaningless — the first
// look, a resized or cleared screen, a baseline that expired, belongs to an
// earlier terminal of the same name, or cannot be read — it shows the full
// screen and says why.

const peekUsage = "pairmux peek <name> [--screen | --diff [--as ID] | --tail N]"

// PeekAsEnv names the caller of peek --diff when --as is not given. The MCP
// server sets it once per server process, so each connected agent keeps its
// own baseline; a person can set it in their shell.
const PeekAsEnv = "PAIRMUX_PEEK_AS"

const maxCallerLen = 128

// peekCaller decides whose baseline a --diff reads and replaces. Two agents
// that share a terminal must not consume each other's diff, so the identity is
// taken from the most specific source available: --as, then PAIRMUX_PEEK_AS,
// then the scope of the pairmux terminal the caller itself runs in (one agent
// per terminal), and only then a shared "default".
func peekCaller(as string) string {
	if as != "" {
		return as
	}
	if v := os.Getenv(PeekAsEnv); v != "" && validCaller(v) {
		return v
	}
	if v := os.Getenv(ScopeEnv); v != "" {
		return "scope:" + v
	}
	return "default"
}

func validCaller(s string) bool {
	if s == "" || len(s) > maxCallerLen {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// checkPeekDiffFlags rejects flag combinations that would be silently ignored.
func (c *Ctx) checkPeekDiffFlags(diff bool, seen map[string]bool) (int, bool) {
	if seen["as"] && !diff {
		return c.usage(peekUsage, "--as names the caller of --diff; add --diff"), true
	}
	if diff && seen["tail"] {
		return c.usage(peekUsage, "--diff reads the screen; --tail reads the journal — pick one"), true
	}
	return 0, false
}

// peekDiff renders capture against the caller's baseline and records capture
// as the new baseline. It never fails the peek: a baseline that cannot be read
// or written costs the caller a full screen, which is what it would have got
// without --diff.
func (c *Ctx) peekDiff(term *state.Terminal, capture, caller string) string {
	frame := screen.Parse(capture)
	store := screen.Store{Dir: term.Dir}
	if !validCaller(caller) {
		caller = "default"
	}
	base, lerr := store.Load(caller, term.PaneID)

	var b strings.Builder
	who := fmt.Sprintf("caller %q", caller)
	full := func(reason string) {
		fmt.Fprintf(&b, "full screen, %d rows (%s): %s; the next --diff shows only changes\n", len(frame), who, reason)
		screen.RenderFull(&b, frame)
	}
	switch {
	case errors.Is(lerr, screen.ErrNoBaseline):
		full("first --diff look")
	case errors.Is(lerr, screen.ErrStale) && base.Pane != term.PaneID:
		full("the last look was at an earlier terminal of this name")
	case errors.Is(lerr, screen.ErrStale):
		full(fmt.Sprintf("the last look was over %s ago", shortDuration(screen.BaselineTTL)))
	case lerr != nil:
		full("the last look could not be read")
	default:
		d := screen.Compare(screen.Frame(base.Rows), frame)
		if d.Full {
			full(d.Reason)
			break
		}
		ago := shortDuration(time.Since(base.TS).Round(100 * time.Millisecond))
		fmt.Fprintf(&b, "changes since %s looked %s ago, %d rows: %s\n", who, ago, len(frame), d.Summary())
		screen.RenderRows(&b, frame, func(i int) bool { return d.Kinds[i] == screen.Changed })
	}

	if err := store.Save(caller, term.PaneID, frame); err != nil {
		if errors.Is(err, screen.ErrTooLarge) {
			b.WriteString("(screen too large to keep for comparison: the next --diff shows the full screen again)\n")
		} else {
			fmt.Fprintf(&b, "(this look could not be recorded: %v; the next --diff shows the full screen again unless an older look survives)\n", err)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// shortDuration prints a duration without Go's trailing zero units ("30m",
// not "30m0s").
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// peekDiffNext is the loop a --diff look belongs to: answer, wait for the
// screen to settle, look at what changed.
func peekDiffNext(name, as string) []string {
	again := fmt.Sprintf("pairmux peek %s --diff", name)
	if as != "" {
		again += " --as " + quoteToken(as)
	}
	return []string{
		fmt.Sprintf("pairmux send %s --text ... --enter", name),
		fmt.Sprintf("pairmux wait %s --stable 1500", name),
		again,
	}
}
